package httpserver

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/contracttest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
)

// Reads see one snapshot (ADR 0019, criteria 2 and 3).

// beforeQuery runs do once, just before the first query whose SQL contains
// part. It puts a concurrent change at an exact point of a request.
type beforeQuery struct {
	part string
	do   func()
	once sync.Once
}

func (b *beforeQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, b.part) {
		b.once.Do(b.do)
	}
	return ctx
}

func (b *beforeQuery) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// interrupted is s with a pool that runs do before the first query that
// contains part.
func (s dbServer) interrupted(t *testing.T, part string, do func()) dbServer {
	t.Helper()
	logs := &bytes.Buffer{}
	pool := dbtest.APIPool(t, func(cfg *pgxpool.Config) {
		cfg.ConnConfig.Tracer = &beforeQuery{part: part, do: do}
	})
	return dbServer{h: New(Config{Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: pool}), admin: s.admin, logs: logs}
}

// A PATCH that commits between a read's queries must not give the old header
// and ETag with the new lines.
func TestReadsNeverMixTwoVersions(t *testing.T) {
	s := newDBServer(t)
	for _, read := range []string{"one", "list"} {
		t.Run(read, func(t *testing.T) {
			c := s.tenant(t, "DE")
			id := s.newInvoice(t, c, fmt.Sprintf(`{"customer_id":%q,"supply_date":"2026-10-30","lines":%s}`, s.customerID(t, c), deLines))["id"].(string)

			patched := false
			racing := s.interrupted(t, "ListInvoiceLines", func() {
				_, resp := s.patchInvoice(t, c.Key, id, `"1"`, `{"lines":[{"name":"Other","quantity":"1","unit_price":"10.00","tax_rate":"19"}]}`)
				patched = resp.StatusCode == http.StatusOK
			})
			path := "/v1/invoices"
			if read == "one" {
				path += "/" + id
			}
			req, resp := racing.do(t, c.Key, "GET", path, "")
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET: %d %s; log: %s", resp.StatusCode, readAll(t, resp), racing.logs)
			}
			if !patched {
				t.Fatal("the PATCH did not run inside the GET")
			}
			contracttest.ValidateResponse(t, req, resp)
			var got invoiceResp
			if read == "one" {
				decodeJSON(t, resp, &got)
				if tag := resp.Header.Get("ETag"); tag != `"1"` {
					t.Errorf("ETag = %s, want the version from before the PATCH", tag)
				}
			} else {
				var page struct {
					Data []invoiceResp `json:"data"`
				}
				decodeJSON(t, resp, &page)
				got = page.Data[0]
			}

			sum := func(list, field string) string {
				total := decimal.Zero
				for _, x := range got[list].([]any) {
					total = total.Add(decimal.RequireFromString(x.(map[string]any)[field].(string)))
				}
				return total.StringFixed(2)
			}
			if got["version"] != float64(1) || sum("lines", "line_net_amount") != got["line_net_total"] ||
				sum("tax_breakdown", "taxable_amount") != got["tax_exclusive_total"] {
				t.Errorf("version %v: lines add up to %s of %s, breakdown to %s of %s", got["version"],
					sum("lines", "line_net_amount"), got["line_net_total"],
					sum("tax_breakdown", "taxable_amount"), got["tax_exclusive_total"])
			}
		})
	}
}

// Another request of the same key can record its use while a read runs. In a
// repeatable-read transaction the read's own record would then fail with a
// serialization error, so it is written outside the snapshot.
func TestReadSurvivesAConcurrentKeyUse(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	racing := s.interrupted(t, "app.api_keys", func() {
		s.exec(t, `update app.api_keys set last_used_at = now() - interval '2 minutes' where id = $1`, c.APIKeyID)
	})
	if _, resp := racing.do(t, c.Key, "GET", "/v1/tenant", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET: %d; log: %s", resp.StatusCode, racing.logs)
	}
	if at := s.lastUsed(t, c); at == nil || time.Since(*at) > time.Minute {
		t.Errorf("last_used_at = %v, want now", at)
	}
}

// The answer is already read when the key's use is recorded, so a failure
// there is logged and does not turn the read into a 500.
func TestReadAnswersWhenKeyUseCannotBeRecorded(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	s.exec(t, `revoke update (last_used_at) on app.api_keys from jade_api`)
	t.Cleanup(func() {
		_, _ = s.admin.Exec(context.Background(), `grant update (last_used_at) on app.api_keys to jade_api`)
	})
	if _, resp := s.do(t, c.Key, "GET", "/v1/tenant", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("GET: %d; log: %s", resp.StatusCode, s.logs)
	}
	if !strings.Contains(s.logs.String(), "record key use") {
		t.Errorf("the failure is not in the log: %s", s.logs)
	}
}
