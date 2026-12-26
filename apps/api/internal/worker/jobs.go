package worker

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
)

// A file job is one file of an issued document that does not exist yet
// (app.invoice_file_jobs, ADR 0019). It starts pending, with a message in the
// queue of its kind; it ends when the file exists, or becomes failed when the
// queue gives the message up.

// The kinds of files, as in app.invoice_files.kind.
const (
	KindPDF       = "pdf"
	KindXRechnung = "xrechnung"
)

// The queues that make them. Each kind has its own, so a file that cannot be
// made never holds up the other one (ADR 0020, X7).
const (
	RenderQueue    = "render_pdf"
	XRechnungQueue = "write_xrechnung"
)

// queueOf names the queue that makes each kind of file.
var queueOf = map[string]string{KindPDF: RenderQueue, KindXRechnung: XRechnungQueue}

type fileMessage struct {
	TenantID  uuid.UUID `json:"tenant_id"`
	InvoiceID uuid.UUID `json:"invoice_id"`
}

func parseFileMessage(m Message) (fileMessage, error) {
	var msg fileMessage
	if err := json.Unmarshal(m.Body, &msg); err != nil {
		return msg, fmt.Errorf("decode message: %w", err)
	}
	return msg, nil
}

// Enqueue asks for one file of an issued document, in the caller's
// transaction. The message holds IDs only: pgmq's tables have no RLS. A
// second message for the same file is harmless, because the handlers stop
// when the file exists.
func Enqueue(ctx context.Context, tx pgx.Tx, kind string, tenantID, invoiceID uuid.UUID) error {
	queue, ok := queueOf[kind]
	if !ok {
		return fmt.Errorf("no queue makes %q files", kind)
	}
	if _, err := tx.Exec(ctx, `select pgmq.send($1, jsonb_build_object('tenant_id', $2::text, 'invoice_id', $3::text))`,
		queue, tenantID.String(), invoiceID.String()); err != nil {
		return fmt.Errorf("enqueue %s: %w", kind, err)
	}
	return nil
}

// FileGivenUp returns the GivenUp hook of the queue that makes kind: it marks
// the job as failed. The cause stays in the log, because clients read the
// status. A message that names no document has no job to mark.
func FileGivenUp(pool *pgxpool.Pool, kind string) Handler {
	return func(ctx context.Context, m Message) error {
		msg, err := parseFileMessage(m)
		if err != nil {
			return nil //nolint:nilerr // the drain has logged the message; no document to mark
		}
		return db.InTenantTx(ctx, pool, msg.TenantID, func(tx pgx.Tx) error {
			err := store.New(tx).FailInvoiceFile(ctx, store.FailInvoiceFileParams{InvoiceID: msg.InvoiceID, Kind: kind})
			if err != nil {
				return fmt.Errorf("mark file as failed: %w", err)
			}
			return nil
		})
	}
}
