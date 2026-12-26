// Package cii writes an issued German document as a UN/CEFACT Cross Industry
// Invoice, the XML that is the e-invoice (ADR 0020). It never calculates: it
// prints the amounts that were stored when the document was issued.
//
// The field names in the comments are the business terms (BT) and groups (BG)
// of EN 16931. What each one means and where German law needs it is in
// docs/domain/germany-en16931-mapping.md and germany-xrechnung.md.
package cii

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Profile is the set of rules a file follows (BT-24).
type Profile string

const (
	// EN16931 is the plain European standard, which a ZUGFeRD file carries.
	EN16931 Profile = "urn:cen.eu:en16931:2017"
	// XRechnung is the German profile, version 3.0.
	XRechnung Profile = EN16931 + "#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0"
)

// Type is what a document is, as the data model names it.
type Type string

const (
	Invoice          Type = "invoice"
	CreditNote       Type = "credit_note"
	CorrectedInvoice Type = "corrected_invoice"
)

// typeCodes gives BT-3 (UNTDID 1001).
var typeCodes = map[Type]string{Invoice: "380", CreditNote: "381", CorrectedInvoice: "384"}

// exemptions says why a category has no VAT: the reason in words (BT-120) and
// its code in the VATEX list (BT-121). The words are the ones that German law
// prescribes for the invoice (ADR 0024).
var exemptions = map[string]struct{ reason, code string }{
	"AE": {"Steuerschuldnerschaft des Leistungsempfängers", "VATEX-EU-AE"}, // § 14a Abs. 5 UStG
	"E":  {"Steuerbefreiung für Kleinunternehmer (§ 19 UStG)", ""},         // § 34a Satz 1 Nr. 5 UStDV; the list has no code for it
}

// ExemptionReason is why a line in the category has no VAT, as the invoice
// has to state it, or "" for a category with VAT. The PDF prints it too.
func ExemptionReason(category string) string { return exemptions[category].reason }

// Payment means (BT-81, UNTDID 4461).
const (
	sepaTransfer = "58"
	notDefined   = "1"
)

// process is BT-23. The buyer may ask for a value of its own; this is the one
// XRechnung 3.0.2 names for everybody else (section 11.27).
const process = "urn:fdc:peppol.eu:2017:poacc:billing:01:1.0"

// email is the electronic address scheme (EAS) of an e-mail address.
const email = "EM"

// Document is an issued document. Empty strings and nil mean "not given".
type Document struct {
	Type              Type      // BT-3
	Number            string    // BT-1
	IssueDate         time.Time // BT-2
	Currency          string    // BT-5
	SupplyDate        *time.Time
	SupplyPeriodStart *time.Time
	SupplyPeriodEnd   *time.Time
	DueDate           *time.Time
	BuyerReference    string
	OrderReference    string
	Note              string
	PaymentTerms      string
	Seller            Party
	Buyer             Party
	Lines             []Line
	Breakdown         []TaxSubtotal
	LineNetTotal      decimal.Decimal // BT-106
	TaxExclusiveTotal decimal.Decimal // BT-109
	TaxTotal          decimal.Decimal // BT-110
	TaxInclusiveTotal decimal.Decimal // BT-112
	PrepaidAmount     decimal.Decimal // BT-113
	AmountDue         decimal.Decimal // BT-115
	// Preceding is the invoice that a credit note or corrected invoice
	// refers to (BG-3).
	Preceding *Reference
}

// Party is the seller (BG-4) or the buyer (BG-7).
type Party struct {
	Name                string
	TradingName         string
	AddressLine1        string
	AddressLine2        string
	AddressLine3        string
	PostCode            string
	City                string
	Subdivision         string
	CountryCode         string
	VATID               string
	TaxNumber           string // the seller's, BT-32
	LegalRegistrationID string
	ContactName         string
	ContactPhone        string
	ContactEmail        string
	// ElectronicAddress is an e-mail address: where the buyer receives the
	// invoice (BT-49), or where the seller receives an answer to it (BT-34).
	ElectronicAddress string
	IBAN              string // the seller's, BT-84
	BIC               string
	AccountName       string
}

