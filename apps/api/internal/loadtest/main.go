// Command loadtest measures how the API behaves under load on this machine
// (ADR 0027). It starts the real handler in its own process, with the pool
// size of production, and sends it HTTP requests over loopback. It has no URL
// flag and refuses a database on another machine, so it cannot be pointed at
// production.
//
//	TEST_DATABASE_URL=... go run ./internal/loadtest -rates 50,100,200 -for 10s -rtt 1.5ms
//
// In production every statement crosses a network, and a request holds its
// connection and its locks meanwhile. -rtt adds that time to each statement.
//
// Requests start at a fixed rate, whether or not earlier ones are answered,
// and a latency counts from the time a request should have started. So a
// server that falls behind shows it, instead of slowing the test down.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/httpserver"
)

func main() {
	rates := flag.String("rates", "50,100,200,400", "requests per second to try, one after the other")
	length := flag.Duration("for", 10*time.Second, "how long to hold each rate")
	documents := flag.Int("documents", 200, "issued invoices the tenant has before the test")
	rtt := flag.Duration("rtt", 0, "time to add to each statement, for the network to the database")
	connections := flag.Int("connections", 0, "size of the connection pool; 0 means that of production")
	flag.Parse()
	if err := run(context.Background(), *rates, *length, *documents, *rtt, *connections); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, rates string, length time.Duration, documents int, rtt time.Duration, connections int) error {
	steps, err := parseRates(rates)
	if err != nil {
		return err
	}
	cfg, err := localDatabase(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		return err
	}
	if connections > 0 {
		cfg.MaxConns = int32(min(connections, 100)) //nolint:gosec // G115: at most 100
	}
	c, pool, stop, err := start(ctx, cfg)
	if err != nil {
		return err
	}
	defer stop()
	if err := c.prepare(ctx, documents); err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	c.rtt = rtt

	fmt.Printf("%d database connections, %s added to each statement, %s at each rate\n\n", pool.Config().MaxConns, rtt, length)
	fmt.Println("| Operation | Statements | Asked/s | Done/s | p50 | p95 | p99 | Max | Errors | Waited for a connection |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|")
	for _, op := range c.operations() {
		for _, rate := range steps {
			before, queries := pool.Stat(), c.queries.Load()
			r := hold(ctx, rate, length, op.do)
			after := pool.Stat()
			n := float64(max(len(r.latencies), 1))
			fmt.Printf("| %s | %.0f | %d | %.0f | %s | %s | %s | %s | %d | %.0f%%, %s on average |\n",
				op.name, float64(c.queries.Load()-queries)/n, rate, n/r.took.Seconds(),
				ms(percentile(r.latencies, 50)), ms(percentile(r.latencies, 95)), ms(percentile(r.latencies, 99)), ms(percentile(r.latencies, 100)),
				r.errors, 100*float64(after.EmptyAcquireCount()-before.EmptyAcquireCount())/float64(max(after.AcquireCount()-before.AcquireCount(), 1)),
				ms((after.AcquireDuration()-before.AcquireDuration())/time.Duration(max(after.AcquireCount()-before.AcquireCount(), 1))))
			if percentile(r.latencies, 50) > time.Second {
				break // it has fallen behind; more load only makes the queue longer
			}
		}
	}
	return nil
}

func parseRates(s string) ([]int, error) {
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 || n > 5000 {
			return nil, fmt.Errorf("rate %q is not a number from 1 to 5000", f)
		}
		out = append(out, n)
	}
	return out, nil
}

// localDatabase is the configuration for url, which must be on this machine.
func localDatabase(url string) (*pgxpool.Config, error) {
	if url == "" {
		return nil, errors.New("TEST_DATABASE_URL is not set; start the local database first")
	}
	cfg, err := db.Config(url)
	if err != nil {
		return nil, errors.New("TEST_DATABASE_URL is not a valid database URL")
	}
	hosts := []string{cfg.ConnConfig.Host}
	for _, f := range cfg.ConnConfig.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); h != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, fmt.Errorf("the database is on %q; this test only runs against 127.0.0.1", h)
		}
	}
	return cfg, nil
}

// client sends requests to the server under test as one tenant.
type client struct {
	base, key string
	http      *http.Client
	setup     *pgxpool.Pool
	customer  string
	invoice   string // one that is issued, to read
	queries   atomic.Int64
	rtt       time.Duration
}

// TraceQueryStart counts the statements the API sends to the database, and
// makes each one wait for the network that is not there.
func (c *client) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.queries.Add(1)
	time.Sleep(c.rtt)
	return ctx
}

