// Command demoserver runs the real API on this machine for the demo page
// (apps/demo): its end-to-end test in CI, and local work on it. Vercel builds
// cmd/api only.
//
// It is the handler of cmd/api with four things that production gets from
// outside: it becomes jade_api with SET ROLE, keeps files in memory, calls
// the drain itself instead of pg_cron, and sends every webhook to the demo.
// The last one is the reason this command exists: production refuses to send
// to a private address, and that rule has no switch (ADR 0022, V8).
//
//	TEST_DATABASE_URL=... go run ./internal/demoserver -addr 127.0.0.1:3101 -demo 127.0.0.1:3100
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/httpserver"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstoretest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

// Both protect nothing: they live as long as this process and its database.
const (
	drainToken  = "local-only"
	webhookKeys = "local:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=" //nolint:gosec // G101: a test key, digits in base64
)

func main() {
	addr := flag.String("addr", "127.0.0.1:3101", "address to listen on")
	demo := flag.String("demo", "127.0.0.1:3100", "address of the demo, which gets all webhooks")
	flag.Parse()
	if err := run(context.Background(), *addr, *demo); err != nil {
		fmt.Fprintln(os.Stderr, "demoserver:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, addr, demo string) error {
	cfg, err := db.Config(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		return errors.New("TEST_DATABASE_URL is not a valid database URL")
	}
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "set role jade_api")
		return err
	}
	pool, err := db.OpenConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()

	renderer, err := invoicepdf.New(invoicepdf.Options{TypstPath: os.Getenv("JADE_TYPST_BIN")})
	if err != nil {
		return fmt.Errorf("JADE_TYPST_BIN: %w", err)
	}
	defer func() { _ = renderer.Close() }()

	storage := httptest.NewServer(objstoretest.Memory())
	defer storage.Close()
	files, err := objstore.New(objstore.Config{
		Endpoint: storage.URL, Region: "local", AccessKeyID: "local", SecretAccessKey: "local", Bucket: objstore.InvoiceFilesBucket,
	})
	if err != nil {
		return err
	}
	keys, err := webhook.ParseKeyring(webhookKeys)
	if err != nil {
		return err
	}

	h := httpserver.New(httpserver.Config{
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
		DB:     pool, Renderer: renderer, Files: files,
		DrainToken: drainToken, WebhookKeys: keys, Webhooks: webhook.NewSenderWith(toDemo(demo)),
	})
	go drain(ctx, h)
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}

// toDemo is a transport that takes every request to one address, without TLS.
type toDemo string

func (d toDemo) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = "http", string(d)
	return http.DefaultTransport.RoundTrip(r)
}

// drain stands in for pg_cron, which asks every 10 seconds in production.
func drain(ctx context.Context, h http.Handler) {
	for range time.Tick(2 * time.Second) {
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/internal/queue/drain", nil)
		r.Header.Set("Authorization", "Bearer "+drainToken)
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
}
