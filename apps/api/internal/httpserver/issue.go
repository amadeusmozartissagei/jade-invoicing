package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/cii"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicecalc"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// IssueInvoice issues a draft (data-model.md, "Invoice lifecycle"; ADR 0016).
func (h *handlers) IssueInvoice(ctx context.Context, req api.IssueInvoiceRequestObject) (api.IssueInvoiceResponseObject, error) {
	out, err := issueDraft(ctx, req.Id, req.Params.IfMatch, issueOptions{})
	if err != nil {
		return nil, err
	}
	if p := out.problem; p != nil {
		switch p.Status {
		case 404:
			return api.IssueInvoice404ApplicationProblemPlusJSONResponse{
				NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: *p},
			}, nil
		case 412:
			return api.IssueInvoice412ApplicationProblemPlusJSONResponse{
				PreconditionFailedApplicationProblemPlusJSONResponse: api.PreconditionFailedApplicationProblemPlusJSONResponse{Body: *p},
			}, nil
		default:
			return api.IssueInvoice409ApplicationProblemPlusJSONResponse{
				ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{Body: *p},
			}, nil
		}
	}
	return api.IssueInvoice200JSONResponse{Body: out.body}, nil
}

// VoidInvoice issues a credit note for the full amount and marks the
// original voided, in one transaction (ADR 0007, D4).
func (h *handlers) VoidInvoice(ctx context.Context, req api.VoidInvoiceRequestObject) (api.VoidInvoiceResponseObject, error) {
	q := queries(ctx)
	conflict := func(p api.Problem) api.VoidInvoiceResponseObject {
		return api.VoidInvoice409ApplicationProblemPlusJSONResponse{
			ConflictApplicationProblemPlusJSONResponse: api.ConflictApplicationProblemPlusJSONResponse{Body: p},
		}
	}

	rows, err := q.LockInvoices(ctx, []string{req.Id.String()})
	if err != nil {
		return nil, fmt.Errorf("lock invoice: %w", err)
	}
	if len(rows) == 0 {
		return api.VoidInvoice404ApplicationProblemPlusJSONResponse{
			NotFoundApplicationProblemPlusJSONResponse: api.NotFoundApplicationProblemPlusJSONResponse{Body: invoiceNotFound(ctx)},
		}, nil
	}
	orig := rows[0]
	if !creditable(orig) {
		return conflict(problem.New(problem.InvoiceNotIssued, RequestID(ctx), fmt.Sprintf(
			"The document is a %s %s; only an issued invoice or corrected invoice can be voided.", orig.Status, orig.DocumentType))), nil
	}
	// The credit note mirrors the original: same customer, series, dates,
	// and lines. If credit notes already exist, issuing it fails with
	// credit_exceeds_invoice and the whole void rolls back.
	//
	// Only in Japan is its date another one: a return invoice states the day
	// of the return, here today, and the day of the original sale, which the
	// PDF takes from the original [NTA-QA-FULL 問60] (ADR 0019).
	supplyDate, periodStart, periodEnd := orig.SupplyDate, orig.SupplyPeriodStart, orig.SupplyPeriodEnd
	if orig.Jurisdiction == "JP" {
		today, err := tenantToday(tenantFrom(ctx).tenant)
		if err != nil {
			return nil, err
		}
		supplyDate, periodStart, periodEnd = &today, nil, nil
	}
	lines, err := q.ListInvoiceLines(ctx, []string{orig.ID.String()})
	if err != nil {
		return nil, fmt.Errorf("read lines: %w", err)
	}
	src := draftFromRow(orig, lines)
	// The PDF prints it, so it is in the language of the document.
	note := "Storno der Rechnung " + *orig.Number + ": " + req.Body.Reason
	if orig.Jurisdiction == "JP" {
		note = "請求書番号" + *orig.Number + "の取消し：" + req.Body.Reason
	}
	cn, err := q.CreateInvoice(ctx, store.CreateInvoiceParams{
		DocumentType:       "credit_note",
		CustomerID:         orig.CustomerID,
		SeriesID:           orig.SeriesID,
		PrecedingInvoiceID: &orig.ID,
		Jurisdiction:       orig.Jurisdiction,
		Currency:           orig.Currency,
		SupplyDate:         supplyDate,
		SupplyPeriodStart:  periodStart,
		SupplyPeriodEnd:    periodEnd,
		BuyerReference:     orig.BuyerReference,
		OrderReference:     orig.OrderReference,
		Note:               &note,
		PrepaidAmount:      decimal.Zero,
	})
	if err != nil {
		return nil, fmt.Errorf("create credit note: %w", err)
	}
	minor, _ := invoicecalc.MinorUnits(orig.Currency)
	res, err := invoicecalc.Calculate(calcLines(src.Lines), invoicecalc.Params{
		MinorUnits: minor, Rounding: invoicecalc.Rounding(*orig.TaxRounding),
	})
	if err != nil {
		return nil, fmt.Errorf("compute credit note: %w", err)
	}
	if err := writeLines(ctx, cn.ID, src.Lines, res); err != nil {
		return nil, err
	}
	if err := audit(ctx, "invoice.create", auditInvoice, cn.ID, nil); err != nil {
		return nil, err
	}

	out, err := issueDraft(ctx, cn.ID, nil, issueOptions{rounding: invoicecalc.Rounding(*orig.TaxRounding), partiesOf: &orig.ID})
	if err != nil {
		return nil, err
	}
	if out.problem != nil {
		// The copy of an issued invoice is complete by construction; the
		// only way here is a rate made invalid by a later migration.
		return conflict(*out.problem), nil
	}

	if n, err := q.MarkInvoiceVoided(ctx, store.MarkInvoiceVoidedParams{ID: orig.ID, VoidReason: req.Body.Reason}); err != nil || n != 1 {
		return nil, fmt.Errorf("mark voided: %d rows, %w", n, err)
	}
	voided, err := q.GetInvoice(ctx, orig.ID)
	if err != nil {
		return nil, fmt.Errorf("read voided invoice: %w", err)
	}
	voidedBody, err := loadInvoice(ctx, voided)
	if err != nil {
		return nil, err
	}
	if err := emitEvent(ctx, api.InvoiceVoided, voidedBody); err != nil {
		return nil, err
	}
	if err := audit(ctx, "invoice.void", auditInvoice, orig.ID, nil); err != nil {
		return nil, err
	}

	return api.VoidInvoice200JSONResponse{Body: api.VoidResult{VoidedInvoice: voidedBody, CreditNote: out.body}}, nil
}

