package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

// DeliveryQueue has one message for each webhook delivery that is not
// finished (ADR 0016, I6).
const DeliveryQueue = "webhook_deliveries"

// deliveryLease is how long a claimed delivery is left alone: longer than an
// attempt can take, shorter than its message stays hidden, so an attempt that
// died is made again as soon as the message is back.
const deliveryLease = 30 * time.Second

// Why a delivery ended without another attempt, in its last_error.
const (
	reasonDisabled = "the endpoint is disabled"
	reasonGivenUp  = "the delivery was interrupted too often"
	reasonSecret   = "the signing secret cannot be read"
)

// reasonGone is the disabled_reason of an endpoint (ADR 0009, W3).
const reasonGone = "the receiver answered 410 Gone"

type deliveryMessage struct {
	TenantID   uuid.UUID `json:"tenant_id"`
	DeliveryID uuid.UUID `json:"delivery_id"`
}

// EnqueueDelivery asks for a delivery, in the caller's transaction.
func EnqueueDelivery(ctx context.Context, tx pgx.Tx, tenantID, deliveryID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `select pgmq.send($1, jsonb_build_object('delivery_id', $2::text, 'tenant_id', $3::text))`,
		DeliveryQueue, deliveryID.String(), tenantID.String()); err != nil {
		return fmt.Errorf("enqueue delivery: %w", err)
	}
	return nil
}

// Deliver returns the handler of DeliveryQueue (ADR 0022, V6):
//
//  1. in a tenant transaction, claim the delivery and read what to send;
//  2. sign and send, outside any transaction, because the receiver can take
//     its time and connections are few;
//  3. in a second tenant transaction, record the attempt.
//
// The delivery's row decides what happens, not the message: a message for a
// delivery that is finished ends, and one that comes early waits. So a crash
// at any point costs at most a second request with the same webhook-id.
//
// The log gets the status and our own error text, never the URL or what the
// receiver says.
func Deliver(pool *pgxpool.Pool, log *slog.Logger, keys *webhook.Keyring, sender *webhook.Sender) Handler {
	return func(ctx context.Context, m Message) error {
		var msg deliveryMessage
		if err := json.Unmarshal(m.Body, &msg); err != nil {
			return fmt.Errorf("decode message: %w", err)
		}
		log := log.With("delivery_id", msg.DeliveryID)

		var d store.GetDeliveryForAttemptRow
		finished := false
		err := db.InTenantTx(ctx, pool, msg.TenantID, func(tx pgx.Tx) error {
			var err error
			d, finished, err = claim(ctx, store.New(tx), msg.DeliveryID)
			return err
		})
		if err != nil || finished {
			return err
		}

		started := time.Now()
		result := webhook.Result{Error: reasonSecret}
		if secrets, err := signingSecrets(keys, d); err != nil {
			// The operator removed a key that is still in use. It counts as an
			// attempt, so the schedule leaves three days to put it back.
			log.Error("webhook secret", "endpoint_id", d.EndpointID, "error", err)
		} else {
			result = sender.Send(ctx, webhook.Message{
				URL: d.Url, ID: d.EventID.String(), Body: []byte(d.Payload), Secrets: secrets,
			})
		}

		// When it was the drain that was cut off, and not the receiver, this
		// fails too, so the attempt does not count.
		var next error
		err = db.InTenantTx(ctx, pool, msg.TenantID, func(tx pgx.Tx) error {
			var err error
			next, err = record(ctx, store.New(tx), msg.DeliveryID, d, started, result)
			return err
		})
		if err != nil {
			return err
		}
		log.Info("webhook attempt", "endpoint_id", d.EndpointID, "attempt", d.AttemptCount+1,
			"status", result.Status, "error", result.Error, "duration_ms", time.Since(started).Milliseconds())
		return next
	}
}

// claim locks a delivery that is due and moves its next attempt behind this
// one, so that a second message for it waits. finished means that there is
// nothing to send, now or later; a Later error, that it is too early.
func claim(ctx context.Context, q *store.Queries, id uuid.UUID) (d store.GetDeliveryForAttemptRow, finished bool, err error) {
	d, err = q.GetDeliveryForAttempt(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return d, true, nil
	case err != nil:
		return d, false, fmt.Errorf("read delivery: %w", err)
	case d.Status != "pending":
		return d, true, nil
	case d.WaitSeconds > 0:
		return d, false, Later(time.Duration(d.WaitSeconds) * time.Second)
	case !d.Enabled:
		if err := q.EndDelivery(ctx, store.EndDeliveryParams{ID: id, Reason: reasonDisabled}); err != nil {
			return d, false, fmt.Errorf("end delivery: %w", err)
		}
		return d, true, nil
	}
	if err := q.ClaimDelivery(ctx, store.ClaimDeliveryParams{ID: id, LeaseSeconds: deliveryLease.Seconds()}); err != nil {
		return d, false, fmt.Errorf("claim delivery: %w", err)
	}
	return d, false, nil
}