// Line is one invoice line (BG-25).
type Line struct {
	Name        string
	Description string
	Quantity    decimal.Decimal
	UnitCode    string
	UnitPrice   decimal.Decimal
	// PriceBaseQuantity is how many units UnitPrice is for; zero means 1.
	PriceBaseQuantity decimal.Decimal
	TaxCategory       string
	TaxRate           decimal.Decimal
	NetAmount         decimal.Decimal
	PeriodStart       *time.Time
	PeriodEnd         *time.Time
}

// TaxSubtotal is the VAT breakdown of one category and rate (BG-23).
type TaxSubtotal struct {
	TaxCategory   string
	TaxRate       decimal.Decimal
	TaxableAmount decimal.Decimal
	TaxAmount     decimal.Decimal
}

// Reference names an earlier invoice.
type Reference struct {
	Number    string
	IssueDate time.Time
}

// Write returns doc as a CII file. The same document gives the same bytes.
// It does not judge the content; Check does.
func Write(p Profile, doc Document) ([]byte, error) {
	if p != EN16931 && p != XRechnung {
		return nil, fmt.Errorf("cii: unknown profile %q", p)
	}
	code, ok := typeCodes[doc.Type]
	if !ok {
		return nil, fmt.Errorf("cii: unknown document type %q", doc.Type)
	}

	x := invoiceXML{
		RSM:       "urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100",
		RAM:       "urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100",
		UDT:       "urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100",
		QDT:       "urn:un:unece:uncefact:data:standard:QualifiedDataType:100",
		Process:   process,
		Guideline: string(p),
		ID:        doc.Number,
		TypeCode:  code,
		IssueDate: *day(&doc.IssueDate),
		Note:      text(doc.Note),
	}
	for i, l := range doc.Lines {
		x.Trade.Lines = append(x.Trade.Lines, lineOf(i+1, l))
	}
	x.Trade.BuyerReference = text(doc.BuyerReference)
	x.Trade.Seller = partyOf(doc.Seller)
	x.Trade.Seller.ID = sellerID(doc.Seller)
	x.Trade.Buyer = partyOf(doc.Buyer)
	x.Trade.OrderReference = text(doc.OrderReference)
	x.Trade.Delivery.Date = day(doc.SupplyDate)

	s := &x.Trade.Settlement
	s.Currency = doc.Currency
	s.PaymentMeans = paymentMeans(doc)
	for _, b := range doc.Breakdown {
		s.Taxes = append(s.Taxes, headerTax{
			Amount: amount(b.TaxAmount), Type: "VAT", Basis: amount(b.TaxableAmount),
			Category: b.TaxCategory, Rate: b.TaxRate.String(),
			Reason: text(exemptions[b.TaxCategory].reason), ReasonCode: text(exemptions[b.TaxCategory].code),
		})
	}
	s.Period = periodOf(doc.SupplyPeriodStart, doc.SupplyPeriodEnd)
	if terms := paymentTerms(doc.PaymentTerms); terms != "" || doc.DueDate != nil {
		s.Terms = &termsXML{Due: day(doc.DueDate)}
		if terms != "" {
			s.Terms.Description = &terms
		}
	}
	s.Totals = totalsXML{
		Lines: amount(doc.LineNetTotal), TaxBasis: amount(doc.TaxExclusiveTotal),
		Tax:   currencyAmount{Currency: doc.Currency, Value: amount(doc.TaxTotal)},
		Grand: amount(doc.TaxInclusiveTotal), Due: amount(doc.AmountDue),
	}
	if !doc.PrepaidAmount.IsZero() {
		prepaid := amount(doc.PrepaidAmount)
		s.Totals.Prepaid = &prepaid
	}
	if doc.Preceding != nil {
		s.Preceding = &precedingXML{Number: doc.Preceding.Number, IssueDate: day(&doc.Preceding.IssueDate).Date}
	}

	var out bytes.Buffer
	out.WriteString(xml.Header)
	enc := xml.NewEncoder(&out)
	enc.Indent("", " ")
	if err := enc.Encode(x); err != nil {
		return nil, fmt.Errorf("cii: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func lineOf(position int, l Line) lineXML {
	x := lineXML{
		ID: strconv.Itoa(position), Name: strings.TrimSpace(l.Name), Description: text(l.Description),
		Price:    l.UnitPrice.String(),
		Quantity: quantity{Unit: l.UnitCode, Value: l.Quantity.String()},
		TaxType:  "VAT", Category: l.TaxCategory, Rate: l.TaxRate.String(),
		Period: periodOf(l.PeriodStart, l.PeriodEnd),
		Net:    amount(l.NetAmount),
	}
	if !l.PriceBaseQuantity.IsZero() && !l.PriceBaseQuantity.Equal(decimal.NewFromInt(1)) {
		x.PriceBase = &quantity{Unit: l.UnitCode, Value: l.PriceBaseQuantity.String()}
	}
	return x
}

func partyOf(p Party) partyXML {
	x := partyXML{
		Name: strings.TrimSpace(p.Name),
		Address: addressXML{
			PostCode: text(p.PostCode), Line1: text(p.AddressLine1), Line2: text(p.AddressLine2), Line3: text(p.AddressLine3),
			City: text(p.City), Country: text(p.CountryCode), Subdivision: text(p.Subdivision),
		},
	}
	if id, name := text(p.LegalRegistrationID), text(p.TradingName); id != nil || name != nil {
		x.Organization = &organizationXML{ID: id, TradingName: name}
	}
	if name, phone, mail := text(p.ContactName), text(p.ContactPhone), text(p.ContactEmail); name != nil || phone != nil || mail != nil {
		x.Contact = &contactXML{Name: name, Phone: phone, Email: mail}
	}
	if a := text(p.ElectronicAddress); a != nil {
		x.URI = &schemeID{Scheme: email, Value: *a}
	}
	if id := text(p.VATID); id != nil {
		x.TaxIDs = append(x.TaxIDs, taxID{schemeID{Scheme: "VA", Value: *id}})
	}
	if id := text(p.TaxNumber); id != nil {
		x.TaxIDs = append(x.TaxIDs, taxID{schemeID{Scheme: "FC", Value: *id}})
	}
	return x
}

// sellerID is BT-29. A buyer must be able to identify the seller by BT-29,
// BT-30, or BT-31 (BR-CO-26), and a tax number is none of them, so a seller
// without a VAT ID is identified by its tax number here as well.
func sellerID(p Party) *string {
	if text(p.VATID) != nil {
		return nil
	}
	return text(p.TaxNumber)
}

// paymentMeans is BG-16. A credit note is paid to the buyer, whose account
// the platform does not know, so it names none; XRechnung still wants the
// group (BR-DE-1).
func paymentMeans(doc Document) *meansXML {
	if doc.Type == CreditNote {
		return &meansXML{Code: notDefined}
	}
	iban := compactIBAN(doc.Seller.IBAN)
	if iban == "" {
		return nil
	}
	return &meansXML{
		Code:    sepaTransfer,
		Account: &accountXML{IBAN: iban, Name: text(doc.Seller.AccountName)},
		BIC:     text(doc.Seller.BIC),
	}
}

// paymentTerms is BT-20. A line that starts with # is a Skonto term, and the
// last one must end with a line break (BR-DE-18).
func paymentTerms(s string) string {
	s = strings.TrimSpace(s)
	if last := s[strings.LastIndexByte(s, '\n')+1:]; strings.HasPrefix(strings.TrimSpace(last), "#") {
		s += "\n"
	}
	return s
}

// text is s without surrounding space, or nil when nothing is left: a file
// must not have empty elements (PEPPOL-EN16931-R008).
func text(s string) *string {
	if s = strings.TrimSpace(s); s == "" {
		return nil
	}
	return &s
}

// amount prints cents, and more decimals if the value has them. It never
// rounds: a stored amount with more would be a bug, and must stay visible.
func amount(d decimal.Decimal) string {
	if d.Exponent() >= -2 {
		return d.StringFixed(2)
	}
	return d.String()
}

func day(t *time.Time) *dateXML {
	if t == nil {
		return nil
	}
	return &dateXML{dateString{Format: "102", Value: t.Format("20060102")}}
}

func periodOf(start, end *time.Time) *periodXML {
	if start == nil && end == nil {
		return nil
	}
	return &periodXML{Start: day(start), End: day(end)}
}
