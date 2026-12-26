package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
)

// Tests for the drain itself (ADR 0022, V5), on queues of their own, so they
// can run beside the other packages' tests.

// testQueue creates a queue that jade_api may use, and drops it afterwards.
func testQueue(t *testing.T, name string) *pgxpool.Pool {
	t.Helper()
	admin := dbtest.AdminPool(t)
	name = "test_" + name
	err := pgx.BeginFunc(t.Context(), admin, func(tx pgx.Tx) error {
		for _, sql := range []string{
			`select pgmq.create('` + name + `')`,
			// app.request_queue_drain looks at every listed queue, and other
			// packages' tests call it at the same time.
			`delete from pgmq.meta where queue_name = '` + name + `'`,
			`grant select, insert, update, delete on pgmq.q_` + name + ` to jade_api`,
			`grant select, insert on pgmq.a_` + name + ` to jade_api`,
		} {
			if _, err := tx.Exec(t.Context(), sql); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// t.Context is canceled by the time cleanups run.
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `select pgmq.drop_queue($1)`, name) })
	return admin
}

func send(t *testing.T, pool *pgxpool.Pool, name string, tenants ...string) {
	t.Helper()
	for _, tenant := range tenants {
		if _, err := pool.Exec(t.Context(), `select pgmq.send($1, jsonb_build_object('tenant_id', $2::text))`, "test_"+name, tenant); err != nil {
			t.Fatal(err)
		}
	}
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func drainer(t *testing.T, queues ...Queue) *Drainer {
	t.Helper()
	for i := range queues {
		queues[i].Name = "test_" + queues[i].Name
		queues[i].Visibility = time.Minute
		if queues[i].MaxAttempts == 0 {
			queues[i].MaxAttempts = 5
		}
	}
	return &Drainer{
		Pool: dbtest.APIPool(t), Log: slog.New(slog.DiscardHandler), Queues: queues,
		Budget: 10 * time.Second, MessageTimeout: 10 * time.Second,
	}
}

func tenantOf(m Message) string {
	_, rest, _ := strings.Cut(string(m.Body), `": "`)
	tenant, _, _ := strings.Cut(rest, `"`)
	return tenant
}

// Criterion 13: the oldest message of the tenant served least comes next, so
// a tenant with many messages does not go first every time.
func TestTenantsTakeTurns(t *testing.T) {
	admin := testQueue(t, "turns")
	send(t, admin, "turns", "a", "a", "a", "a", "b", "b", "c")
	var order []string
	d := drainer(t, Queue{Name: "turns", Handle: func(_ context.Context, m Message) error {
		order = append(order, tenantOf(m)+fmt.Sprint(m.ID))
		return nil
	}})
	if _, err := d.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a1", "b5", "c7", "a2", "b6", "a3", "a4"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	if n := count(t, admin, `select count(*) from pgmq.a_test_turns where read_ct = 1`); n != 7 {
		t.Errorf("%d messages archived after one read, want 7", n)
	}
}

// Criterion 13: with several workers, tenant b is served while a's messages
// hang, and no message is worked on twice.
func TestHangingMessagesLeaveRoomForOtherTenants(t *testing.T) {
	admin := testQueue(t, "hang")
	send(t, admin, "hang", "a", "a", "a", "a", "a", "a", "b")
	release := make(chan struct{})
	var mu sync.Mutex
	seen := map[int64]int{}
	d := drainer(t, Queue{Name: "hang", Workers: 3, Handle: func(_ context.Context, m Message) error {
		mu.Lock()
		seen[m.ID]++
		mu.Unlock()
		if tenantOf(m) == "b" {
			close(release) // a's messages end only once b's was served
			return nil
		}
		select {
		case <-release:
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("b was not served")
		}
	}})
	report, err := d.Drain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := report["test_hang"]; got != (Counts{Done: 7}) || len(seen) != 7 {
		t.Errorf("report = %+v, handled %v", got, seen)
	}
}

