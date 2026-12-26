package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// Erasing a customer, exporting its data, and erasing documents whose
// retention period is over (ADR 0026).

// A page of an export ends at whichever comes first. Vercel refuses a
// response over 4.5 MB (ADR 0001); the rest is room for the customer and for
// one document that is over the limit by itself.
const (
	exportDocuments = 100
	exportBytes     = 3_000_000
)

// EraseCustomer deletes what no law makes the tenant keep. The issued
// documents stay; they are restricted because their customer is erased (E4).
func (h *handlers) EraseCustomer(ctx context.Context, req api.EraseCustomerRequestObject) (api.EraseCustomerResponseObject, error) {
	q := queries(ctx)
	if err := q.LockCustomerInvoices(ctx, req.Id); err != nil {
		return nil, fmt.Errorf("lock the customer's invoices: %w", err)
	}
	c, err := q.LockCustomer(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.EraseCustomer404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: customerNotFound(ctx)},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock customer: %w", err)
	}

	var drafts int64
	erasing := c.ErasedAt == nil
	if erasing {
		if drafts, err = q.DeleteCustomerDrafts(ctx, c.ID); err != nil {
			return nil, fmt.Errorf("delete drafts: %w", err)
		}
		if err := q.DeleteStoredAnswers(ctx, c.ID.String()); err != nil {
			return nil, fmt.Errorf("delete stored answers: %w", err)
		}
		if c, err = q.EraseCustomer(ctx, c.ID); err != nil {
			return nil, fmt.Errorf("erase customer: %w", err)
		}
	}
	kept, err := q.SummarizeKeptDocuments(ctx, c.ID)
	if err != nil {
		return nil, fmt.Errorf("summarize kept documents: %w", err)
	}
	if erasing {
		if err := auditDetails(ctx, "customer.erase", auditCustomer, c.ID, map[string]any{
			"deleted_drafts": drafts, "kept_documents": kept.Documents,
		}); err != nil {
			return nil, err
		}
	}
	keptUntil := nullable.NewNullNullable[openapi_types.Date]()
	if kept.Documents > 0 {
		keptUntil = nullable.NewNullableWithValue(openapi_types.Date{Time: kept.KeptUntil})
	}
	return api.EraseCustomer200JSONResponse{Body: api.CustomerErasure{
		CustomerId: c.ID, ErasedAt: c.ErasedAt.UTC(), DeletedDrafts: int(drafts),
		KeptDocuments: int(kept.Documents), OpenDocuments: int(kept.OpenDocuments), KeptUntil: keptUntil,
	}}, nil
}

// ExportCustomer returns all data about one customer, erased or not (E6).
func (h *handlers) ExportCustomer(ctx context.Context, req api.ExportCustomerRequestObject) (api.ExportCustomerResponseObject, error) {
	q := queries(ctx)
	c, err := q.GetCustomerOrErased(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.ExportCustomer404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: customerNotFound(ctx)},
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read customer: %w", err)
	}

	params := store.ListCustomerDocumentsParams{CustomerID: c.ID, RowLimit: exportDocuments + 1}
	filter := listFilter("export", c.ID.String())
	if req.Params.Cursor != nil {
		at, id, ok := decodeCursor(*req.Params.Cursor, filter)
		if !ok {
			return api.ExportCustomer400ApplicationProblemPlusJSONResponse{
				BadRequestApplicationProblemPlusJSONResponse: api.BadRequestApplicationProblemPlusJSONResponse{
					Body: problem.New(problem.BadRequest, RequestID(ctx),
						"The cursor is malformed or was issued for another customer. Start again without a cursor."),
				},
			}, nil
		}
		params.AfterCreatedAt, params.AfterID = &at, &id
	}
	rows, err := q.ListCustomerDocuments(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list the customer's documents: %w", err)
	}
	docs, err := h.exportedDocuments(ctx, rows[:min(len(rows), exportDocuments)])
	if err != nil {
		return nil, err
	}
	n, err := pageBySize(docs, exportBytes)
	if err != nil {
		return nil, err
	}

	out := api.CustomerExport{
		CustomerId: c.ID, ErasedAt: timeOrNull(c.ErasedAt), Customer: nullable.NewNullNullable[api.Customer](),
		Documents: docs[:n], NextCursor: nullable.NewNullNullable[api.NextCursor](),
	}
	if c.ErasedAt == nil {
		out.Customer = nullable.NewNullableWithValue(customerBody(c))
	}
	if n < len(rows) {
		out.NextCursor = nullable.NewNullableWithValue(encodeCursor(rows[n-1].CreatedAt, rows[n-1].ID, filter))
	}
	return api.ExportCustomer200JSONResponse{Body: out}, nil
}

