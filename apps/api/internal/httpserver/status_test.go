package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
)

const testStatusToken = "test-status-token"

func getStatus(t *testing.T, cfg Config, auth string) *http.Response {
	t.Helper()
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	req := httptest.NewRequest("GET", "/internal/status", nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return serve(New(cfg), req)
}

// ADR 0027, criterion 1: one token for each caller, so the one that GitHub
// holds cannot start the worker, and the other way round.
func TestStatusNeedsItsOwnToken(t *testing.T) {
	cfg := Config{DB: dbtest.APIPool(t), StatusToken: testStatusToken, DrainToken: testDrainToken}
	for name, auth := range map[string]string{
		"none":          "",
		"wrong":         "Bearer wrong",
		"drain token":   "Bearer " + testDrainToken,
		"other scheme":  "Basic " + testStatusToken,
		"empty":         "Bearer ",
		"with a suffix": "Bearer " + testStatusToken + "x",
	} {
		if resp := getStatus(t, cfg, auth); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, resp.StatusCode)
		}
	}
	for _, auth := range []string{"", "Bearer ", "Bearer " + testStatusToken} {
		if resp := getStatus(t, Config{DB: cfg.DB}, auth); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("token not set, %q: status %d, want 401", auth, resp.StatusCode)
		}
	}
	drain := httptest.NewRequest("POST", "/internal/queue/drain", nil)
	drain.Header.Set("Authorization", "Bearer "+testStatusToken)
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	if resp := serve(New(cfg), drain); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the status token at the drain: %d, want 401", resp.StatusCode)
	}
}

// Criterion 3: 503 when something needs attention. What other tests leave
// behind decides about the rest, so this compares the answer's parts with
// each other, first as they are and then with a cron job that fails.
func TestStatusAnswersEveryCheck(t *testing.T) {
	checkStatusAnswer(t)

	ctx, admin := t.Context(), dbtest.AdminPool(t)
	run := time.Now().UnixNano()
	if _, err := admin.Exec(ctx, `insert into cron.job_run_details (jobid, runid, status, start_time, end_time)
		values ($1, $1, 'failed', now(), now())`, run); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.WithoutCancel(ctx), "delete from cron.job_run_details where runid = $1", run); err != nil {
			t.Error(err)
		}
	})
	if got := checkStatusAnswer(t); got.Status != "attention" {
		t.Errorf("a job fails, and the status is %+v", got)
	}

	if resp := getStatus(t, Config{StatusToken: testStatusToken}, "Bearer "+testStatusToken); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("without a database: %d, want 500", resp.StatusCode)
	}
}

func checkStatusAnswer(t *testing.T) statusReport {
	t.Helper()
	resp := getStatus(t, Config{DB: dbtest.APIPool(t), StatusToken: testStatusToken}, "Bearer "+testStatusToken)
	var got statusReport
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("status %d: %v", resp.StatusCode, err)
	}
	if len(got.Checks) != 6 {
		t.Errorf("checks = %+v, want 6", got.Checks)
	}
	want, text := http.StatusOK, "ok"
	for _, c := range got.Checks {
		if c.OK != (c.Value <= c.Limit) {
			t.Errorf("%+v", c)
		}
		if !c.OK {
			want, text = http.StatusServiceUnavailable, "attention"
		}
	}
	if resp.StatusCode != want || got.Status != text {
		t.Errorf("answered %d %q, want %d %q; checks %+v", resp.StatusCode, got.Status, want, text, got.Checks)
	}
	if h := resp.Header.Get("Cache-Control"); h != "no-store" {
		t.Errorf("Cache-Control = %q", h)
	}
	return got
}

// Criterion 3: the limits, and that a number nobody returned is no silence.
func TestStatusLimits(t *testing.T) {
	atLimit := map[string]int64{
		"database_bytes": 400_000_000, "storage_bytes": 800_000_000, "queue_age_seconds": 900,
		"failed_files": 0, "dead_deliveries": 0, "failing_jobs": 0,
	}
	if r, err := newStatusReport(atLimit); err != nil || r.Status != "ok" {
		t.Errorf("at every limit: %+v, %v", r, err)
	}
	for name := range atLimit {
		over := maps.Clone(atLimit)
		over[name]++
		r, err := newStatusReport(over)
		if err != nil || r.Status != "attention" {
			t.Errorf("%s over its limit: %+v, %v", name, r, err)
		}
		for _, c := range r.Checks {
			if c.OK == (c.Name == name) {
				t.Errorf("%s over its limit: %+v", name, c)
			}
		}
		missing := maps.Clone(atLimit)
		delete(missing, name)
		if _, err := newStatusReport(missing); err == nil {
			t.Errorf("%s is missing, and nobody hears about it", name)
		}
		missing["renamed"] = 0
		if _, err := newStatusReport(missing); err == nil {
			t.Errorf("%s has another name, and nobody hears about it", name)
		}
	}
	extra := maps.Clone(atLimit)
	extra["something_new"] = 1
	if _, err := newStatusReport(extra); err == nil {
		t.Error("a number without a limit is ignored")
	}
}