// issueOptions are set by void, whose credit note mirrors the original.
type issueOptions struct {
	rounding  invoicecalc.Rounding // the original's rounding, not the tenant's current one
	partiesOf *uuid.UUID           // copy the parties of this issued document
}

type issueResult struct {
	issued  store.AppInvoice
	body    api.Invoice // the issued document as the API returns it
	problem *api.Problem
}

// issueDraft runs the issue transaction (data-model.md, "Invoice
// numbering"): lock, check, compute, number, copy the parties, mark issued,
// and write the events, all in the request's transaction. Any problem or
// error rolls all of it back, so a failed issue uses no number.
func issueDraft(ctx context.Context, id uuid.UUID, ifMatchTag *string, opts issueOptions) (issueResult, error) {
	q := queries(ctx)
	t := tenantFrom(ctx).tenant
	fail := func(kind problem.Kind, detail string) (issueResult, error) {
		p := problem.New(kind, RequestID(ctx), detail)
		return issueResult{problem: &p}, nil
	}

	// Lock order: invoice rows first, in id order, then the number series.
	head, err := q.GetInvoice(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		p := invoiceNotFound(ctx)
		return issueResult{problem: &p}, nil
	}
	if err != nil {
		return issueResult{}, fmt.Errorf("read invoice: %w", err)
	}
	ids := []string{id.String()}
	if head.PrecedingInvoiceID != nil {
		ids = append(ids, head.PrecedingInvoiceID.String())
	}
	rows, err := q.LockInvoices(ctx, ids)
	if err != nil {
		return issueResult{}, fmt.Errorf("lock invoices: %w", err)
	}
	var inv store.AppInvoice
	var orig *store.AppInvoice
	for i := range rows {
		if rows[i].ID == id {
			inv = rows[i]
		} else {
			orig = &rows[i]
		}
	}

	if inv.ID == uuid.Nil { // deleted between the read and the lock
		p := invoiceNotFound(ctx)
		return issueResult{problem: &p}, nil
	}
	if ifMatchTag != nil && !ifMatch(*ifMatchTag, inv.Version) {
		p := preconditionFailed(ctx, inv.Version)
		return issueResult{problem: &p}, nil
	}
	if inv.Status != "draft" {
		p := notDraft(ctx, inv)
		return issueResult{problem: &p}, nil
	}

	// The preceding document must still be open to credit or correction.
	if orig != nil {
		if inv.DocumentType == "corrected_invoice" && orig.Status == "corrected" {
			return fail(problem.CorrectionNotAllowed, "Another correction of this invoice has already been issued.")
		}
		if !creditable(*orig) {
			return fail(problem.InvoiceNotIssued, fmt.Sprintf(
				"The preceding document is a %s %s; only an issued invoice or corrected invoice can be credited or corrected.",
				orig.Status, orig.DocumentType))
		}
	}
	var credited decimal.Decimal
	if orig != nil {
		if credited, err = q.CreditedTotal(ctx, orig.ID); err != nil {
			return issueResult{}, fmt.Errorf("sum credit notes: %w", err)
		}
	}
	if orig != nil && inv.DocumentType == "corrected_invoice" {
		payments, err := q.CountPayments(ctx, orig.ID)
		if err != nil {
			return issueResult{}, fmt.Errorf("count payments: %w", err)
		}
		if payments > 0 || credited.IsPositive() {
			return fail(problem.CorrectionNotAllowed,
				"The invoice already has payments or credit notes; correcting it is not supported yet. Credit it instead.")
		}
	}

	// Completeness and the final computation.
	lines, err := q.ListInvoiceLines(ctx, []string{id.String()})
	if err != nil {
		return issueResult{}, fmt.Errorf("read lines: %w", err)
	}
	d := draftFromRow(inv, lines)
	var errs fieldErrors
	var parties []store.AppInvoiceParty
	needsXRechnung := false
	if opts.partiesOf == nil {
		seller, err := q.GetSellerProfile(ctx)
		if err != nil {
			return issueResult{}, fmt.Errorf("read seller profile: %w", err)
		}
		buyer, err := q.GetCustomer(ctx, inv.CustomerID)
		if err != nil {
			return issueResult{}, fmt.Errorf("read customer: %w", err)
		}
		partiesComplete(t, seller, buyer, &errs)
		parties = []store.AppInvoiceParty{sellerParty(seller), buyerParty(buyer)}
		domestic := domesticB2B(seller, buyer)
		if !domestic && d.Credits == nil {
			reverseChargeRefused(d.Lines, &errs)
		}
		// A small business may always send another kind of invoice (§ 34a
		// Satz 4 UStDV), so missing data never stops it.
		needsXRechnung = domestic && !slices.ContainsFunc(d.Lines, func(l draftLine) bool { return l.TaxCategory == invoicecalc.Exempt })
	} else if parties, err = q.ListInvoiceParties(ctx, []string{opts.partiesOf.String()}); err != nil {
		// A void's credit note names the parties of the invoice it cancels,
		// whatever changed since.
		return issueResult{}, fmt.Errorf("read parties: %w", err)
	}
	draftComplete(t, &d, &errs)
	rounding := taxRounding(t)
	if opts.rounding != "" {
		rounding = opts.rounding
	}
	res, err := checkDraft(ctx, t, rounding, &d, true, &errs)
	if err != nil {
		return issueResult{}, err
	}
	// Issue is the last moment to fill BT-10: a client can clear it on the
	// draft, and an e-invoice needs one. What a client cleared becomes the
	// placeholder, not the customer's default (ADR 0019).
	if t.Jurisdiction == "DE" && (inv.BuyerReference == nil || *inv.BuyerReference == "") {
		none := noBuyerReference
		inv.BuyerReference = &none
	}
	// The last moment for everything else an XRechnung needs, too: issued
	// documents cannot change (ADR 0020).
	makeXRechnung := false
	if t.Jurisdiction == "DE" {
		defects := cii.Check(cii.XRechnung, worker.Document{Invoice: inv, Lines: lines, Parties: parties}.CII())
		makeXRechnung = len(defects) == 0
		if needsXRechnung {
			xrechnungErrors(defects, &errs)
		}
	}
	if len(errs) > 0 {
		p := errs.problem(ctx, problem.InvoiceIncomplete)
		return issueResult{problem: &p}, nil
	}
	if orig != nil && inv.DocumentType == "credit_note" && credited.Add(res.TaxInclusiveTotal).GreaterThan(orig.TaxInclusiveTotal) {
		return fail(problem.CreditExceedsInvoice, fmt.Sprintf(
			"Credit notes for this invoice would total %s %s, more than its %s %s.",
			credited.Add(res.TaxInclusiveTotal).StringFixed(minorUnits(t)), t.Currency,
			orig.TaxInclusiveTotal.StringFixed(minorUnits(t)), t.Currency))
	}

	if n, err := q.FinishDraft(ctx, store.FinishDraftParams{
		ID: id, BuyerReference: inv.BuyerReference, LineNetTotal: res.LineNetTotal, TaxExclusiveTotal: res.TaxExclusiveTotal, TaxTotal: res.TaxTotal,
		TaxInclusiveTotal: res.TaxInclusiveTotal, AmountDue: res.AmountDue,
	}); err != nil || n != 1 {
		return issueResult{}, fmt.Errorf("finish draft: %d rows, %w", n, err)
	}
	if err := q.DeleteTaxBreakdowns(ctx, id); err != nil {
		return issueResult{}, fmt.Errorf("delete breakdowns: %w", err)
	}
	if err := writeBreakdowns(ctx, id, res); err != nil {
		return issueResult{}, err
	}

	for _, p := range parties {
		if err := insertParty(ctx, id, p); err != nil {
			return issueResult{}, err
		}
	}

	next, err := q.TakeNextNumber(ctx, inv.SeriesID)
	if err != nil {
		return issueResult{}, fmt.Errorf("take number: %w", err)
	}
	issueDate, err := tenantToday(t)
	if err != nil {
		return issueResult{}, err
	}
	if n, err := q.MarkInvoiceIssued(ctx, store.MarkInvoiceIssuedParams{
		ID:             id,
		SequenceValue:  next.SequenceValue,
		Number:         next.Number,
		IssueDate:      issueDate,
		RetentionUntil: retentionUntil(t, issueDate),
		TaxRounding:    string(rounding),
	}); err != nil || n != 1 {
		return issueResult{}, fmt.Errorf("mark issued: %d rows, %w", n, err)
	}
	issued, err := q.GetInvoice(ctx, id)
	if err != nil {
		return issueResult{}, fmt.Errorf("read issued invoice: %w", err)
	}

	eventType := api.InvoiceIssued
	if issued.DocumentType == "credit_note" {
		eventType = api.CreditNoteIssued
	}
	body, err := loadInvoice(ctx, issued)
	if err != nil {
		return issueResult{}, err
	}
	if err := emitEvent(ctx, eventType, body); err != nil {
		return issueResult{}, err
	}
	// With nothing left to pay, no payment will send this one (ADR 0025, P5).
	if s, err := body.PaymentStatus.Get(); err == nil && s == api.InvoicePaymentStatusPaid {
		if err := emitEvent(ctx, api.InvoicePaid, body); err != nil {
			return issueResult{}, err
		}
	}
	if err := requestFile(ctx, worker.KindPDF, id); err != nil {
		return issueResult{}, err
	}
	if makeXRechnung {
		if err := requestFile(ctx, worker.KindXRechnung, id); err != nil {
			return issueResult{}, err
		}
	}
	if err := audit(ctx, "invoice.issue", auditInvoice, id, nil); err != nil {
		return issueResult{}, err
	}

	// A corrected invoice replaces its original (ADR 0007, D10).
	if orig != nil && issued.DocumentType == "corrected_invoice" {
		if n, err := q.MarkInvoiceCorrected(ctx, orig.ID); err != nil || n != 1 {
			return issueResult{}, fmt.Errorf("mark corrected: %d rows, %w", n, err)
		}
		corrected, err := q.GetInvoice(ctx, orig.ID)
		if err != nil {
			return issueResult{}, fmt.Errorf("read corrected invoice: %w", err)
		}
		correctedBody, err := loadInvoice(ctx, corrected)
		if err != nil {
			return issueResult{}, err
		}
		if err := emitEvent(ctx, api.InvoiceCorrected, correctedBody); err != nil {
			return issueResult{}, err
		}
		if err := audit(ctx, "invoice.correct", auditInvoice, orig.ID, nil); err != nil {
			return issueResult{}, err
		}
	}
	return issueResult{issued: issued, body: body}, nil
}

