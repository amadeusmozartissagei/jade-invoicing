package admin

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// RequeuedFile is a failed file that is pending again.
type RequeuedFile struct {
	TenantID  uuid.UUID
	InvoiceID uuid.UUID
	Kind      string
}

// RequeueFiles queues failed files again: those of one document, or every
// failed file when invoiceID is nil. It must run as a role that bypasses RLS
// (postgres).
//
// Only a failed file is queued, so repeating the call adds nothing. Even a
// surplus message could not make a second file: the handlers stop when the
// file exists, and app.invoice_files holds one row for each document and kind.
func RequeueFiles(ctx context.Context, db Beginner, invoiceID *uuid.UUID) ([]RequeuedFile, error) {
	var files []RequeuedFile
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			update app.invoice_file_jobs set status = 'pending'
			where status = 'failed' and ($1::uuid is null or invoice_id = $1)
			returning tenant_id, invoice_id, kind`, invoiceID)
		if err != nil {
			return fmt.Errorf("reset failed files: %w", err)
		}
		files, err = pgx.CollectRows(rows, pgx.RowToStructByPos[RequeuedFile])
		if err != nil {
			return fmt.Errorf("reset failed files: %w", err)
		}
		for _, f := range files {
			if err := worker.Enqueue(ctx, tx, f.Kind, f.TenantID, f.InvoiceID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				insert into app.audit_log (tenant_id, actor_type, action, subject_type, subject_id, details)
				values ($1, 'system', 'invoice_file.requeue', 'invoice', $2, jsonb_build_object('kind', $3::text))`,
				f.TenantID, f.InvoiceID, f.Kind); err != nil {
				return fmt.Errorf("insert audit log: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}
