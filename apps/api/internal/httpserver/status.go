package httpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
)

// statusLimits are the values that are still fine (ADR 0027, O2). The names
// come from app.operations_status().
var statusLimits = []struct {
	name  string
	limit int64
}{
	{"database_bytes", 400_000_000}, // 80% of Supabase Free
	{"storage_bytes", 800_000_000},  // 80% of Supabase Free
	{"queue_age_seconds", 15 * 60},
	{"failed_files", 0},
	{"dead_deliveries", 0},
	{"failing_jobs", 0},
}

type statusCheck struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
	Limit int64  `json:"limit"`
	OK    bool   `json:"ok"`
}

type statusReport struct {
	Status string        `json:"status"`
	Checks []statusCheck `json:"checks"`
}

// newStatusReport compares values with their limits. A value without a limit
// or a limit without a value is an error, so no check can stop unnoticed.
func newStatusReport(values map[string]int64) (statusReport, error) {
	r := statusReport{Status: "ok"}
	for _, l := range statusLimits {
		v, ok := values[l.name]
		if !ok {
			return r, fmt.Errorf("the database returned no %s", l.name)
		}
		c := statusCheck{Name: l.name, Value: v, Limit: l.limit, OK: v <= l.limit}
		if !c.OK {
			r.Status = "attention"
		}
		r.Checks = append(r.Checks, c)
	}
	if len(values) != len(statusLimits) {
		return r, fmt.Errorf("the database returned %d numbers for %d limits", len(values), len(statusLimits))
	}
	return r, nil
}

// statusHandler is GET /internal/status, which a scheduled GitHub workflow
// calls. It answers 503 when somebody has to look, so that the workflow fails
// and GitHub sends an email. It is not part of the public contract.
func statusHandler(log *slog.Logger, pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		report, err := readStatus(r.Context(), pool)
		if err != nil {
			log.Error("status", "request_id", RequestID(r.Context()), "error", err)
			problem.Write(w, problem.New(problem.Internal, RequestID(r.Context()), ""))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if report.Status != "ok" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(report)
	}
}

func readStatus(ctx context.Context, pool *pgxpool.Pool) (statusReport, error) {
	if pool == nil {
		return statusReport{}, errDBNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	rows, err := pool.Query(ctx, "select name, value from app.operations_status()")
	if err != nil {
		return statusReport{}, err
	}
	values := map[string]int64{}
	var name string
	var value int64
	if _, err := pgx.ForEachRow(rows, []any{&name, &value}, func() error { values[name] = value; return nil }); err != nil {
		return statusReport{}, err
	}
	return newStatusReport(values)
}

// requireToken lets a request pass that has token as its bearer token. It
// compares hashes in constant time, so neither the token's content nor its
// length leaks through timing. An unset token admits no one.
func requireToken(token string, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, got, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		sum := sha256.Sum256([]byte(got))
		if token == "" || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare(sum[:], want[:]) != 1 {
			unauthorized(w, RequestID(r.Context()))
			return
		}
		next.ServeHTTP(w, r)
	})
}