// partiesComplete adds what the seller profile and the customer lack to
// issue (ADR 0016, I3):
//
//   - DE, § 14 Abs. 4 Nr. 1 and 2 UStG [UStG-14]: full name and address of
//     both parties, and the seller's VAT ID or tax number.
//   - JP, the qualified invoice's items 1 and 6 [NTA-EN]: the issuer's name
//     and registration number, and the recipient's name (always present).
func partiesComplete(t store.AppTenant, s store.AppSellerProfile, c store.AppCustomer, errs *fieldErrors) {
	present := func(v *string) bool { return v != nil && *v != "" }
	need := func(ptr string, v *string, what string) {
		if !present(v) {
			errs.add(ptr, codeRequired, what+" is required to issue.")
		}
	}
	need("/seller_profile/legal_name", s.LegalName, "The seller's legal name")
	if t.Jurisdiction == "JP" {
		need("/seller_profile/jp_registration_number", s.JpRegistrationNumber, "The qualified invoice issuer registration number")
		return
	}
	need("/seller_profile/address_line1", s.AddressLine1, "The seller's street address")
	need("/seller_profile/city", s.City, "The seller's city")
	need("/seller_profile/post_code", s.PostCode, "The seller's post code")
	need("/seller_profile/country_code", s.CountryCode, "The seller's country")
	if !present(s.VatID) && !present(s.TaxNumber) {
		errs.add("/seller_profile/vat_id", codeRequired, "The seller's VAT ID or tax number is required to issue.")
	}
	need("/customer/address_line1", c.AddressLine1, "The customer's street address")
	need("/customer/city", c.City, "The customer's city")
	need("/customer/post_code", c.PostCode, "The customer's post code")
	need("/customer/country_code", c.CountryCode, "The customer's country")
}

