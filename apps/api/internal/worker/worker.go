// Package worker drains the pgmq queues that pg_cron asks the API to work
// through (ADR 0003, ADR 0017).
//
// A drain works on all queues at the same time (ADR 0022). A queue's worker
// takes one message, hands it to the queue's handler, and archives it once
// the handler succeeds. A failed message becomes visible again after the
// visibility timeout; after its last attempt it is archived and logged, so
// one bad message never blocks a queue for good. pgmq counts attempts when a
// message is read (read_ct), so a drain never reads a message it does not
// start (ADR 0019).
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Message is one queue message as the handler sees it.
type Message struct {
	ID      int64
	Attempt int32 // 1 on the first read
	Body    json.RawMessage
}

// Handler does the work of one message. A nil error means done: the message
// is archived. Handlers must be safe to repeat, because a message can be
// read again after a crash or a timeout.
type Handler func(ctx context.Context, m Message) error

// Later is the error of a handler that knows when to try again: the message
// stays hidden for this long. The handler has logged the reason.
type Later time.Duration

func (l Later) Error() string { return "try again in " + time.Duration(l).String() }

// Queue is one pgmq queue and how to drain it. Its messages name their tenant
// in tenant_id.
type Queue struct {
	Name        string
	Handle      Handler
	MaxAttempts int32
	// GivenUp records that the queue stopped trying a message, before the
	// message is archived. When it fails, the message stays in the queue and
	// comes back, so no failure is lost. Nil records nothing.
	GivenUp Handler
	// Visibility is how long a read message stays hidden from other reads;
	// it must be longer than Drainer.Budget plus one message's work.
	Visibility time.Duration
	// Workers is how many messages are worked on at once; 0 means one.
	Workers int
	// MessageTimeout replaces the drain's when it is set. A longer one stops
	// the queue earlier, so the drain still ends on time.
	MessageTimeout time.Duration
}

// Counts is what one drain did with one queue.
type Counts struct {
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	GivenUp int `json:"given_up"`
}

// Drainer drains its queues, all at the same time, so none waits for
// another's slow messages.
type Drainer struct {
	Pool   *pgxpool.Pool
	Log    *slog.Logger
	Queues []Queue
	// Budget bounds a drain: no message is started after it is spent.
	Budget time.Duration
	// MessageTimeout bounds one handler call, so a drain ends at most this
	// long after its budget.
	MessageTimeout time.Duration
}

// Drain works through every queue until it is empty or the budget is spent,
// and reports per queue. It returns an error only when a queue cannot be
// read, or a message cannot be given up, postponed, or archived; that queue
// then stops, the others go on. Handler failures are counted, not returned.
func (d *Drainer) Drain(ctx context.Context) (map[string]Counts, error) {
	start := time.Now()
	runs := make([]*run, len(d.Queues))
	var wg sync.WaitGroup
	for i, q := range d.Queues {
		if q.MessageTimeout == 0 {
			q.MessageTimeout = d.MessageTimeout
		}
		r := &run{
			Queue: q, pool: d.Pool, log: d.Log, started: map[string]int32{},
			lastStart: start.Add(d.Budget + min(0, d.MessageTimeout-q.MessageTimeout)),
		}
		runs[i] = r
		for range max(1, q.Workers) {
			wg.Go(func() { r.work(ctx) })
		}
	}
	wg.Wait()

	report := make(map[string]Counts, len(runs))
	var errs []error
	for _, r := range runs {
		report[r.Name] = r.counts
		errs = append(errs, r.err)
	}
	return report, errors.Join(errs...)
}

// run is one queue in one drain, shared by its workers.
type run struct {
	Queue
	pool      *pgxpool.Pool
	log       *slog.Logger
	lastStart time.Time

	mu      sync.Mutex
	counts  Counts
	started map[string]int32 // messages started, by tenant
	err     error            // ends the queue's part of the drain
}

func (r *run) work(ctx context.Context) {
	for {
		m, err := r.next(ctx)
		if err == nil && m == nil {
			return
		}
		if err == nil {
			err = r.handle(ctx, *m)
		}
		if err != nil {
			r.mu.Lock()
			r.err = errors.Join(r.err, err)
			r.mu.Unlock()
			return
		}
	}
}

// next takes a message, or nil when there is none, the time is up, or the
// queue has failed. One worker at a time, so the turns of the tenants count
// what the others have just taken.
func (r *run) next(ctx context.Context) (*Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil || !time.Now().Before(r.lastStart) {
		return nil, nil
	}
	m, tenant, err := r.read(ctx)
	if m != nil {
		r.started[tenant]++
	}
	return m, err
}

