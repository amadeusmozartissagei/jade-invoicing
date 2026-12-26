package httpserver

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
)

// Tests for number series (ADR 0025). "Criterion n" refers to the
// acceptance criteria listed there.

func seriesJSON(code, prefix string, padding int) string {
	return fmt.Sprintf(`{"code":%q,"prefix":%q,"padding":%d}`, code, prefix, padding)
}

func (s dbServer) newSeries(t *testing.T, c admin.Created, code, prefix string, padding int) jsonObject {
	t.Helper()
	got, resp := s.call(t, c.Key, "POST", "/v1/number-series", seriesJSON(code, prefix, padding), uuid.NewString(), http.StatusCreated)
	if l := resp.Header.Get("Location"); l != "" {
		t.Errorf("Location = %q, which no operation reads", l)
	}
	return got
}

func (s dbServer) seriesReq(t *testing.T, key, body string) (*http.Request, *http.Response) {
	t.Helper()
	return s.send(t, key, "POST", "/v1/number-series", body, map[string]string{"Idempotency-Key": uuid.NewString()})
}

// series lists code, prefix, padding, and next number, in the API's order.
func (s dbServer) series(t *testing.T, c admin.Created) string {
	t.Helper()
	got, _ := s.call(t, c.Key, "GET", "/v1/number-series", "", "", http.StatusOK)
	var out []string
	for _, x := range got["data"].([]any) {
		n := x.(jsonObject)
		out = append(out, fmt.Sprintf("%v %q %v %v", n["code"], n["prefix"], n["padding"], n["next_value"]))
	}
	return strings.Join(out, "; ")
}

// Criterion 8.
func TestNumberSeries(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	if got := s.series(t, c); got != `default "" 1 1` {
		t.Errorf("a new tenant has %s", got)
	}
	created := s.newSeries(t, c, "2026", "INV-2026-", 4)
	wantFields(t, created, jsonObject{"code": "2026", "prefix": "INV-2026-", "padding": 4.0, "next_value": 1.0})
	if got := s.audits(t, created["id"].(string)); got != "api_key number_series.create {}" {
		t.Errorf("audit = %q", got)
	}

	inSeries := fmt.Sprintf(`,"series_id":%q`, created["id"])
	for _, want := range []string{"INV-2026-0001", "INV-2026-0002"} {
		if got := s.issuedFor(t, c, cust, inSeries); got["number"] != want {
			t.Errorf("number = %v, want %s", got["number"], want)
		}
	}
	if got := s.issuedFor(t, c, cust, ""); got["number"] != "1" {
		t.Errorf("the default series was at %v, want 1", got["number"])
	}
	if got, want := s.series(t, c), `default "" 1 2; 2026 "INV-2026-" 4 3`; got != want {
		t.Errorf("series = %s, want %s", got, want)
	}

	// Another tenant sees none of it and can use the same format.
	other := s.tenant(t, "DE")
	if got := s.series(t, other); got != `default "" 1 1` {
		t.Errorf("another tenant has %s", got)
	}
	s.newSeries(t, other, "2026", "INV-2026-", 4)
}

// Criterion 9.
func TestSeriesThatCouldRepeatANumber(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	s.newSeries(t, c, "r", "R-", 1)
	s.newSeries(t, c, "shop", "S-20", 1)

	for _, tt := range []struct{ code, prefix, conflict string }{
		{"r", "X-", "conflict_series_code"},
		{"r2", "R-", "conflict_series_prefix"},     // R-7 twice
		{"r2", "R-2026", "conflict_series_prefix"}, // R-20261 is also number 20261 of R-
		{"r2", "S-", "conflict_series_prefix"},     // the shorter prefix comes second
		{"r2", "", "conflict_series_prefix"},       // the default series
		{"r2", "2026", "conflict_series_prefix"},   // 20261, also of the default series
		{"default", "D-", "conflict_series_code"},  // every tenant has one
		{"r", "R-", "conflict_series_code"},        // both: the code comes first
		{"year", "R-2026-", ""},                    // the second hyphen ends the ambiguity
		{"lower", "r-", ""},                        // R-1 and r-1 are different texts
		{"slash", "2026/", ""},
	} {
		req, resp := s.seriesReq(t, c.Key, seriesJSON(tt.code, tt.prefix, 4))
		if tt.conflict == "" {
			if resp.StatusCode != http.StatusCreated {
				t.Errorf("%s: %d %s", tt.prefix, resp.StatusCode, readAll(t, resp))
			}
			continue
		}
		wantProblem(t, req, resp, http.StatusConflict, tt.conflict)
	}
	want := `default "" 1 1; r "R-" 1 1; shop "S-20" 1 1; year "R-2026-" 4 1; lower "r-" 4 1; slash "2026/" 4 1`
	if got := s.series(t, c); got != want {
		t.Errorf("series = %s, want %s", got, want)
	}
}