// domesticB2B reports whether a document is for a supply between two
// businesses established in Germany. Then § 14 Abs. 2 UStG demands an
// E-Rechnung, unless the seller is a small business, so it can only be issued
// if it can become an XRechnung (ADR 0020, X4), and the VAT can be shifted to
// the buyer (ADR 0024, T5). The customer's country decides when nobody said
// where it is established. A missing country counts as Germany: it has to be
// filled in anyway, and this way the client hears of everything at once.
func domesticB2B(s store.AppSellerProfile, c store.AppCustomer) bool {
	inGermany := func(country *string) bool { return country == nil || *country == "" || *country == "DE" }
	established := inGermany(c.CountryCode)
	if c.EstablishedInDe != nil {
		established = *c.EstablishedInDe
	}
	return inGermany(s.CountryCode) && c.Kind == string(api.CustomerKindBusiness) && established
}

// reverseChargeRefused adds an error for each line under reverse charge of a
// document that is not domesticB2B. Between countries other rules apply
// (§ 14a Abs. 1, § 14 Abs. 7 UStG), which the platform does not check, and a
// private person never owes the VAT.
func reverseChargeRefused(lines []draftLine, errs *fieldErrors) {
	for i, l := range lines {
		if l.TaxCategory == invoicecalc.ReverseCharge {
			errs.add(fmt.Sprintf("/lines/%d/tax_category", i), codeNotAllowed,
				"Reverse charge (AE) is only supported between two businesses established in Germany.")
		}
	}
}