// TraceQueryEnd is the other half of pgx.QueryTracer.
func (c *client) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func start(ctx context.Context, cfg *pgxpool.Config) (*client, *pgxpool.Pool, func(), error) {
	setup, err := db.OpenConfig(ctx, cfg.Copy())
	if err != nil {
		return nil, nil, nil, err
	}
	c := &client{setup: setup, http: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 1000}}}
	cfg.ConnConfig.Tracer = c
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "set role jade_api")
		return err
	}
	pool, err := db.OpenConfig(ctx, cfg)
	if err != nil {
		setup.Close()
		return nil, nil, nil, err
	}
	srv := httptest.NewServer(httpserver.New(httpserver.Config{
		Logger: slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo})), DB: pool,
	}))
	c.base = srv.URL
	return c, pool, func() { srv.Close(); pool.Close(); setup.Close() }, nil
}

// prepare creates a German tenant with a complete profile, a customer, and
// issued invoices. All of it is synthetic.
func (c *client) prepare(ctx context.Context, documents int) error {
	t, err := admin.CreateTenant(ctx, c.setup, admin.TenantInput{Name: "Load test", Jurisdiction: "DE", Timezone: "Europe/Berlin"})
	if err != nil {
		return err
	}
	c.key = t.Key
	if _, err := c.call(ctx, "PUT", "/v1/seller-profile", `{"legal_name":"Muster Software GmbH","address_line1":"Hauptstraße 5",`+
		`"city":"München","post_code":"80331","country_code":"DE","vat_id":"DE000000001","contact_name":"Erika Muster",`+
		`"contact_phone":"+49 89 0000000","contact_email":"rechnung@seller.example","iban":"DE79000000001234567890"}`); err != nil {
		return err
	}
	if c.customer, err = c.call(ctx, "POST", "/v1/customers", `{"kind":"business","name":"Beispiel Handels GmbH","address_line1":"Musterstraße 1",`+
		`"city":"Berlin","post_code":"10115","country_code":"DE","email":"eingang@kunde.example"}`); err != nil {
		return err
	}
	for range max(documents, 1) {
		if c.invoice, err = c.createAndIssue(ctx); err != nil {
			return err
		}
	}
	return nil
}

type operation struct {
	name string
	do   func(context.Context) error
}

func (c *client) operations() []operation {
	get := func(path string) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := c.call(ctx, "GET", path, "")
			return err
		}
	}
	return []operation{
		{"Read one invoice", get("/v1/invoices/" + c.invoice)},
		{"List 25 invoices", get("/v1/invoices")},
		{"Create a draft and issue it (2 requests, one number series)", func(ctx context.Context) error {
			_, err := c.createAndIssue(ctx)
			return err
		}},
	}
}

func (c *client) createAndIssue(ctx context.Context) (string, error) {
	id, err := c.call(ctx, "POST", "/v1/invoices", `{"customer_id":"`+c.customer+`","supply_date":"2026-10-30","lines":[`+
		`{"name":"Consulting, October","quantity":"10","unit_code":"HUR","unit_price":"95.00","tax_rate":"19"},`+
		`{"name":"Technical book","quantity":"1","unit_price":"39.90","tax_rate":"7"}]}`)
	if err != nil {
		return "", err
	}
	return c.call(ctx, "POST", "/v1/invoices/"+id+"/issue", "")
}

// call sends one request and returns the id in the answer, if it has one.
func (c *client) call(ctx context.Context, method, path, body string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, strings.NewReader(body)) //nolint:gosec // G704: base is the server that start made in this process
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPost {
		req.Header.Set("Idempotency-Key", uuid.NewString())
	}
	resp, err := c.http.Do(req) //nolint:gosec // G704: see above
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, bytes.TrimSpace(b))
	}
	var got struct {
		ID string `json:"id"`
	}
	return got.ID, json.Unmarshal(b, &got)
}

type result struct {
	latencies []time.Duration // sorted
	errors    int
	took      time.Duration
}

// hold calls do rate times a second for the given time and waits for all
// answers.
func hold(ctx context.Context, rate int, length time.Duration, do func(context.Context) error) result {
	n := int(float64(rate) * length.Seconds())
	latencies := make([]time.Duration, n)
	var failed atomic.Int64
	var wg sync.WaitGroup
	begin := time.Now()
	for i := range n {
		due := begin.Add(time.Duration(i) * time.Second / time.Duration(rate))
		time.Sleep(time.Until(due))
		wg.Go(func() {
			if err := do(ctx); err != nil {
				if failed.Add(1) == 1 {
					fmt.Fprintln(os.Stderr, "first error:", err)
				}
			}
			latencies[i] = time.Since(due)
		})
	}
	wg.Wait()
	slices.Sort(latencies)
	return result{latencies, int(failed.Load()), time.Since(begin)}
}

// percentile is the smallest value that at least p percent of sorted are not
// above.
func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[max((len(sorted)*p+99)/100, 1)-1]
}

func ms(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64) + " ms"
}