// Criterion 9, for the rule itself: two formats it lets through never give
// the same number, and two that it refuses can.
func TestFormatsCollide(t *testing.T) {
	format := func(prefix string, padding int, n int64) string { return fmt.Sprintf("%s%0*d", prefix, padding, n) }
	const parts = "A-02"
	r := rand.New(rand.NewPCG(1, 2))
	prefix := func() string {
		b := make([]byte, r.IntN(4))
		for i := range b {
			b[i] = parts[r.IntN(len(parts))]
		}
		return string(b)
	}
	refused, allowed := 0, 0
	for range 3000 {
		p, q, k, m := prefix(), prefix(), 1+r.IntN(4), 1+r.IntN(4)
		numbers := map[string]bool{}
		for n := int64(1); n < 2500; n++ {
			numbers[format(p, k, n)] = true
		}
		same := ""
		for n := int64(1); n < 2500 && same == ""; n++ {
			if x := format(q, m, n); numbers[x] {
				same = x
			}
		}
		if formatsCollide(p, q) != formatsCollide(q, p) {
			t.Fatalf("%q and %q: the answer depends on the order", p, q)
		}
		if !formatsCollide(p, q) {
			allowed++
			if same != "" {
				t.Fatalf("%q/%d and %q/%d are allowed and both give %s", p, k, q, m, same)
			}
			continue
		}
		refused++
	}
	if refused < 300 || allowed < 300 {
		t.Errorf("%d refused and %d allowed pairs; the test needs both", refused, allowed)
	}
}

// Criterion 9: two requests at the same time cannot both miss the other one.
func TestConcurrentSeriesCannotCollide(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	var other sync.WaitGroup
	racing := s.interrupted(t, "InsertNumberSeries", func() {
		other.Go(func() {
			req, resp := s.seriesReq(t, c.Key, seriesJSON("b", "R-2026", 1))
			wantProblem(t, req, resp, http.StatusConflict, "conflict_series_prefix")
		})
		waitABit()
	})
	if _, resp := racing.seriesReq(t, c.Key, seriesJSON("a", "R-", 1)); resp.StatusCode != http.StatusCreated {
		t.Fatalf("first series: %d %s", resp.StatusCode, readAll(t, resp))
	}
	other.Wait()
	if got := s.series(t, c); got != `default "" 1 1; a "R-" 1 1` {
		t.Errorf("series = %s", got)
	}
}

// Criterion 10.
func TestNumberSeriesFormat(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	for body, fields := range map[string]map[string]string{
		`{"code":"a","prefix":"A\nB","padding":1}`:                {"/prefix": "invalid_format"},
		`{"code":"a","prefix":"A\u0000","padding":1}`:             {"/prefix": "invalid_format"},
		`{"code":"a","prefix":"A\n","padding":1}`:                 {"/prefix": "invalid_format"},
		`{"code":"a","prefix":"A ","padding":1}`:                  {"/prefix": "invalid_format"},
		`{"code":"a","prefix":"請求-","padding":1}`:                 {"/prefix": "invalid_format"},
		seriesJSON("a", strings.Repeat("A", 41), 1):               {"/prefix": "too_long"},
		seriesJSON("A", "A-", 1):                                  {"/code": "invalid_format"},
		seriesJSON("a", "A-", 0):                                  {"/padding": "out_of_range"},
		seriesJSON("a", "A-", 13):                                 {"/padding": "out_of_range"},
		`{"code":"a"}`:                                            {"/prefix": "required", "/padding": "required"},
		`{"code":"a","prefix":"A-","padding":1,"next_value":500}`: {"/next_value": "unknown_field"},
	} {
		req, resp := s.seriesReq(t, c.Key, body)
		wantFieldErrors(t, req, resp, fields)
	}
	// The limits themselves are fine.
	s.newSeries(t, c, strings.Repeat("a", 32), strings.Repeat("A", 40), 12)
	s.newSeries(t, c, "all", "Az09._/-", 1)
}