// eInvoiceFields says where a client sets the business terms that cii.Check
// can complain about. Line terms are relative to the line.
var eInvoiceFields = map[string]struct{ pointer, name string }{
	"BT-10":  {"/buyer_reference", "The buyer reference"},
	"BT-20":  {"/payment_terms", "The payment terms"},
	"BT-27":  {"/seller_profile/legal_name", "The seller's legal name"},
	"BT-31":  {"/seller_profile/vat_id", "The seller's VAT ID or tax number"},
	"BT-34":  {"/seller_profile/contact_email", "The seller's email"},
	"BT-37":  {"/seller_profile/city", "The seller's city"},
	"BT-38":  {"/seller_profile/post_code", "The seller's post code"},
	"BT-40":  {"/seller_profile/country_code", "The seller's country"},
	"BT-41":  {"/seller_profile/contact_name", "The seller's contact person"},
	"BT-42":  {"/seller_profile/contact_phone", "The seller's phone number"},
	"BT-43":  {"/seller_profile/contact_email", "The seller's email"},
	"BT-84":  {"/seller_profile/iban", "The seller's IBAN"},
	"BT-44":  {"/customer/name", "The customer's name"},
	"BT-48":  {"/customer/vat_id", "The customer's VAT ID or legal registration ID"},
	"BT-49":  {"/customer/email", "The customer's email for invoices"},
	"BT-52":  {"/customer/city", "The customer's city"},
	"BT-53":  {"/customer/post_code", "The customer's post code"},
	"BT-55":  {"/customer/country_code", "The customer's country"},
	"BT-130": {"/unit_code", "The unit code"},
	"BT-134": {"/period_start", "The line's period"},
	"BT-135": {"/period_end", "The line's period"},
	"BT-153": {"/name", "The item's name"},
}

