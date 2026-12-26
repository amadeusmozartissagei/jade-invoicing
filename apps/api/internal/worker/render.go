package worker

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/cii"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicecalc"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
)

// RenderPDF returns the handler of RenderQueue.
func RenderPDF(pool *pgxpool.Pool, log *slog.Logger, r *invoicepdf.Renderer, files *objstore.Store) Handler {
	return makeFile(pool, log, files, pdfFile, func(ctx context.Context, d Document) ([]byte, []string, error) {
		return d.pdf(ctx, r)
	})
}

// pdf renders d. The PDF of a German document carries the same document as
// XML, which makes it a ZUGFeRD file; the page and the XML come from the same
// rows (ADR 0020, X8).
func (d Document) pdf(ctx context.Context, r *invoicepdf.Renderer) (file []byte, checkedWith []string, err error) {
	in, err := d.renderInput()
	if err != nil {
		return nil, nil, err
	}
	checkedWith = pdfChecks
	// A document that the plain European profile cannot express, such as one
	// with a unit code of the tenant's own, keeps a PDF without XML.
	if doc := d.CII(); d.Invoice.Jurisdiction == "DE" && len(cii.Check(cii.EN16931, doc)) == 0 {
		if in.InvoiceXML, err = cii.Write(cii.EN16931, doc); err != nil {
			return nil, nil, err
		}
		checkedWith = zugferdChecks
	}
	pdf, err := r.Render(ctx, in)
	return pdf.Bytes, checkedWith, err
}

// renderInput is what the PDF shows of d.
func (d Document) renderInput() (invoicepdf.Input, error) {
	inv := d.Invoice
	minor, ok := invoicecalc.MinorUnits(inv.Currency)
	if !ok {
		return invoicepdf.Input{}, fmt.Errorf("unknown currency %q", inv.Currency)
	}
	in := invoicepdf.Input{
		Jurisdiction:      inv.Jurisdiction,
		DocumentType:      inv.DocumentType,
		Number:            *inv.Number,
		IssueDate:         *inv.IssueDate,
		IssuedAt:          *inv.IssuedAt,
		SupplyDate:        inv.SupplyDate,
		SupplyPeriodStart: inv.SupplyPeriodStart,
		SupplyPeriodEnd:   inv.SupplyPeriodEnd,
		DueDate:           inv.DueDate,
		BuyerReference:    inv.BuyerReference,
		OrderReference:    inv.OrderReference,
		PaymentTerms:      inv.PaymentTerms,
		Note:              inv.Note,
		Currency:          inv.Currency,
		MinorUnits:        minor,
		TaxExclusiveTotal: inv.TaxExclusiveTotal,
		TaxTotal:          inv.TaxTotal,
		TaxInclusiveTotal: inv.TaxInclusiveTotal,
		PrepaidAmount:     inv.PrepaidAmount,
		AmountDue:         inv.AmountDue,
	}
	for _, l := range d.Lines {
		in.Lines = append(in.Lines, invoicepdf.Line{
			Name: l.Name, Description: str(l.Description), Quantity: l.Quantity, UnitCode: l.UnitCode,
			UnitPrice: l.UnitPrice, PriceBaseQuantity: l.PriceBaseQuantity,
			TaxCategory: l.TaxCategory, TaxRate: l.TaxRate, NetAmount: l.LineNetAmount,
			PeriodStart: l.PeriodStart, PeriodEnd: l.PeriodEnd,
		})
	}
	for _, b := range d.Breakdowns {
		in.Breakdown = append(in.Breakdown, invoicepdf.TaxSubtotal{
			TaxCategory: b.TaxCategory, TaxRate: b.TaxRate, TaxableAmount: b.TaxableAmount, TaxAmount: b.TaxAmount,
			ExemptionReason: cii.ExemptionReason(b.TaxCategory),
		})
	}
	for _, p := range d.Parties {
		party := toParty(p)
		switch p.Role {
		case "seller":
			in.Seller = party
		case "buyer":
			in.Buyer = party
		}
	}
	if prev := d.Preceding; prev != nil {
		in.Preceding = &invoicepdf.Reference{
			Number: *prev.Number, IssueDate: *prev.IssueDate, SupplyDate: prev.SupplyDate,
			SupplyPeriodStart: prev.SupplyPeriodStart, SupplyPeriodEnd: prev.SupplyPeriodEnd,
		}
	}
	return in, nil
}

func toParty(p store.AppInvoiceParty) invoicepdf.Party {
	var addr []string
	for _, a := range []*string{p.AddressLine1, p.AddressLine2, p.AddressLine3} {
		if s := str(a); s != "" {
			addr = append(addr, s)
		}
	}
	return invoicepdf.Party{
		Name: str(p.Name), AddressLines: addr, PostCode: str(p.PostCode), City: str(p.City),
		CountryCode: str(p.CountryCode), VatID: str(p.VatID), TaxNumber: str(p.TaxNumber),
		JpRegistrationNumber: str(p.JpRegistrationNumber),
		IBAN:                 str(p.Iban), BIC: str(p.Bic), AccountName: str(p.AccountName),
	}
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
