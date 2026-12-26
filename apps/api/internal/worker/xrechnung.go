package worker

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/cii"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
)

// What CI runs on the generators' samples (scripts/validate-xml.sh and
// validate-pdfs.sh). Each file's row says which of these its generator
// passed; that is a statement about the generator, not about the file
// (ADR 0020, X9). A test compares the versions with fetch-validators.sh.
const (
	kositCheck   = "KoSIT validator 1.6.3, XRechnung configuration 2026-08-31"
	veraPDFCheck = "veraPDF 1.30.4, PDF/A-3b"
	mustangCheck = "Mustang 2.27.0"
)

var (
	xrechnungChecks = []string{kositCheck}
	pdfChecks       = []string{veraPDFCheck}
	zugferdChecks   = []string{veraPDFCheck, mustangCheck, kositCheck}
)

// WriteXRechnung returns the handler of XRechnungQueue. A message is only
// sent for a document that cii.Check accepts, in the issue transaction.
func WriteXRechnung(pool *pgxpool.Pool, log *slog.Logger, files *objstore.Store) Handler {
	return makeFile(pool, log, files, xrechnungFile, func(_ context.Context, d Document) ([]byte, []string, error) {
		file, err := cii.Write(cii.XRechnung, d.CII())
		return file, xrechnungChecks, err
	})
}

// CII is d as the input of the XML writer. The check at issue uses it too, so
// what is checked is what is written (ADR 0020, X5).
func (d Document) CII() cii.Document {
	inv := d.Invoice
	out := cii.Document{
		Type:              cii.Type(inv.DocumentType),
		Number:            str(inv.Number),
		Currency:          inv.Currency,
		SupplyDate:        inv.SupplyDate,
		SupplyPeriodStart: inv.SupplyPeriodStart,
		SupplyPeriodEnd:   inv.SupplyPeriodEnd,
		DueDate:           inv.DueDate,
		BuyerReference:    str(inv.BuyerReference),
		OrderReference:    str(inv.OrderReference),
		Note:              str(inv.Note),
		PaymentTerms:      str(inv.PaymentTerms),
		LineNetTotal:      inv.LineNetTotal,
		TaxExclusiveTotal: inv.TaxExclusiveTotal,
		TaxTotal:          inv.TaxTotal,
		TaxInclusiveTotal: inv.TaxInclusiveTotal,
		PrepaidAmount:     inv.PrepaidAmount,
		AmountDue:         inv.AmountDue,
	}
	if inv.IssueDate != nil { // a draft has none
		out.IssueDate = *inv.IssueDate
	}
	for _, l := range d.Lines {
		out.Lines = append(out.Lines, cii.Line{
			Name: l.Name, Description: str(l.Description), Quantity: l.Quantity, UnitCode: l.UnitCode,
			UnitPrice: l.UnitPrice, PriceBaseQuantity: l.PriceBaseQuantity,
			TaxCategory: l.TaxCategory, TaxRate: l.TaxRate, NetAmount: l.LineNetAmount,
			PeriodStart: l.PeriodStart, PeriodEnd: l.PeriodEnd,
		})
	}
	for _, b := range d.Breakdowns {
		out.Breakdown = append(out.Breakdown, cii.TaxSubtotal{
			TaxCategory: b.TaxCategory, TaxRate: b.TaxRate, TaxableAmount: b.TaxableAmount, TaxAmount: b.TaxAmount,
		})
	}
	for _, p := range d.Parties {
		party := cii.Party{
			Name: str(p.Name), TradingName: str(p.TradingName),
			AddressLine1: str(p.AddressLine1), AddressLine2: str(p.AddressLine2), AddressLine3: str(p.AddressLine3),
			PostCode: str(p.PostCode), City: str(p.City), Subdivision: str(p.CountrySubdivision), CountryCode: str(p.CountryCode),
			VATID: str(p.VatID), TaxNumber: str(p.TaxNumber), LegalRegistrationID: str(p.LegalRegistrationID),
			ContactName: str(p.ContactName), ContactPhone: str(p.ContactPhone), ContactEmail: str(p.ContactEmail),
			IBAN: str(p.Iban), BIC: str(p.Bic), AccountName: str(p.AccountName),
		}
		switch p.Role {
		case "seller":
			// The seller has one e-mail address for invoices (BT-43), and it
			// is where answers to this one go (BT-34).
			party.ElectronicAddress = party.ContactEmail
			out.Seller = party
		case "buyer":
			party.ElectronicAddress = str(p.Email)
			out.Buyer = party
		}
	}
	if d.Preceding != nil {
		out.Preceding = &cii.Reference{Number: str(d.Preceding.Number), IssueDate: *d.Preceding.IssueDate}
	}
	return out
}
