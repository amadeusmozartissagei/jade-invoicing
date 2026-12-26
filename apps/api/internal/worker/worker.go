// Package worker drains the pgmq queues that pg_cron asks the API to work
// through (ADR 0003, ADR 0017).
//
// A drain reads one message at a time, hands it to the queue's handler, and
// archives it once the handler succeeds. A failed message becomes visible
// again after the visibility timeout; after its last attempt it is archived
// and logged, so one bad message never blocks a queue for good. pgmq counts
// attempts when a message is read (read_ct), so a drain never reads a message
// it does not start (ADR 0019).
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

// Queue is one pgmq queue and how to drain it.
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
}

// Counts is what one drain did with one queue.
type Counts struct {
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	GivenUp int `json:"given_up"`
}

// Drainer drains its queues, one after the other.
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
// read, or a message cannot be given up or archived; handler failures are
// counted, not returned.
func (d *Drainer) Drain(ctx context.Context) (map[string]Counts, error) {
	deadline := time.Now().Add(d.Budget)
	report := make(map[string]Counts, len(d.Queues))
	for _, q := range d.Queues {
		var c Counts
		// The visibility timeout outlasts a drain, so a message failed in
		// this drain is not read again before the next one.
		for time.Now().Before(deadline) {
			m, err := d.read(ctx, q)
			if err != nil {
				return report, err
			}
			if m == nil {
				break
			}
			if err := d.handle(ctx, q, *m, &c); err != nil {
				return report, err
			}
		}
		report[q.Name] = c
	}
	return report, nil
}

func (d *Drainer) handle(ctx context.Context, q Queue, m Message, c *Counts) error {
	// A message read more often than allowed (an attempt that crashed or
	// timed out before it could be counted) is given up unhandled.
	if m.Attempt > q.MaxAttempts {
		return d.giveUp(ctx, q, m, errors.New("too many reads"), c)
	}
	hctx, cancel := context.WithTimeout(ctx, d.MessageTimeout)
	err := q.Handle(hctx, m)
	cancel()
	if err == nil {
		c.Done++
		return d.archive(ctx, q, m)
	}
	c.Failed++
	if m.Attempt < q.MaxAttempts {
		d.Log.Warn("queue message failed", "queue", q.Name, "msg_id", m.ID, "attempt", m.Attempt, "error", err)
		return nil
	}
	return d.giveUp(ctx, q, m, err, c)
}

func (d *Drainer) giveUp(ctx context.Context, q Queue, m Message, cause error, c *Counts) error {
	d.Log.Error("queue message given up", "queue", q.Name, "msg_id", m.ID, "attempt", m.Attempt, "error", cause)
	if q.GivenUp != nil {
		if err := q.GivenUp(ctx, m); err != nil {
			return fmt.Errorf("give up %s %d: %w", q.Name, m.ID, err)
		}
	}
	c.GivenUp++
	return d.archive(ctx, q, m)
}

// read takes the next visible message, or nil when there is none.
func (d *Drainer) read(ctx context.Context, q Queue) (*Message, error) {
	var m Message
	var body string
	err := d.Pool.QueryRow(ctx, `select msg_id, read_ct, message::text from pgmq.read($1, $2, 1)`,
		q.Name, int32(q.Visibility/time.Second)).Scan(&m.ID, &m.Attempt, &body) //nolint:gosec // G115: seconds of a fixed timeout
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", q.Name, err)
	}
	m.Body = json.RawMessage(body)
	return &m, nil
}

func (d *Drainer) archive(ctx context.Context, q Queue, m Message) error {
	if _, err := d.Pool.Exec(ctx, `select pgmq.archive($1, $2::bigint)`, q.Name, m.ID); err != nil {
		return fmt.Errorf("archive %s %d: %w", q.Name, m.ID, err)
	}
	return nil
}