func (h *handlers) exportedDocuments(ctx context.Context, rows []store.AppInvoice) ([]api.ExportedDocument, error) {
	invoices, err := loadInvoices(ctx, rows)
	if err != nil {
		return nil, err
	}
	out := make([]api.ExportedDocument, len(rows))
	byID := make(map[uuid.UUID]*api.ExportedDocument, len(rows))
	ids := make([]string, len(rows))
	for i, inv := range invoices {
		out[i] = api.ExportedDocument{Invoice: inv, Payments: []api.Payment{}, Files: []api.InvoiceFile{}}
		byID[inv.Id], ids[i] = &out[i], inv.Id.String()
	}
	q := queries(ctx)
	payments, err := q.ListPayments(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list payments: %w", err)
	}
	minor := minorUnits(tenantFrom(ctx).tenant)
	for _, p := range payments {
		d := byID[p.InvoiceID]
		d.Payments = append(d.Payments, paymentBody(p, minor))
	}
	files, err := q.ListInvoiceFiles(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	bodies, err := h.fileBodies(ctx, files)
	if err != nil {
		return nil, err
	}
	for i, f := range files {
		d := byID[f.InvoiceID]
		d.Files = append(d.Files, bodies[i])
	}
	return out, nil
}

// pageBySize is how many of docs fit into limit bytes of JSON, and at least
// one, so that a client always gets on.
func pageBySize(docs []api.ExportedDocument, limit int) (int, error) {
	size := 0
	for i := range docs {
		b, err := json.Marshal(docs[i])
		if err != nil {
			return 0, fmt.Errorf("measure document: %w", err)
		}
		if size += len(b); size > limit && i > 0 {
			return i, nil
		}
	}
	return len(docs), nil
}

// EraseInvoice deletes a document whose retention period is over, after the
// tenant stated that nothing else makes it keep the document (E7).
func (h *handlers) EraseInvoice(ctx context.Context, req api.EraseInvoiceRequestObject) (api.EraseInvoiceResponseObject, error) {
	conflict := func(kind problem.Kind, detail string) api.EraseInvoiceResponseObject {
		return api.EraseInvoice409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(kind, RequestID(ctx), detail),
			},
		}
	}
	q := queries(ctx)
	rows, err := q.LockInvoices(ctx, []string{req.Id.String()})
	if err != nil {
		return nil, fmt.Errorf("lock invoice: %w", err)
	}
	if len(rows) == 0 {
		return api.EraseInvoice404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: invoiceNotFound(ctx)},
		}, nil
	}
	inv, t := rows[0], tenantFrom(ctx).tenant
	if inv.Status == "draft" {
		return conflict(problem.RetentionNotOver, "The document is a draft, which has no retention period. Delete it instead."), nil
	}
	today, err := tenantToday(t)
	if err != nil {
		return nil, err
	}
	if !today.After(*inv.RetentionUntil) {
		return conflict(problem.RetentionNotOver,
			"The document must be kept until the end of "+inv.RetentionUntil.Format(time.DateOnly)+"."), nil
	}
	if referenced, err := q.IsPreceding(ctx, inv.ID); err != nil {
		return nil, fmt.Errorf("read references: %w", err)
	} else if referenced {
		return conflict(problem.DocumentReferenced,
			"A credit note or corrected invoice refers to this document. Erase or delete that one first."), nil
	}

	if err := deleteDocument(ctx, inv.ID); err != nil {
		return nil, err
	}
	if err := auditDetails(ctx, "invoice.erase", auditInvoice, inv.ID, map[string]any{
		"number": inv.Number, "issue_date": dateString(inv.IssueDate), "retention_until": dateString(inv.RetentionUntil),
	}); err != nil {
		return nil, err
	}
	// Last, because Storage has no part in the transaction: when this fails,
	// the rows are still there and the client can ask again (E10).
	if h.files == nil {
		return nil, errStorageNotConfigured
	}
	if err := h.files.DeletePrefix(ctx, worker.FilePrefix(t.ID, inv.ID)); err != nil {
		return nil, err
	}
	return api.EraseInvoice200JSONResponse{Body: api.InvoiceErasure{InvoiceId: inv.ID, ErasedAt: time.Now().UTC()}}, nil
}

func deleteDocument(ctx context.Context, id uuid.UUID) error {
	q := queries(ctx)
	if err := q.DeleteDocumentPayments(ctx, id); err != nil {
		return fmt.Errorf("delete payments: %w", err)
	}
	if err := q.DeleteDocumentFiles(ctx, id); err != nil {
		return fmt.Errorf("delete files: %w", err)
	}
	if err := q.DeleteDocumentFileJobs(ctx, id); err != nil {
		return fmt.Errorf("delete file jobs: %w", err)
	}
	if n, err := q.DeleteDocument(ctx, id); err != nil || n != 1 {
		return fmt.Errorf("delete document: %d rows, %w", n, err)
	}
	if err := q.DeleteStoredAnswers(ctx, id.String()); err != nil {
		return fmt.Errorf("delete stored answers: %w", err)
	}
	return nil
}