// invalidEInvoiceValue says what is wrong with a value that is there.
var invalidEInvoiceValue = map[string]struct{ code, detail string }{
	"BT-20":  {codeInvalidValue, "A line that starts with # must be a Skonto term like #SKONTO#TAGE=14#PROZENT=2.00#, and come last."},
	"BT-31":  {codeInvalidValue, "A VAT ID starts with the code of its country, such as DE."},
	"BT-48":  {codeInvalidValue, "A VAT ID starts with the code of its country, such as DE."},
	"BT-84":  {codeInvalidValue, "This is not a valid IBAN: its form or its check digits are wrong."},
	"BT-130": {codeInvalidValue, "An e-invoice only takes unit codes of UN/ECE Recommendations 20 and 21."},
	"BT-134": {codeInvalidPeriod, "The line's period must lie within the document's supply period."},
	"BT-135": {codeInvalidPeriod, "The line's period must lie within the document's supply period."},
}

// xrechnungErrors adds the defects to errs, one per field at most: the checks
// before this one may already have reported the same field.
func xrechnungErrors(defects []cii.Defect, errs *fieldErrors) {
	seen := map[string]bool{}
	for _, e := range *errs {
		seen[e.Pointer] = true
	}
	for _, d := range defects {
		f := eInvoiceFields[d.Term]
		if d.Line >= 0 {
			f.pointer = fmt.Sprintf("/lines/%d%s", d.Line, f.pointer)
		}
		if seen[f.pointer] {
			continue
		}
		seen[f.pointer] = true
		if d.Missing {
			errs.add(f.pointer, codeRequired, f.name+" is required to issue an e-invoice.")
			continue
		}
		bad, ok := invalidEInvoiceValue[d.Term]
		if !ok {
			bad.code, bad.detail = codeInvalidValue, f.name+" is not valid in an e-invoice."
		}
		errs.add(f.pointer, bad.code, bad.detail)
	}
}

