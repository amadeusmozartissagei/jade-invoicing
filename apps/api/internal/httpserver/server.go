// Package httpserver assembles the HTTP handler: routes, middleware, and the
// problem responses for requests that match no route.
package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

// Config is what the handler needs from its environment.
type Config struct {
	Logger *slog.Logger
	// Commit is the deployed Git commit, shown by /healthz. Empty locally.
	Commit string
	// DB is the pool for tenant requests, connected as jade_api. Nil when
	// JADE_API_DATABASE_URL is not set: /healthz still works, /readyz
	// answers 503, and /v1 answers 500 with "database not configured" in
	// the log.
	DB *pgxpool.Pool
	// Renderer and Files render and store PDFs (ADR 0017). Without them,
	// render messages fail and stay in the queue, and GET /files answers
	// 500 once a file exists.
	Renderer *invoicepdf.Renderer
	Files    *objstore.Store
	// DrainToken guards POST /internal/queue/drain. Empty admits no one.
	DrainToken string
	// StatusToken guards GET /internal/status. Empty admits no one.
	StatusToken string
	// WebhookKeys encrypts webhook secrets. Nil when JADE_WEBHOOK_KEYS is
	// not set: endpoints cannot be created, and deliveries wait (ADR 0022).
	WebhookKeys *webhook.Keyring
	// Webhooks sends the deliveries. Nil means webhook.NewSender, which
	// connects to public addresses only.
	Webhooks *webhook.Sender
}

// New returns the API's root handler.
func New(cfg Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health(cfg.Commit))
	mux.HandleFunc("GET /readyz", ready(cfg.Logger, cfg.DB))
	registerV1(mux, cfg)
	mux.Handle("POST /internal/queue/drain", requireToken(cfg.DrainToken, drainHandler(cfg)))
	mux.Handle("GET /internal/status", requireToken(cfg.StatusToken, statusHandler(cfg.Logger, cfg.DB)))

	h := problemsForUnmatched(mux)
	h = limitBody(h)
	h = logRequests(cfg.Logger)(h)
	h = requestID(h)
	return h
}

// health reports that the process is up. It does not touch the database, so
// it stays cheap and works while the database is paused or unreachable.
func health(commit string) http.HandlerFunc {
	body, _ := json.Marshal(map[string]string{"status": "ok", "commit": commit})
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	}
}

// readyTimeout bounds the database check, so a hanging pooler answers 503
// instead of holding the request until the platform's own timeout. A
// variable only so a test can shorten it.
var readyTimeout = 5 * time.Second

// ready reports whether the API can reach its database and the database has
// every migration this code was built with (ADR 0018): it runs one query as
// jade_api through the pool. The scheduled keep-alive calls it, because a
// Supabase Free project counts user database queries, not HTTP traffic, as
// activity (ADR 0013). It answers 503 when the pool is not configured, the
// query fails, or a migration is missing; the cause goes to the log, not to
// the client.
func ready(log *slog.Logger, pool *pgxpool.Pool) http.HandlerFunc {
	ok, _ := json.Marshal(map[string]string{"status": "ok", "database": "ok"})
	down, _ := json.Marshal(map[string]string{"status": "unavailable", "database": "unavailable"})
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err := checkDB(r.Context(), pool); err != nil {
			log.Error("readiness", "request_id", RequestID(r.Context()), "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write(down)
			return
		}
		_, _ = w.Write(ok)
	}
}

var errDBNotConfigured = errors.New("database not configured: JADE_API_DATABASE_URL is not set")

func checkDB(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return errDBNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	return checkSchema(ctx, pool)
}

func checkSchema(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	var version string
	if err := q.QueryRow(ctx, "select app.schema_version()").Scan(&version); err != nil {
		return err
	}
	// Newer is fine: migrations are pushed before the code that needs them.
	if version < db.SchemaVersion {
		return fmt.Errorf("the database is at migration %s, this code needs %s: run supabase db push", version, db.SchemaVersion)
	}
	return nil
}

// problemsForUnmatched replaces the plain-text 404 and 405 that ServeMux
// writes for unmatched requests with problem details. ServeMux reports an
// empty pattern exactly when it has no route for the request; it still sets
// the Allow header for a 405, which is kept.
func problemsForUnmatched(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(&unmatchedWriter{ResponseWriter: w, requestID: RequestID(r.Context())}, r)
	})
}

type unmatchedWriter struct {
	http.ResponseWriter
	requestID string
	written   bool
}

func (w *unmatchedWriter) WriteHeader(code int) {
	if w.written {
		return
	}
	w.written = true
	kind := problem.NotFound
	if code == http.StatusMethodNotAllowed {
		kind = problem.MethodNotAllowed
	}
	problem.Write(w.ResponseWriter, problem.New(kind, w.requestID, ""))
}

func (w *unmatchedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Write drops ServeMux's plain-text body; WriteHeader already sent the
// problem.
func (w *unmatchedWriter) Write(b []byte) (int, error) {
	if !w.written {
		w.WriteHeader(http.StatusNotFound)
	}
	return len(b), nil
}
