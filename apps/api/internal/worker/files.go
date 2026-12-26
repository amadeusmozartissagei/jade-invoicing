package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
)

// fileType is how one kind of file is stored. The bucket's allowed MIME
// types (migration 20261226140000) must include every contentType.
type fileType struct {
	kind, extension, contentType string
}

var (
	pdfFile       = fileType{KindPDF, "pdf", "application/pdf"}
	xrechnungFile = fileType{KindXRechnung, "xml", "application/xml"}
)

// Storage keys hold the content hash, so an object is never replaced by
// different bytes (ADR 0017, D2).
func (t fileType) key(tenantID, invoiceID uuid.UUID, sha []byte) string {
	return FilePrefix(tenantID, invoiceID) + fmt.Sprintf("%s/%s.%s", t.kind, hex.EncodeToString(sha), t.extension)
}

// FilePrefix is what the keys of all files of one document start with, and
// no other key.
func FilePrefix(tenantID, invoiceID uuid.UUID) string {
	return fmt.Sprintf("%s/%s/", tenantID, invoiceID)
}

// makeFile returns the handler of a queue that makes one kind of file:
//
//  1. in a tenant transaction, stop if the document already has the file, or
//     else read the document;
//  2. make the file, outside any transaction;
//  3. upload it under the content hash;
//  4. in a second tenant transaction, insert the invoice_files row, keeping
//     an existing one, and end the file's job.
//
// Every step is safe to repeat, because the same document gives the same
// bytes: a retry uploads them to the same key, and the row is inserted once.
// Besides the bytes, content returns the checks its generator passes in CI.
func makeFile(pool *pgxpool.Pool, log *slog.Logger, files *objstore.Store, t fileType,
	content func(context.Context, Document) (file []byte, checkedWith []string, err error),
) Handler {
	return func(ctx context.Context, m Message) error {
		msg, err := parseFileMessage(m)
		if err != nil {
			return err
		}
		tenantID, invoiceID := msg.TenantID, msg.InvoiceID

		var doc Document
		done := false
		err = db.InTenantTx(ctx, pool, tenantID, func(tx pgx.Tx) error {
			q := store.New(tx)
			if _, err := q.GetInvoiceFile(ctx, store.GetInvoiceFileParams{InvoiceID: invoiceID, Kind: t.kind}); err == nil {
				done = true
				return nil
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read invoice file: %w", err)
			}
			doc, err = readDocument(ctx, q, invoiceID)
			return err
		})
		if err != nil {
			return err
		}
		if done {
			log.Info("file already made", "kind", t.kind, "invoice_id", invoiceID)
			return nil
		}

		file, checkedWith, err := content(ctx, doc)
		if err != nil {
			return err
		}
		sha := sha256.Sum256(file)
		key := t.key(tenantID, invoiceID, sha[:])
		if err := files.Put(ctx, key, file, t.contentType); err != nil {
			return err
		}
		return db.InTenantTx(ctx, pool, tenantID, func(tx pgx.Tx) error {
			q := store.New(tx)
			_, err := q.InsertInvoiceFile(ctx, store.InsertInvoiceFileParams{
				InvoiceID: invoiceID, Kind: t.kind, StoragePath: key, ContentType: t.contentType,
				ByteSize: int64(len(file)), Sha256: sha[:], GeneratorCheckedWith: checkedWith,
			})
			if err != nil {
				return fmt.Errorf("insert invoice file: %w", err)
			}
			if err := q.DeleteInvoiceFileJob(ctx, store.DeleteInvoiceFileJobParams{InvoiceID: invoiceID, Kind: t.kind}); err != nil {
				return fmt.Errorf("end file job: %w", err)
			}
			return nil
		})
	}
}

// Document is a document as its files need it. Of an issued one, only what
// is fixed at issue goes into a file (ADR 0017, D3).
type Document struct {
	Invoice    store.AppInvoice
	Lines      []store.AppInvoiceLine
	Breakdowns []store.AppInvoiceTaxBreakdown
	Parties    []store.AppInvoiceParty
	// Preceding is the invoice a credit note or corrected invoice refers to.
	Preceding *store.AppInvoice
}

func readDocument(ctx context.Context, q *store.Queries, id uuid.UUID) (Document, error) {
	var d Document
	var err error
	if d.Invoice, err = readIssued(ctx, q, id); err != nil {
		return d, err
	}
	ids := []string{id.String()}
	if d.Lines, err = q.ListInvoiceLines(ctx, ids); err != nil {
		return d, fmt.Errorf("read lines: %w", err)
	}
	if d.Breakdowns, err = q.ListTaxBreakdowns(ctx, ids); err != nil {
		return d, fmt.Errorf("read breakdowns: %w", err)
	}
	if d.Parties, err = q.ListInvoiceParties(ctx, ids); err != nil {
		return d, fmt.Errorf("read parties: %w", err)
	}
	if d.Invoice.PrecedingInvoiceID != nil {
		prev, err := readIssued(ctx, q, *d.Invoice.PrecedingInvoiceID)
		if err != nil {
			return d, fmt.Errorf("preceding: %w", err)
		}
		d.Preceding = &prev
	}
	return d, nil
}

func readIssued(ctx context.Context, q *store.Queries, id uuid.UUID) (store.AppInvoice, error) {
	inv, err := q.GetInvoice(ctx, id)
	if err != nil {
		return inv, fmt.Errorf("read invoice: %w", err)
	}
	if inv.Number == nil || inv.IssueDate == nil || inv.IssuedAt == nil {
		return inv, fmt.Errorf("invoice %s is not issued", id)
	}
	return inv, nil
}