// Criterion 13: queues do not wait for each other, and a queue whose messages
// may take longer stops starting them earlier.
func TestQueuesShareADrain(t *testing.T) {
	admin := testQueue(t, "slow")
	testQueue(t, "fast")
	send(t, admin, "slow", "a", "a")
	send(t, admin, "fast", "a")
	fast := make(chan struct{})
	var start time.Time
	d := drainer(t,
		Queue{Name: "slow", MessageTimeout: 5 * time.Second, Handle: func(ctx context.Context, _ Message) error {
			select {
			case <-fast: // the queue after this one is not waiting for it
			case <-ctx.Done():
				t.Error("the fast queue waits for the slow one")
			}
			if at, ok := ctx.Deadline(); !ok || time.Until(at) > 5*time.Second || time.Until(at) < 3*time.Second {
				t.Errorf("the deadline is %v, want 5 s after the message started", at)
			}
			time.Sleep(time.Until(start.Add(1100 * time.Millisecond)))
			return nil
		}},
		Queue{Name: "fast", Handle: func(context.Context, Message) error { close(fast); return nil }},
	)
	// The drain ends within 6 s. A slow message may take 5 of them, so none
	// starts after the first second.
	d.Budget, d.MessageTimeout = 5*time.Second, time.Second
	start = time.Now()
	report, err := d.Drain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if report["test_slow"] != (Counts{Done: 1}) || report["test_fast"] != (Counts{Done: 1}) {
		t.Errorf("report = %+v", report)
	}
	if n := count(t, admin, `select count(*) from pgmq.q_test_slow where read_ct = 0`); n != 1 {
		t.Errorf("%d messages never read, want 1", n)
	}
}

// A handler can name the time of the next attempt.
func TestLaterPostponesTheMessage(t *testing.T) {
	admin := testQueue(t, "later")
	send(t, admin, "later", "a")
	d := drainer(t, Queue{Name: "later", Handle: func(context.Context, Message) error { return Later(2 * time.Hour) }})
	report, err := d.Drain(t.Context())
	if err != nil || report["test_later"] != (Counts{Failed: 1}) {
		t.Errorf("report = %+v, %v", report, err)
	}
	if n := count(t, admin, `select count(*) from pgmq.q_test_later
		where vt between now() + interval '119 minutes' and now() + interval '121 minutes'`); n != 1 {
		t.Error("the message is not hidden for two hours")
	}
}

// A panic costs its message an attempt. The other messages, the other
// queues, and the server go on.
func TestPanicFailsOnlyItsMessage(t *testing.T) {
	admin := testQueue(t, "panic")
	send(t, admin, "panic", "a", "b")
	logs := &bytes.Buffer{}
	d := drainer(t, Queue{Name: "panic", Handle: func(_ context.Context, m Message) error {
		if tenantOf(m) == "a" {
			panic("boom")
		}
		return nil
	}})
	d.Log = slog.New(slog.NewTextHandler(logs, nil))
	report, err := d.Drain(t.Context())
	if err != nil || report["test_panic"] != (Counts{Done: 1, Failed: 1}) {
		t.Errorf("report = %+v, %v", report, err)
	}
	if n := count(t, admin, `select count(*) from pgmq.q_test_panic`); n != 1 {
		t.Errorf("%d messages left, want the one that failed", n)
	}
	if !strings.Contains(logs.String(), "boom") {
		t.Errorf("the panic is not in the log: %s", logs)
	}

	// The same for the hook that records a message as given up: the message
	// stays, so that the failure is not lost.
	d = drainer(t, Queue{
		Name: "panic", MaxAttempts: 1, Handle: func(context.Context, Message) error { return errors.New("no") },
		GivenUp: func(context.Context, Message) error { panic("boom") },
	})
	send(t, admin, "panic", "b")
	if _, err := d.Drain(t.Context()); err == nil {
		t.Error("the drain does not report the failed hook")
	}
	if n := count(t, admin, `select count(*) from pgmq.q_test_panic`); n != 2 {
		t.Errorf("%d messages left, want 2", n)
	}
}

// A queue that cannot be read is reported, and the others are drained.
func TestBrokenQueueDoesNotStopTheOthers(t *testing.T) {
	admin := testQueue(t, "works")
	send(t, admin, "works", "a")
	ok := func(context.Context, Message) error { return nil }
	d := drainer(t, Queue{Name: "missing", Workers: 4, Handle: ok}, Queue{Name: "works", Handle: ok})
	report, err := d.Drain(t.Context())
	if err == nil {
		t.Error("no error for a queue that does not exist")
	}
	if report["test_works"] != (Counts{Done: 1}) {
		t.Errorf("report = %+v", report)
	}
}