// draftComplete adds what the draft itself lacks: the date of supply (a date,
// or a period with both ends) and at least one line. A Japanese return
// invoice needs the date of the return; the NTA accepts a period only for the
// original sale [NTA-QA-FULL 問60, 問61].
func draftComplete(t store.AppTenant, d *draft, errs *fieldErrors) {
	if d.SupplyDate == nil && japaneseReturn(t, d) {
		errs.add("/supply_date", codeRequired, "The date of the return is required to issue a Japanese credit note.")
	} else if d.SupplyDate == nil && (d.SupplyPeriodStart == nil || d.SupplyPeriodEnd == nil) {
		errs.add("/supply_date", codeRequired, "A supply date, or a supply period with start and end, is required to issue.")
	}
	if len(d.Lines) == 0 {
		errs.add("/lines", codeRequired, "At least one line is required to issue.")
	}
}

// retentionUntil is the earliest date an issued document may be deleted
// (data-model.md, "Retention"):
//
//   - DE: 8 years from the end of the calendar year of issue [UStG-14b].
//   - JP: 7 years from the day after two months have passed since the end of
//     the taxable period of issue [NTA-LEAFLET p.11]; the taxable period ends
//     with the tenant's fiscal_year_end_month.
func retentionUntil(t store.AppTenant, issued time.Time) time.Time {
	if t.Jurisdiction != "JP" {
		return time.Date(issued.Year()+8, time.December, 31, 0, 0, 0, 0, time.UTC)
	}
	end := time.Month(t.FiscalYearEndMonth)
	year := issued.Year()
	if issued.Month() > end {
		year++
	}
	// Two months after the period's end, then seven years. The last day of
	// a month is taken in the target year, so February is never overrun.
	deadline := time.Date(year, end+3, 1, 0, 0, 0, 0, time.UTC) // first day after the two months
	return time.Date(deadline.Year()+7, deadline.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
}

func minorUnits(t store.AppTenant) int32 {
	m, _ := invoicecalc.MinorUnits(t.Currency)
	return m
}

func calcLines(lines []draftLine) []invoicecalc.Line {
	in := make([]invoicecalc.Line, len(lines))
	for i, l := range lines {
		in[i] = invoicecalc.Line{
			Quantity: l.Quantity, UnitPrice: l.UnitPrice, PriceBaseQuantity: l.PriceBaseQuantity,
			TaxCategory: l.TaxCategory, TaxRate: l.TaxRate,
		}
	}
	return in
}

func sellerParty(s store.AppSellerProfile) store.AppInvoiceParty {
	return store.AppInvoiceParty{
		Role: "seller", Name: s.LegalName, TradingName: s.TradingName,
		AddressLine1: s.AddressLine1, AddressLine2: s.AddressLine2, AddressLine3: s.AddressLine3,
		City: s.City, PostCode: s.PostCode, CountrySubdivision: s.CountrySubdivision, CountryCode: s.CountryCode,
		VatID: s.VatID, TaxNumber: s.TaxNumber, JpRegistrationNumber: s.JpRegistrationNumber,
		ContactName: s.ContactName, ContactPhone: s.ContactPhone, ContactEmail: s.ContactEmail,
		Iban: s.Iban, Bic: s.Bic, AccountName: s.AccountName,
	}
}

func buyerParty(c store.AppCustomer) store.AppInvoiceParty {
	return store.AppInvoiceParty{
		Role: "buyer", Name: &c.Name, TradingName: c.TradingName,
		AddressLine1: c.AddressLine1, AddressLine2: c.AddressLine2, AddressLine3: c.AddressLine3,
		City: c.City, PostCode: c.PostCode, CountrySubdivision: c.CountrySubdivision, CountryCode: c.CountryCode,
		VatID: c.VatID, LegalRegistrationID: c.LegalRegistrationID,
		ContactName: c.ContactName, ContactPhone: c.ContactPhone, ContactEmail: c.ContactEmail, Email: c.Email,
	}
}

func insertParty(ctx context.Context, invoiceID uuid.UUID, p store.AppInvoiceParty) error {
	if err := queries(ctx).InsertParty(ctx, store.InsertPartyParams{
		InvoiceID: invoiceID, Role: p.Role, Name: p.Name, TradingName: p.TradingName,
		AddressLine1: p.AddressLine1, AddressLine2: p.AddressLine2, AddressLine3: p.AddressLine3,
		City: p.City, PostCode: p.PostCode, CountrySubdivision: p.CountrySubdivision, CountryCode: p.CountryCode,
		VatID: p.VatID, TaxNumber: p.TaxNumber, LegalRegistrationID: p.LegalRegistrationID,
		JpRegistrationNumber: p.JpRegistrationNumber, ContactName: p.ContactName, ContactPhone: p.ContactPhone,
		ContactEmail: p.ContactEmail, Email: p.Email, Iban: p.Iban, Bic: p.Bic, AccountName: p.AccountName,
	}); err != nil {
		return fmt.Errorf("insert %s: %w", p.Role, err)
	}
	return nil
}

// fanOut is the outbox's second half (data-model.md, "Events and
// webhooks"): one delivery per enabled endpoint subscribed to the event, and
// one pgmq message per delivery, in the same transaction as the change. The
// messages carry only IDs, because pgmq's tables have no RLS. Written by hand
// because sqlc does not know pgmq's functions.
const fanOut = `
with d as (
  insert into app.webhook_deliveries (tenant_id, event_id, endpoint_id, next_attempt_at)
  select e.tenant_id, $1::uuid, e.id, now()
  from app.webhook_endpoints e
  where e.enabled and (cardinality(e.event_types) = 0 or $2::text = any(e.event_types))
  returning id, tenant_id
)
select count(*)
from d
cross join lateral pgmq.send('webhook_deliveries', jsonb_build_object('delivery_id', d.id, 'tenant_id', d.tenant_id)) as m`

// emitEvent writes the event with its webhook payload (ADR 0009, W2: no
// personal data) and fans it out to the subscribed endpoints.
func emitEvent(ctx context.Context, typ api.EventType, body api.Invoice) error {
	ev := api.Event{
		Type:      typ,
		Timestamp: time.Now().UTC().Truncate(time.Millisecond),
		Data: api.EventInvoice{
			Object:             api.EventInvoiceObjectInvoice,
			Id:                 body.Id,
			DocumentType:       body.DocumentType,
			Status:             body.Status,
			Number:             body.Number.MustGet(),
			CustomerId:         body.CustomerId,
			PrecedingInvoiceId: body.PrecedingInvoiceId,
			IssueDate:          body.IssueDate.MustGet(),
			Currency:           body.Currency,
			TaxInclusiveTotal:  body.TaxInclusiveTotal,
			AmountDue:          body.AmountDue,
			AmountPaid:         body.AmountPaid,
		},
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	q := queries(ctx)
	eventID, err := q.InsertEvent(ctx, store.InsertEventParams{Type: string(typ), SubjectID: body.Id, Payload: string(payload)})
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	var n int64
	if err := tenantFrom(ctx).tx.QueryRow(ctx, fanOut, eventID.String(), string(typ)).Scan(&n); err != nil {
		return fmt.Errorf("fan out %s: %w", typ, err)
	}
	return nil
}
