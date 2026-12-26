package admin

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

// ReencryptWebhookSecrets encrypts every signing secret with the current key
// of the keyring, so that an older key can be removed from it (ADR 0027). A
// previous secret that has expired signs nothing any more; it is deleted,
// because otherwise it would still name the old key. It returns the number
// of endpoints whose secrets it encrypted.
//
// It is one transaction: when one secret does not open, nothing changes.
// The rows stay locked meanwhile, so a client's rotation waits instead of
// being overwritten.
func ReencryptWebhookSecrets(ctx context.Context, db Beginner, keys *webhook.Keyring) (int, error) {
	type endpoint struct {
		ID               uuid.UUID
		TenantID         uuid.UUID
		Secret, Previous []byte
		KeyID            string
		PreviousKeyID    *string // nil without a previous secret
	}
	var endpoints []endpoint
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			update app.webhook_endpoints
			set previous_secret_ciphertext = null, previous_secret_key_id = null, previous_secret_expires_at = null
			where previous_secret_expires_at <= now() and previous_secret_key_id <> $1`, keys.Current()); err != nil {
			return fmt.Errorf("delete expired secrets: %w", err)
		}
		rows, err := tx.Query(ctx, `
			select id, tenant_id, secret_ciphertext, previous_secret_ciphertext, secret_key_id, previous_secret_key_id
			from app.webhook_endpoints
			where secret_key_id <> $1 or previous_secret_key_id <> $1
			order by id
			for update`, keys.Current())
		if err != nil {
			return fmt.Errorf("read webhook endpoints: %w", err)
		}
		endpoints, err = pgx.CollectRows(rows, pgx.RowToStructByPos[endpoint])
		if err != nil {
			return fmt.Errorf("read webhook endpoints: %w", err)
		}
		for _, e := range endpoints {
			secret, err := keys.Open(e.ID, e.KeyID, e.Secret)
			if err != nil {
				return fmt.Errorf("webhook endpoint %s: %w", e.ID, err)
			}
			e.Secret, e.KeyID = keys.Seal(e.ID, secret)
			if e.PreviousKeyID != nil {
				previous, err := keys.Open(e.ID, *e.PreviousKeyID, e.Previous)
				if err != nil {
					return fmt.Errorf("webhook endpoint %s, previous secret: %w", e.ID, err)
				}
				e.Previous, *e.PreviousKeyID = keys.Seal(e.ID, previous)
			}
			if _, err := tx.Exec(ctx, `
				update app.webhook_endpoints
				set secret_ciphertext = $2, secret_key_id = $3, previous_secret_ciphertext = $4, previous_secret_key_id = $5
				where id = $1`, e.ID, e.Secret, e.KeyID, e.Previous, e.PreviousKeyID); err != nil {
				return fmt.Errorf("webhook endpoint %s: %w", e.ID, err)
			}
			if _, err := tx.Exec(ctx, `
				insert into app.audit_log (tenant_id, actor_type, action, subject_type, subject_id, details)
				values ($1, 'system', 'webhook_endpoint.reencrypt', 'webhook_endpoint', $2, jsonb_build_object('key_id', $3::text))`,
				e.TenantID, e.ID, e.KeyID); err != nil {
				return fmt.Errorf("insert audit log: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(endpoints), nil
}
