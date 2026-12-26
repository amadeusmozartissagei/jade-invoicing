package httpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/shopspring/decimal"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicecalc"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
)

const auditPayment = "payment"

// RecordPayment records money that arrived for an issued invoice (ADR 0025,
// P1 to P5). A payment is a fact, so it is accepted when it is more than what
// is due, and nothing can change it afterwards.
func (h *handlers) RecordPayment(ctx context.Context, req api.RecordPaymentRequestObject) (api.RecordPaymentResponseObject, error) {
	in := req.Body
	t := tenantFrom(ctx).tenant
	minor := minorUnits(t)
	amount := decimal.RequireFromString(in.Amount) // pattern-checked by the contract
	today, err := tenantToday(t)
	if err != nil {
		return nil, err
	}
	invalid := func(errs fieldErrors) api.RecordPaymentResponseObject {
		return api.RecordPayment422ApplicationProblemPlusJSONResponse{
			UnprocessableContentApplicationProblemPlusJSONResponse: api.UnprocessableContentApplicationProblemPlusJSONResponse{
				Body: errs.problem(ctx, problem.ValidationFailed),
			},
		}
	}
	var errs fieldErrors
	if !amount.IsPositive() {
		errs.add("/amount", codeMustBePositive, "amount must be greater than 0")
	} else if !invoicecalc.FitsCurrency(amount, minor) {
		errs.add("/amount", codeTooManyDecimals, fmt.Sprintf("%s amounts have at most %d decimals.", t.Currency, minor))
	}
	if in.PaidOn.After(today) {
		errs.add("/paid_on", codeOutOfRange, "paid_on is after today, "+today.Format(openapi_types.DateFormat)+" in the tenant's time zone.")
	}
	if len(errs) > 0 {
		return invalid(errs), nil
	}

	// The lock puts the payments of one invoice in an order, and keeps a void
	// or a correction out until this one is committed.
	q := queries(ctx)
	ids := []string{req.Id.String()}
	rows, err := q.LockInvoices(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock invoice: %w", err)
	}
	if len(rows) == 0 {
		return api.RecordPayment404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: invoiceNotFound(ctx)},
		}, nil
	}
	inv := rows[0]
	if !creditable(inv) {
		return api.RecordPayment409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{
				Body: problem.New(problem.PaymentNotAllowed, RequestID(ctx), fmt.Sprintf(
					"The document is a %s %s; payments are recorded for an issued invoice or corrected invoice.", inv.Status, inv.DocumentType)),
			},
		}, nil
	}

	before := decimal.Zero
	sums, err := q.SumPayments(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("sum payments: %w", err)
	}
	if len(sums) > 0 {
		before = sums[0].AmountPaid
	}
	after := before.Add(amount)
	if !invoicecalc.FitsCurrency(after, minor) {
		errs.add("/amount", codeOutOfRange, "The invoice's payments would exceed 16 digits before the decimal point.")
		return invalid(errs), nil
	}
	p, err := q.InsertPayment(ctx, store.InsertPaymentParams{
		InvoiceID: inv.ID, Amount: amount, PaidOn: in.PaidOn.Time, Method: value(in.Method), ExternalRef: value(in.ExternalRef),
	})
	if err != nil {
		return nil, fmt.Errorf("insert payment: %w", err)
	}
	if err := audit(ctx, "payment.record", auditPayment, p.ID, nil); err != nil {
		return nil, err
	}
	// Only the payment that reaches the amount due makes the invoice paid. An
	// invoice with nothing due was paid when it was issued (issueDraft).
	if before.LessThan(inv.AmountDue) && after.GreaterThanOrEqual(inv.AmountDue) {
		body, err := loadInvoice(ctx, inv)
		if err != nil {
			return nil, err
		}
		if err := emitEvent(ctx, api.InvoicePaid, body); err != nil {
			return nil, err
		}
	}
	return api.RecordPayment201JSONResponse{Body: paymentBody(p, minor)}, nil
}

// ListPayments returns an invoice's payments, oldest first. A document that
// takes no payments has an empty list.
func (h *handlers) ListPayments(ctx context.Context, req api.ListPaymentsRequestObject) (api.ListPaymentsResponseObject, error) {
	q := queries(ctx)
	if _, err := q.GetInvoice(ctx, req.Id); errors.Is(err, pgx.ErrNoRows) {
		return api.ListPayments404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: invoiceNotFound(ctx)},
		}, nil
	} else if err != nil {
		return nil, fmt.Errorf("read invoice: %w", err)
	}
	rows, err := q.ListPayments(ctx, []string{req.Id.String()})
	if err != nil {
		return nil, fmt.Errorf("list payments: %w", err)
	}
	minor := minorUnits(tenantFrom(ctx).tenant)
	data := make([]api.Payment, 0, len(rows))
	for _, p := range rows {
		data = append(data, paymentBody(p, minor))
	}
	var out api.ListPayments200JSONResponse
	out.Body.Data = data
	return out, nil
}

func paymentBody(p store.AppPayment, minor int32) api.Payment {
	return api.Payment{
		Id: p.ID, InvoiceId: p.InvoiceID, Amount: p.Amount.StringFixed(minor), PaidOn: openapi_types.Date{Time: p.PaidOn},
		Method: orNull(p.Method), ExternalRef: orNull(p.ExternalRef), CreatedAt: p.CreatedAt.UTC(),
	}
}
