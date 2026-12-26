package worker

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DeliveryQueue has one message for each webhook delivery that is not
// finished (ADR 0016, I6).
const DeliveryQueue = "webhook_deliveries"

// EnqueueDelivery asks for a delivery, in the caller's transaction.
func EnqueueDelivery(ctx context.Context, tx pgx.Tx, tenantID, deliveryID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `select pgmq.send($1, jsonb_build_object('delivery_id', $2::text, 'tenant_id', $3::text))`,
		DeliveryQueue, deliveryID.String(), tenantID.String()); err != nil {
		return fmt.Errorf("enqueue delivery: %w", err)
	}
	return nil
}