func (r *run) handle(ctx context.Context, m Message) error {
	// A message read more often than allowed (an attempt that crashed or
	// timed out before it could be counted) is given up unhandled.
	if m.Attempt > r.MaxAttempts {
		return r.giveUp(ctx, m, errors.New("too many reads"))
	}
	hctx, cancel := context.WithTimeout(ctx, r.MessageTimeout)
	err := r.call(hctx, r.Handle, m)
	cancel()
	if err == nil {
		r.count(func(c *Counts) { c.Done++ })
		return r.archive(ctx, m)
	}
	r.count(func(c *Counts) { c.Failed++ })
	var later Later
	if errors.As(err, &later) {
		return r.postpone(ctx, m, time.Duration(later))
	}
	if m.Attempt < r.MaxAttempts {
		r.log.Warn("queue message failed", "queue", r.Name, "msg_id", m.ID, "attempt", m.Attempt, "error", err)
		return nil
	}
	return r.giveUp(ctx, m, err)
}

// call runs a handler and turns a panic into a failure. A worker has its own
// goroutine, where a panic would end the whole server.
func (r *run) call(ctx context.Context, h Handler, m Message) (err error) {
	defer func() {
		if v := recover(); v != nil {
			r.log.Error("panic", "queue", r.Name, "msg_id", m.ID, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
			err = errors.New("the handler panicked")
		}
	}()
	return h(ctx, m)
}

func (r *run) count(add func(*Counts)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	add(&r.counts)
}

func (r *run) giveUp(ctx context.Context, m Message, cause error) error {
	r.log.Error("queue message given up", "queue", r.Name, "msg_id", m.ID, "attempt", m.Attempt, "error", cause)
	if r.GivenUp != nil {
		if err := r.call(ctx, r.GivenUp, m); err != nil {
			return fmt.Errorf("give up %s %d: %w", r.Name, m.ID, err)
		}
	}
	r.count(func(c *Counts) { c.GivenUp++ })
	return r.archive(ctx, m)
}

// read takes the next visible message and names its tenant. It is pgmq.read
// for one message with another order: tenants take turns, and pgmq.read only
// knows the oldest message (ADR 0022, V5).
func (r *run) read(ctx context.Context) (*Message, string, error) {
	tenants := make([]string, 0, len(r.started))
	counts := make([]int32, 0, len(r.started))
	for t, n := range r.started {
		tenants, counts = append(tenants, t), append(counts, n)
	}
	table := pgx.Identifier{"pgmq", "q_" + r.Name}.Sanitize()
	var m Message
	var body, tenant string
	err := r.pool.QueryRow(ctx, `
		with next as (
		  select q.msg_id
		  from `+table+` q
		  left join unnest($2::text[], $3::int[]) as s (tenant_id, started) on s.tenant_id = q.message ->> 'tenant_id'
		  where q.vt <= clock_timestamp()
		  order by coalesce(s.started, 0), q.msg_id
		  limit 1
		  for update of q skip locked
		)
		update `+table+` m
		set vt = clock_timestamp() + make_interval(secs => $1), read_ct = m.read_ct + 1
		from next
		where m.msg_id = next.msg_id
		returning m.msg_id, m.read_ct, m.message::text, coalesce(m.message ->> 'tenant_id', '')`,
		r.Visibility.Seconds(), tenants, counts).Scan(&m.ID, &m.Attempt, &body, &tenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", r.Name, err)
	}
	m.Body = json.RawMessage(body)
	return &m, tenant, nil
}

func (r *run) postpone(ctx context.Context, m Message, d time.Duration) error {
	if _, err := r.pool.Exec(ctx, `select pgmq.set_vt($1, $2::bigint, $3::int)`, r.Name, m.ID, int32(d/time.Second)); err != nil { //nolint:gosec // G115: seconds of at most a day
		return fmt.Errorf("postpone %s %d: %w", r.Name, m.ID, err)
	}
	return nil
}

func (r *run) archive(ctx context.Context, m Message) error {
	if _, err := r.pool.Exec(ctx, `select pgmq.archive($1, $2::bigint)`, r.Name, m.ID); err != nil {
		return fmt.Errorf("archive %s %d: %w", r.Name, m.ID, err)
	}
	return nil
}