// signingSecrets decrypts the current secret and, for 24 hours after a
// rotation, the previous one.
func signingSecrets(keys *webhook.Keyring, d store.GetDeliveryForAttemptRow) ([][]byte, error) {
	current, err := keys.Open(d.EndpointID, d.SecretKeyID, d.SecretCiphertext)
	if err != nil {
		return nil, err
	}
	if !d.PreviousSecretValid {
		return [][]byte{current}, nil
	}
	previous, err := keys.Open(d.EndpointID, *d.PreviousSecretKeyID, d.PreviousSecretCiphertext)
	if err != nil {
		return nil, err
	}
	return [][]byte{current, previous}, nil
}

// record writes down one attempt and what follows from it. The first result
// is nil when the delivery is finished, or a Later with the wait until the
// next attempt.
func record(ctx context.Context, q *store.Queries, id uuid.UUID, d store.GetDeliveryForAttemptRow, started time.Time, r webhook.Result) (next, err error) {
	finish := store.FinishDeliveryAttemptParams{ID: id, AttemptsBefore: d.AttemptCount, StartedAt: &started, Status: "succeeded"}
	if r.Status != 0 {
		status := int16(r.Status) //nolint:gosec // G115: net/http accepts three digits
		finish.ResponseStatus = &status
	}
	gone := r.Status == http.StatusGone
	if r.Error != "" {
		finish.Error, finish.Status = &r.Error, "dead"
		if wait, ok := webhook.NextAttempt(int(d.AttemptCount)+1, r.RetryAfter, rand.Float64()); ok && !gone { //nolint:gosec // G404: jitter, not a secret
			seconds := wait.Seconds()
			finish.Status, finish.WaitSeconds, next = "pending", &seconds, Later(wait)
		}
	}
	n, err := q.FinishDeliveryAttempt(ctx, finish)
	if err != nil {
		return nil, fmt.Errorf("record attempt: %w", err)
	}
	if n == 0 {
		return nil, errors.New("another message recorded this attempt")
	}
	if err := q.InsertWebhookAttempt(ctx, store.InsertWebhookAttemptParams{
		DeliveryID: id, StartedAt: started, DurationMs: int32(time.Since(started).Milliseconds()), //nolint:gosec // G115: seconds
		ResponseStatus: finish.ResponseStatus, Error: finish.Error,
	}); err != nil {
		return nil, fmt.Errorf("log attempt: %w", err)
	}
	if !gone {
		return next, nil
	}
	n, err = q.DisableWebhookEndpoint(ctx, store.DisableWebhookEndpointParams{ID: d.EndpointID, Url: d.Url, Reason: reasonGone})
	if err != nil {
		return nil, fmt.Errorf("disable endpoint: %w", err)
	}
	if n > 0 {
		if err := q.InsertSystemAuditLog(ctx, store.InsertSystemAuditLogParams{
			Action: "webhook_endpoint.disable", SubjectType: "webhook_endpoint", SubjectID: d.EndpointID,
		}); err != nil {
			return nil, fmt.Errorf("audit disabled endpoint: %w", err)
		}
	}
	return nil, nil
}

// DeliveryGivenUp returns the GivenUp hook of DeliveryQueue: a delivery whose
// message is given up is dead, not pending with nothing working on it.
func DeliveryGivenUp(pool *pgxpool.Pool) Handler {
	return func(ctx context.Context, m Message) error {
		var msg deliveryMessage
		if json.Unmarshal(m.Body, &msg) != nil {
			return nil // the drain has logged the message; no delivery to end
		}
		return db.InTenantTx(ctx, pool, msg.TenantID, func(tx pgx.Tx) error {
			if err := store.New(tx).EndDelivery(ctx, store.EndDeliveryParams{ID: msg.DeliveryID, Reason: reasonGivenUp}); err != nil {
				return fmt.Errorf("end delivery: %w", err)
			}
			return nil
		})
	}
}
