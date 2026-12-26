package cii_test

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/cii"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func date(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr[T any](v T) *T { return &v }

// invoice is a German invoice with every field the platform can fill. All
// parties and identifiers are synthetic; the IBAN is the "non-existing but
// valid" one of KoSIT's own test suite.
func invoice() cii.Document {
	return cii.Document{
		Type:              cii.Invoice,
		Number:            "RE-2026-00042",
		IssueDate:         date("2026-12-26"),
		Currency:          "EUR",
		SupplyPeriodStart: ptr(date("2026-12-01")),
		SupplyPeriodEnd:   ptr(date("2026-12-31")),
		SupplyDate:        ptr(date("2026-12-24")),
		DueDate:           ptr(date("2027-01-09")),
		BuyerReference:    "04011000-12345-34",
		OrderReference:    "PO-7781",
		Note:              "Vielen Dank für Ihren Auftrag & bis bald.",
		PaymentTerms:      "Zahlbar innerhalb von 14 Tagen.",
		Seller: cii.Party{
			Name: "Beispiel Werkstatt GmbH", TradingName: "Werkstatt Beispiel",
			AddressLine1: "Musterstraße 1", AddressLine2: "Hinterhaus", AddressLine3: "2. OG",
			PostCode: "10115", City: "Berlin", Subdivision: "BE", CountryCode: "DE",
			VATID: "DE000000000", TaxNumber: "00/000/00000",
			ContactName: "Erika Muster", ContactPhone: "+49 30 0000000", ContactEmail: "rechnung@seller.example",
			ElectronicAddress: "rechnung@seller.example",
			IBAN:              "DE79 0000 0000 1234 5678 90", BIC: "TESTDEFFXXX", AccountName: "Beispiel Werkstatt GmbH",
		},
		Buyer: cii.Party{
			Name: "Testkunde Süd AG", TradingName: "Südkunde",
			AddressLine1: "Probeweg 7", AddressLine2: "Gebäude B", AddressLine3: "Tor 3",
			PostCode: "80331", City: "München", Subdivision: "BY", CountryCode: "DE",
			VATID: "DE111111111", LegalRegistrationID: "HRB 000000",
			ContactName: "Max Beispiel", ContactPhone: "+49 89 0000000", ContactEmail: "max@buyer.example",
			ElectronicAddress: "eingang@buyer.example",
		},
		Lines: []cii.Line{
			{
				Name: "Wartung Heizungsanlage", Description: "Jahreswartung", Quantity: d("2"), UnitCode: "HUR",
				UnitPrice: d("100"), PriceBaseQuantity: d("1"), TaxCategory: "S", TaxRate: d("19"), NetAmount: d("200"),
				PeriodStart: ptr(date("2026-12-02")), PeriodEnd: ptr(date("2026-12-03")),
			},
			{
				Name: "Schrauben <M8>", Quantity: d("300"), UnitCode: "C62",
				UnitPrice: d("10.505"), PriceBaseQuantity: d("100"), TaxCategory: "S", TaxRate: d("7"), NetAmount: d("31.52"),
			},
		},
		Breakdown: []cii.TaxSubtotal{
			{TaxCategory: "S", TaxRate: d("19"), TaxableAmount: d("200"), TaxAmount: d("38")},
			{TaxCategory: "S", TaxRate: d("7"), TaxableAmount: d("31.52"), TaxAmount: d("2.21")},
		},
		LineNetTotal: d("231.52"), TaxExclusiveTotal: d("231.52"), TaxTotal: d("40.21"),
		TaxInclusiveTotal: d("271.73"), PrepaidAmount: d("71.73"), AmountDue: d("200"),
	}
}

// minimal is an invoice with only what an XRechnung must have.
func minimal() cii.Document {
	doc := invoice()
	doc.SupplyPeriodStart, doc.SupplyPeriodEnd, doc.DueDate = nil, nil, nil
	doc.OrderReference, doc.Note, doc.PaymentTerms, doc.BuyerReference = "", "", "", "-"
	doc.PrepaidAmount, doc.AmountDue = decimal.Zero, doc.TaxInclusiveTotal
	doc.Seller = cii.Party{
		Name: doc.Seller.Name, AddressLine1: "Musterstraße 1", PostCode: "10115", City: "Berlin", CountryCode: "DE",
		TaxNumber: "00/000/00000", ContactName: "Erika Muster", ContactPhone: "+49 30 0000000",
		ContactEmail: "rechnung@seller.example", ElectronicAddress: "rechnung@seller.example",
		IBAN: "DE79000000001234567890",
	}
	doc.Buyer = cii.Party{
		Name: doc.Buyer.Name, AddressLine1: "Probeweg 7", PostCode: "80331", City: "München", CountryCode: "DE",
		ElectronicAddress: "eingang@buyer.example",
	}
	return doc
}

// untaxed is invoice with every line in a category without VAT.
func untaxed(category string) cii.Document {
	doc := invoice()
	for i := range doc.Lines {
		doc.Lines[i].TaxCategory, doc.Lines[i].TaxRate = category, decimal.Zero
	}
	doc.Breakdown = []cii.TaxSubtotal{{TaxCategory: category, TaxRate: d("0.00"), TaxableAmount: d("231.52"), TaxAmount: decimal.Zero}}
	doc.TaxTotal, doc.TaxInclusiveTotal, doc.AmountDue = decimal.Zero, d("231.52"), d("159.79")
	return doc
}

// partlyReverseCharge has a line with VAT and one for which the buyer owes it.
func partlyReverseCharge() cii.Document {
	doc := invoice()
	doc.Lines[0].TaxCategory, doc.Lines[0].TaxRate = "AE", decimal.Zero
	doc.Breakdown[0] = cii.TaxSubtotal{TaxCategory: "AE", TaxRate: decimal.Zero, TaxableAmount: d("200"), TaxAmount: decimal.Zero}
	doc.TaxTotal, doc.TaxInclusiveTotal, doc.AmountDue = d("2.21"), d("233.73"), d("162")
	return doc
}

func creditNote() cii.Document {
	doc := invoice()
	doc.Type, doc.Number = cii.CreditNote, "RE-2026-00043"
	doc.Preceding = &cii.Reference{Number: "RE-2026-00042", IssueDate: date("2026-12-26")}
	doc.DueDate, doc.PaymentTerms, doc.PrepaidAmount, doc.AmountDue = nil, "", decimal.Zero, doc.TaxInclusiveTotal
	doc.Seller.IBAN, doc.Seller.BIC, doc.Seller.AccountName = "", "", ""
	return doc
}

func correctedInvoice() cii.Document {
	doc := invoice()
	doc.Type, doc.Number = cii.CorrectedInvoice, "RE-2026-00044"
	doc.Preceding = &cii.Reference{Number: "RE-2026-00042", IssueDate: date("2026-12-26")}
	return doc
}

// node is an element of a parsed file.
type node struct {
	name     string
	attrs    map[string]string
	text     string
	children []*node
}

var prefixes = map[string]string{
	"urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100":                       "rsm:",
	"urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100": "ram:",
	"urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100":                        "udt:",
	"urn:un:unece:uncefact:data:standard:QualifiedDataType:100":                          "qdt:",
}

func parse(t *testing.T, b []byte) *node {
	t.Helper()
	root := &node{}
	stack := []*node{root}
	dec := xml.NewDecoder(bytes.NewReader(b))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return root
		}
		if err != nil {
			t.Fatalf("not well-formed: %v\n%s", err, b)
		}
		top := stack[len(stack)-1]
		switch tok := tok.(type) {
		case xml.StartElement:
			p, ok := prefixes[tok.Name.Space]
			if !ok {
				t.Fatalf("element %s in namespace %q", tok.Name.Local, tok.Name.Space)
			}
			n := &node{name: p + tok.Name.Local, attrs: map[string]string{}}
			for _, a := range tok.Attr {
				n.attrs[a.Name.Local] = a.Value
			}
			top.children = append(top.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			top.text += string(tok)
		}
	}
}

// find returns what path selects: "a/b[2]/c", with [@name=value] on an
// element and a last step "@name" for an attribute.
func (n *node) find(path string) []string {
	step, rest, more := strings.Cut(path, "/")
	if attr, ok := strings.CutPrefix(step, "@"); ok {
		if v, ok := n.attrs[attr]; ok {
			return []string{v}
		}
		return nil
	}
	name, cond, _ := strings.Cut(strings.TrimSuffix(step, "]"), "[")
	var out []string
	i := 0
	for _, c := range n.children {
		if c.name != name {
			continue
		}
		i++
		if attr, ok := strings.CutPrefix(cond, "@"); ok {
			if k, v, _ := strings.Cut(attr, "="); c.attrs[k] != v {
				continue
			}
		} else if cond != "" && cond != strconv.Itoa(i) {
			continue
		}
		if more {
			out = append(out, c.find(rest)...)
		} else {
			out = append(out, c.text)
		}
	}
	return out
}

func write(t *testing.T, p cii.Profile, doc cii.Document) []byte {
	t.Helper()
	b, err := cii.Write(p, doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const (
	root       = "rsm:CrossIndustryInvoice/"
	head       = root + "rsm:ExchangedDocument/"
	trade      = root + "rsm:SupplyChainTradeTransaction/"
	line       = trade + "ram:IncludedSupplyChainTradeLineItem"
	agreement  = trade + "ram:ApplicableHeaderTradeAgreement/"
	seller     = agreement + "ram:SellerTradeParty/"
	buyer      = agreement + "ram:BuyerTradeParty/"
	settlement = trade + "ram:ApplicableHeaderTradeSettlement/"
	sums       = settlement + "ram:SpecifiedTradeSettlementHeaderMonetarySummation/"
	means      = settlement + "ram:SpecifiedTradeSettlementPaymentMeans/"
)

// Every business term is in the element that the CII binding gives it, once,
// with the stored value. The § 14 Abs. 4 UStG items of
// docs/domain/germany-en16931-mapping.md are all in this list.
func TestEveryTermIsInItsElement(t *testing.T) {
	for _, tc := range []struct{ term, path, want string }{
		{"BT-1", head + "ram:ID", "RE-2026-00042"},
		{"BT-2", head + "ram:IssueDateTime/udt:DateTimeString[@format=102]", "20261226"},
		{"BT-3", head + "ram:TypeCode", "380"},
		{"BT-5", settlement + "ram:InvoiceCurrencyCode", "EUR"},
		{"BT-9", settlement + "ram:SpecifiedTradePaymentTerms/ram:DueDateDateTime/udt:DateTimeString[@format=102]", "20270109"},
		{"BT-10", agreement + "ram:BuyerReference", "04011000-12345-34"},
		{"BT-13", agreement + "ram:BuyerOrderReferencedDocument/ram:IssuerAssignedID", "PO-7781"},
		{"BT-20", settlement + "ram:SpecifiedTradePaymentTerms/ram:Description", "Zahlbar innerhalb von 14 Tagen."},
		{"BT-22", head + "ram:IncludedNote/ram:Content", "Vielen Dank für Ihren Auftrag & bis bald."},
		{"BT-23", root + "rsm:ExchangedDocumentContext/ram:BusinessProcessSpecifiedDocumentContextParameter/ram:ID", "urn:fdc:peppol.eu:2017:poacc:billing:01:1.0"},
		{"BT-27", seller + "ram:Name", "Beispiel Werkstatt GmbH"},
		{"BT-28", seller + "ram:SpecifiedLegalOrganization/ram:TradingBusinessName", "Werkstatt Beispiel"},
		{"BT-31", seller + "ram:SpecifiedTaxRegistration/ram:ID[@schemeID=VA]", "DE000000000"},
		{"BT-32", seller + "ram:SpecifiedTaxRegistration/ram:ID[@schemeID=FC]", "00/000/00000"},
		{"BT-34", seller + "ram:URIUniversalCommunication/ram:URIID[@schemeID=EM]", "rechnung@seller.example"},
		{"BT-35", seller + "ram:PostalTradeAddress/ram:LineOne", "Musterstraße 1"},
		{"BT-36", seller + "ram:PostalTradeAddress/ram:LineTwo", "Hinterhaus"},
		{"BT-162", seller + "ram:PostalTradeAddress/ram:LineThree", "2. OG"},
		{"BT-37", seller + "ram:PostalTradeAddress/ram:CityName", "Berlin"},
		{"BT-38", seller + "ram:PostalTradeAddress/ram:PostcodeCode", "10115"},
		{"BT-39", seller + "ram:PostalTradeAddress/ram:CountrySubDivisionName", "BE"},
		{"BT-40", seller + "ram:PostalTradeAddress/ram:CountryID", "DE"},
		{"BT-41", seller + "ram:DefinedTradeContact/ram:PersonName", "Erika Muster"},
		{"BT-42", seller + "ram:DefinedTradeContact/ram:TelephoneUniversalCommunication/ram:CompleteNumber", "+49 30 0000000"},
		{"BT-43", seller + "ram:DefinedTradeContact/ram:EmailURIUniversalCommunication/ram:URIID", "rechnung@seller.example"},
		{"BT-44", buyer + "ram:Name", "Testkunde Süd AG"},
		{"BT-45", buyer + "ram:SpecifiedLegalOrganization/ram:TradingBusinessName", "Südkunde"},
		{"BT-47", buyer + "ram:SpecifiedLegalOrganization/ram:ID", "HRB 000000"},
		{"BT-48", buyer + "ram:SpecifiedTaxRegistration/ram:ID[@schemeID=VA]", "DE111111111"},
		{"BT-49", buyer + "ram:URIUniversalCommunication/ram:URIID[@schemeID=EM]", "eingang@buyer.example"},
		{"BT-50", buyer + "ram:PostalTradeAddress/ram:LineOne", "Probeweg 7"},
		{"BT-51", buyer + "ram:PostalTradeAddress/ram:LineTwo", "Gebäude B"},
		{"BT-163", buyer + "ram:PostalTradeAddress/ram:LineThree", "Tor 3"},
		{"BT-52", buyer + "ram:PostalTradeAddress/ram:CityName", "München"},
		{"BT-53", buyer + "ram:PostalTradeAddress/ram:PostcodeCode", "80331"},
		{"BT-54", buyer + "ram:PostalTradeAddress/ram:CountrySubDivisionName", "BY"},
		{"BT-55", buyer + "ram:PostalTradeAddress/ram:CountryID", "DE"},
		{"BT-56", buyer + "ram:DefinedTradeContact/ram:PersonName", "Max Beispiel"},
		{"BT-57", buyer + "ram:DefinedTradeContact/ram:TelephoneUniversalCommunication/ram:CompleteNumber", "+49 89 0000000"},
		{"BT-58", buyer + "ram:DefinedTradeContact/ram:EmailURIUniversalCommunication/ram:URIID", "max@buyer.example"},
		{"BT-72", trade + "ram:ApplicableHeaderTradeDelivery/ram:ActualDeliverySupplyChainEvent/ram:OccurrenceDateTime/udt:DateTimeString[@format=102]", "20261224"},
		{"BT-73", settlement + "ram:BillingSpecifiedPeriod/ram:StartDateTime/udt:DateTimeString[@format=102]", "20261201"},
		{"BT-74", settlement + "ram:BillingSpecifiedPeriod/ram:EndDateTime/udt:DateTimeString[@format=102]", "20261231"},
		{"BT-81", means + "ram:TypeCode", "58"},
		{"BT-84", means + "ram:PayeePartyCreditorFinancialAccount/ram:IBANID", "DE79000000001234567890"},
		{"BT-85", means + "ram:PayeePartyCreditorFinancialAccount/ram:AccountName", "Beispiel Werkstatt GmbH"},
		{"BT-86", means + "ram:PayeeSpecifiedCreditorFinancialInstitution/ram:BICID", "TESTDEFFXXX"},
		{"BT-106", sums + "ram:LineTotalAmount", "231.52"},
		{"BT-109", sums + "ram:TaxBasisTotalAmount", "231.52"},
		{"BT-110", sums + "ram:TaxTotalAmount[@currencyID=EUR]", "40.21"},
		{"BT-112", sums + "ram:GrandTotalAmount", "271.73"},
		{"BT-113", sums + "ram:TotalPrepaidAmount", "71.73"},
		{"BT-115", sums + "ram:DuePayableAmount", "200.00"},
		{"BT-116", settlement + "ram:ApplicableTradeTax[2]/ram:BasisAmount", "31.52"},
		{"BT-117", settlement + "ram:ApplicableTradeTax[2]/ram:CalculatedAmount", "2.21"},
		{"BT-118", settlement + "ram:ApplicableTradeTax[2]/ram:CategoryCode", "S"},
		{"BT-119", settlement + "ram:ApplicableTradeTax[2]/ram:RateApplicablePercent", "7"},
		{"BT-126", line + "[2]/ram:AssociatedDocumentLineDocument/ram:LineID", "2"},
		{"BT-129", line + "[1]/ram:SpecifiedLineTradeDelivery/ram:BilledQuantity[@unitCode=HUR]", "2"},
		{"BT-131", line + "[1]/ram:SpecifiedLineTradeSettlement/ram:SpecifiedTradeSettlementLineMonetarySummation/ram:LineTotalAmount", "200.00"},
		{"BT-134", line + "[1]/ram:SpecifiedLineTradeSettlement/ram:BillingSpecifiedPeriod/ram:StartDateTime/udt:DateTimeString[@format=102]", "20261202"},
		{"BT-135", line + "[1]/ram:SpecifiedLineTradeSettlement/ram:BillingSpecifiedPeriod/ram:EndDateTime/udt:DateTimeString[@format=102]", "20261203"},
		{"BT-146", line + "[2]/ram:SpecifiedLineTradeAgreement/ram:NetPriceProductTradePrice/ram:ChargeAmount", "10.505"},
		{"BT-149", line + "[2]/ram:SpecifiedLineTradeAgreement/ram:NetPriceProductTradePrice/ram:BasisQuantity[@unitCode=C62]", "100"},
		{"BT-151", line + "[1]/ram:SpecifiedLineTradeSettlement/ram:ApplicableTradeTax/ram:CategoryCode", "S"},
		{"BT-152", line + "[1]/ram:SpecifiedLineTradeSettlement/ram:ApplicableTradeTax/ram:RateApplicablePercent", "19"},
		{"BT-153", line + "[2]/ram:SpecifiedTradeProduct/ram:Name", "Schrauben <M8>"},
		{"BT-154", line + "[1]/ram:SpecifiedTradeProduct/ram:Description", "Jahreswartung"},
	} {
		got := parse(t, write(t, cii.XRechnung, invoice())).find(tc.path)
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s = %q, want %q", tc.term, got, tc.want)
		}
	}
}

// The profiles differ in one element, so the XRechnung and the XML inside
// the PDF cannot tell different stories.
func TestProfilesDifferOnlyInTheirName(t *testing.T) {
	xr, en := write(t, cii.XRechnung, invoice()), write(t, cii.EN16931, invoice())
	const guideline = root + "rsm:ExchangedDocumentContext/ram:GuidelineSpecifiedDocumentContextParameter/ram:ID"
	if got := parse(t, xr).find(guideline); len(got) != 1 || got[0] != "urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0" {
		t.Errorf("XRechnung BT-24 = %q", got)
	}
	if got := parse(t, en).find(guideline); len(got) != 1 || got[0] != "urn:cen.eu:en16931:2017" {
		t.Errorf("EN 16931 BT-24 = %q", got)
	}
	if !bytes.Equal(bytes.Replace(xr, []byte("#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0"), nil, 1), en) {
		t.Error("the profiles differ in more than BT-24")
	}
	if !bytes.Equal(xr, write(t, cii.XRechnung, invoice())) {
		t.Error("the same document gives different bytes")
	}
	if _, err := cii.Write("urn:cen.eu:en16931:2017#conformant#x", invoice()); err == nil {
		t.Error("an unknown profile is written")
	}
}

// What a document does not have is left out: XRechnung forbids empty
// elements (PEPPOL-EN16931-R008), also for text that is only spaces.
func TestAbsentFieldsAreLeftOut(t *testing.T) {
	doc := minimal()
	doc.Note, doc.Seller.TradingName, doc.Buyer.AddressLine2, doc.Buyer.ContactName = " ", "\t", "\n", "  "
	doc.Seller.TaxNumber, doc.Seller.VATID = "", "DE000000000"
	b := write(t, cii.XRechnung, doc)
	var walk func(n *node)
	walk = func(n *node) {
		if n.name != "" && len(n.children) == 0 && strings.TrimSpace(n.text) == "" {
			t.Errorf("%s is empty", n.name)
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(parse(t, b))
	for _, absent := range []string{"IncludedNote", "LineTwo", "TradingBusinessName", "SpecifiedLegalOrganization", "SpecifiedTradePaymentTerms",
		"BuyerOrderReferencedDocument", "TotalPrepaidAmount", "InvoiceReferencedDocument", "BICID", "AccountName", `"FC"`} {
		if bytes.Contains(b, []byte(absent)) {
			t.Errorf("the file has %s", absent)
		}
	}
	// The first line's price is per 1, which is the default; the second's is not.
	if n := bytes.Count(b, []byte("<ram:BasisQuantity ")); n != 1 {
		t.Errorf("%d base quantities, want 1", n)
	}
	if n := bytes.Count(b, []byte("DefinedTradeContact>")); n != 2 {
		t.Errorf("%d contact tags, want the seller's 2", n)
	}
}

// ADR 0024, criterion 10: a breakdown without VAT says why, and one with VAT
// says nothing.
func TestExemptionReason(t *testing.T) {
	n := parse(t, write(t, cii.XRechnung, partlyReverseCharge()))
	const breakdown = settlement + "ram:ApplicableTradeTax"
	for path, want := range map[string]string{
		breakdown + "[1]/ram:CategoryCode":                                                             "AE",
		breakdown + "[1]/ram:ExemptionReason":                                                          "Steuerschuldnerschaft des Leistungsempfängers", // BT-120
		breakdown + "[1]/ram:ExemptionReasonCode":                                                      "VATEX-EU-AE",                                   // BT-121
		breakdown + "[1]/ram:RateApplicablePercent":                                                    "0",
		breakdown + "[1]/ram:CalculatedAmount":                                                         "0.00",
		breakdown + "[2]/ram:CategoryCode":                                                             "S",
		breakdown + "[2]/ram:ExemptionReason":                                                          "",
		breakdown + "[2]/ram:ExemptionReasonCode":                                                      "",
		line + "[1]/ram:SpecifiedLineTradeSettlement/ram:ApplicableTradeTax/ram:CategoryCode":          "AE",
		line + "[1]/ram:SpecifiedLineTradeSettlement/ram:ApplicableTradeTax/ram:RateApplicablePercent": "0",
	} {
		if got := strings.Join(n.find(path), "|"); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if got := cii.ExemptionReason("AE"); got != "Steuerschuldnerschaft des Leistungsempfängers" {
		t.Errorf("reason for AE = %q", got)
	}
	// Criterion 18: the VATEX list has no code for small businesses.
	const small = "Steuerbefreiung für Kleinunternehmer (§ 19 UStG)"
	n = parse(t, write(t, cii.XRechnung, untaxed("E")))
	for path, want := range map[string]string{
		breakdown + "/ram:CategoryCode": "E", breakdown + "/ram:ExemptionReason": small, breakdown + "/ram:ExemptionReasonCode": "",
	} {
		if got := strings.Join(n.find(path), "|"); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if got := cii.ExemptionReason("E"); got != small {
		t.Errorf("reason for E = %q", got)
	}
	if got := cii.ExemptionReason("S"); got != "" {
		t.Errorf("reason for S = %q", got)
	}
}

// A period with one end keeps the end it has.
func TestOpenPeriod(t *testing.T) {
	n := parse(t, write(t, cii.XRechnung, valid()["open-period"]))
	const period = settlement + "ram:BillingSpecifiedPeriod/"
	if got := n.find(period + "ram:StartDateTime/udt:DateTimeString"); !slices.Equal(got, []string{"20261201"}) {
		t.Errorf("BT-73 = %q", got)
	}
	if got := n.find(period + "ram:EndDateTime"); len(got) != 0 {
		t.Errorf("BT-74 = %q, want none", got)
	}
}

// BR-CO-26: a buyer must be able to identify the seller by BT-29, BT-30, or
// BT-31. A tax number (BT-32) does not count, so it is repeated as BT-29.
func TestSellerWithoutVATID(t *testing.T) {
	for name, tc := range map[string]struct{ vatID, want string }{
		"tax number only": {"", "00/000/00000"},
		"with VAT ID":     {"DE000000000", ""},
	} {
		doc := minimal()
		doc.Seller.VATID = tc.vatID
		if got := strings.Join(parse(t, write(t, cii.XRechnung, doc)).find(seller+"ram:ID"), "|"); got != tc.want {
			t.Errorf("%s: BT-29 = %q, want %q", name, got, tc.want)
		}
	}
}

// A credit note's code says who owes whom; its amounts stay positive. The
// refund does not go to the seller's account, so none is named.
func TestCreditNote(t *testing.T) {
	doc := creditNote()
	doc.Seller.IBAN = "DE79000000001234567890"
	n := parse(t, write(t, cii.XRechnung, doc))
	for path, want := range map[string]string{
		head + "ram:TypeCode":                                             "381",
		sums + "ram:DuePayableAmount":                                     "271.73",
		means + "ram:TypeCode":                                            "1",
		means + "ram:PayeePartyCreditorFinancialAccount/ram:IBANID":       "",
		settlement + "ram:InvoiceReferencedDocument/ram:IssuerAssignedID": "RE-2026-00042",
		settlement + "ram:InvoiceReferencedDocument/ram:FormattedIssueDateTime/qdt:DateTimeString[@format=102]": "20261226",
	} {
		if got := strings.Join(n.find(path), "|"); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestCorrectedInvoice(t *testing.T) {
	n := parse(t, write(t, cii.XRechnung, correctedInvoice()))
	for path, want := range map[string]string{
		head + "ram:TypeCode":         "384",
		sums + "ram:GrandTotalAmount": "271.73",
		means + "ram:TypeCode":        "58",
		settlement + "ram:InvoiceReferencedDocument/ram:IssuerAssignedID": "RE-2026-00042",
	} {
		if got := strings.Join(n.find(path), "|"); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	doc := invoice()
	doc.Type = "proforma"
	if _, err := cii.Write(cii.XRechnung, doc); err == nil {
		t.Error("an unknown document type is written")
	}
}

// Without an account the plain EN 16931 file has no payment instructions.
// Only XRechnung requires them (BR-DE-1).
func TestNoAccountNoPaymentInstructions(t *testing.T) {
	doc := minimal()
	doc.Seller.IBAN = ""
	if b := write(t, cii.EN16931, doc); bytes.Contains(b, []byte("SpecifiedTradeSettlementPaymentMeans")) {
		t.Error("payment instructions without an account")
	}
}

// Skonto lines have a fixed syntax and need a line break at the end
// (BR-DE-18). Stored text may lack the break.
func TestSkontoEndsWithALineBreak(t *testing.T) {
	for terms, want := range map[string]string{
		"#SKONTO#TAGE=14#PROZENT=2.00#":                       "#SKONTO#TAGE=14#PROZENT=2.00#\n",
		"#SKONTO#TAGE=14#PROZENT=2.00#\n":                     "#SKONTO#TAGE=14#PROZENT=2.00#\n",
		"#SKONTO#TAGE=14#PROZENT=2.00#\nSonst 30 Tage netto.": "#SKONTO#TAGE=14#PROZENT=2.00#\nSonst 30 Tage netto.",
		"30 Tage netto": "30 Tage netto",
	} {
		doc := invoice()
		doc.PaymentTerms = terms
		got := parse(t, write(t, cii.XRechnung, doc)).find(settlement + "ram:SpecifiedTradePaymentTerms/ram:Description")
		if len(got) != 1 || got[0] != want {
			t.Errorf("BT-20 for %q = %q, want %q", terms, got, want)
		}
	}
}

// Amounts are printed as stored: padded to cents, never rounded.
func TestAmountsAreNeverRounded(t *testing.T) {
	doc := invoice()
	doc.LineNetTotal, doc.TaxExclusiveTotal = d("231.525"), d("1E3")
	n := parse(t, write(t, cii.XRechnung, doc))
	if got := n.find(sums + "ram:LineTotalAmount"); got[0] != "231.525" {
		t.Errorf("BT-106 = %q", got)
	}
	if got := n.find(sums + "ram:TaxBasisTotalAmount"); got[0] != "1000.00" {
		t.Errorf("BT-109 = %q", got)
	}
}

// valid and invalid are used twice: here against Check, and as sample files
// against the KoSIT validator (TestWriteXMLSamples), so Check is as strict
// as the real rules and not stricter.
func valid() map[string]cii.Document {
	skonto := invoice()
	skonto.PaymentTerms = "#SKONTO#TAGE=7#PROZENT=3.00#\r\n#SKONTO#TAGE=14#PROZENT=2.00#BASISBETRAG=100.00#\nSonst 30 Tage netto."
	foreign := minimal()
	foreign.Buyer.CountryCode, foreign.Buyer.VATID = "GR", "EL000000000"
	openPeriod := minimal() // BR-CO-19 wants a start or an end
	openPeriod.SupplyPeriodStart = ptr(date("2026-12-01"))
	// BR-AE-02 wants the buyer's VAT ID or its legal registration.
	registered := untaxed("AE")
	registered.Buyer.VATID = ""
	reverseCredit := untaxed("AE")
	reverseCredit.Type, reverseCredit.Preceding = cii.CreditNote, creditNote().Preceding
	smallCredit := untaxed("E")
	smallCredit.Type, smallCredit.Preceding = cii.CreditNote, creditNote().Preceding
	return map[string]cii.Document{
		"small-business": untaxed("E"), "small-business-credit-note": smallCredit,
		"open-period":    openPeriod,
		"reverse-charge": untaxed("AE"), "reverse-charge-in-part": partlyReverseCharge(),
		"reverse-charge-registration-id": registered, "reverse-charge-credit-note": reverseCredit,
		"invoice": invoice(), "minimal": minimal(), "credit-note": creditNote(), "corrected-invoice": correctedInvoice(),
		"skonto": skonto, "greek-buyer": foreign,
	}
}

type badCase struct {
	rule   string // the validator's rule that rejects it
	change func(*cii.Document)
	want   cii.Defect
}

func header(term string, missing bool) cii.Defect {
	return cii.Defect{Term: term, Line: -1, Missing: missing}
}

func invalid() map[string]badCase {
	return map[string]badCase{
		"seller-name":       {"BR-06", func(x *cii.Document) { x.Seller.Name = " " }, header("BT-27", true)},
		"seller-city":       {"BR-DE-3", func(x *cii.Document) { x.Seller.City = "" }, header("BT-37", true)},
		"seller-post-code":  {"BR-DE-4", func(x *cii.Document) { x.Seller.PostCode = "" }, header("BT-38", true)},
		"seller-country":    {"BR-09", func(x *cii.Document) { x.Seller.CountryCode = "" }, header("BT-40", true)},
		"seller-country-xx": {"BR-CL-14", func(x *cii.Document) { x.Seller.CountryCode = "XX" }, header("BT-40", false)},
		"seller-tax-ids":    {"BR-S-02", func(x *cii.Document) { x.Seller.VATID, x.Seller.TaxNumber = "", "" }, header("BT-31", true)},
		"seller-vat-prefix": {"BR-CO-09", func(x *cii.Document) { x.Seller.VATID = "000000000" }, header("BT-31", false)},
		"seller-contact":    {"BR-DE-5", func(x *cii.Document) { x.Seller.ContactName = "" }, header("BT-41", true)},
		"seller-phone":      {"BR-DE-6", func(x *cii.Document) { x.Seller.ContactPhone = "" }, header("BT-42", true)},
		"seller-email":      {"BR-DE-7", func(x *cii.Document) { x.Seller.ContactEmail = "" }, header("BT-43", true)},
		"seller-address":    {"PEPPOL-EN16931-R020", func(x *cii.Document) { x.Seller.ElectronicAddress = "" }, header("BT-34", true)},
		"no-iban":           {"BR-DE-1", func(x *cii.Document) { x.Seller.IBAN = "" }, header("BT-84", true)},
		"buyer-name":        {"BR-07", func(x *cii.Document) { x.Buyer.Name = "" }, header("BT-44", true)},
		"buyer-city":        {"BR-DE-8", func(x *cii.Document) { x.Buyer.City = "" }, header("BT-52", true)},
		"buyer-post-code":   {"BR-DE-9", func(x *cii.Document) { x.Buyer.PostCode = "" }, header("BT-53", true)},
		"buyer-country":     {"BR-11", func(x *cii.Document) { x.Buyer.CountryCode = "" }, header("BT-55", true)},
		"buyer-country-xx":  {"BR-CL-14", func(x *cii.Document) { x.Buyer.CountryCode = "UK" }, header("BT-55", false)},
		"buyer-vat-prefix":  {"BR-CO-09", func(x *cii.Document) { x.Buyer.VATID = "de111111111" }, header("BT-48", false)},
		"buyer-address":     {"PEPPOL-EN16931-R010", func(x *cii.Document) { x.Buyer.ElectronicAddress = "" }, header("BT-49", true)},
		"buyer-reference":   {"BR-DE-15", func(x *cii.Document) { x.BuyerReference = "" }, header("BT-10", true)},
		"reverse-charge-buyer": {"BR-AE-02", func(x *cii.Document) {
			*x = partlyReverseCharge()
			x.Buyer.VATID, x.Buyer.LegalRegistrationID = "", " "
		}, header("BT-48", true)},
		"skonto-syntax": {"BR-DE-18", func(x *cii.Document) { x.PaymentTerms = "#SKONTO#TAGE=14#PROZENT=2#" }, header("BT-20", false)},
		"skonto-not-last": {"BR-DE-18", func(x *cii.Document) {
			x.PaymentTerms = "#SKONTO#TAGE=14#PROZENT=2.00#\nKonto #12# nutzen"
		}, header("BT-20", false)},
		"line-name":   {"BR-25", func(x *cii.Document) { x.Lines[1].Name = " " }, cii.Defect{Term: "BT-153", Line: 1, Missing: true}},
		"line-before": {"PEPPOL-EN16931-R110", func(x *cii.Document) { x.Lines[0].PeriodStart = ptr(date("2026-11-30")) }, cii.Defect{Term: "BT-134", Line: 0}},
		"line-after":  {"PEPPOL-EN16931-R111", func(x *cii.Document) { x.Lines[0].PeriodEnd = ptr(date("2027-01-01")) }, cii.Defect{Term: "BT-135", Line: 0}},
	}
}

func TestCheck(t *testing.T) {
	for name, doc := range valid() {
		if got := cii.Check(cii.XRechnung, doc); len(got) != 0 {
			t.Errorf("%s: %+v, want no defects", name, got)
		}
	}
	for name, tc := range invalid() {
		doc := invoice()
		tc.change(&doc)
		if got := cii.Check(cii.XRechnung, doc); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// Two checks are stricter than the validator, which only warns: a wrong IBAN
// can never be paid to, and a buyer's software cannot read an unknown unit.
func TestCheckWhereTheValidatorOnlyWarns(t *testing.T) {
	for name, tc := range map[string]badCase{
		"IBAN check digits": {"", func(x *cii.Document) { x.Seller.IBAN = "DE78000000001234567890" }, header("BT-84", false)},
		"IBAN form":         {"", func(x *cii.Document) { x.Seller.IBAN = "1234567890" }, header("BT-84", false)},
		"unit code":         {"", func(x *cii.Document) { x.Lines[0].UnitCode = "STD" }, cii.Defect{Term: "BT-130", Line: 0}},
	} {
		doc := invoice()
		tc.change(&doc)
		if got := cii.Check(cii.XRechnung, doc); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// The plain profile needs less: no contact, account, buyer reference, or
// electronic address.
func TestCheckPlainProfile(t *testing.T) {
	doc := minimal()
	doc.Seller.ContactName, doc.Seller.ContactPhone, doc.Seller.ContactEmail, doc.Seller.IBAN = "", "", "", ""
	doc.Seller.ElectronicAddress, doc.Buyer.ElectronicAddress, doc.BuyerReference = "", "", ""
	doc.PaymentTerms = "#SKONTO#"
	doc.SupplyPeriodStart, doc.SupplyPeriodEnd = ptr(date("2026-12-01")), ptr(date("2026-12-31"))
	doc.Lines[0].PeriodStart, doc.Lines[0].PeriodEnd = ptr(date("2026-11-30")), ptr(date("2027-01-01"))
	if got := cii.Check(cii.EN16931, doc); len(got) != 0 {
		t.Errorf("%+v, want no defects", got)
	}
	doc.Buyer.CountryCode, doc.Lines[0].UnitCode, doc.Seller.TaxNumber = "", "STD", ""
	want := []cii.Defect{header("BT-31", true), header("BT-55", true), {Term: "BT-130", Line: 0}}
	got := cii.Check(cii.EN16931, doc)
	if len(got) != len(want) {
		t.Fatalf("%+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%+v, want %+v", got[i], want[i])
		}
	}
}

// brokenTax are files that the platform cannot produce, because the database
// refuses the rows. They show that the validator looks at these rules, so the
// accepted samples mean something. Each edits a good file.
func brokenTax(t *testing.T) map[string][]byte {
	replace := func(doc cii.Document, old, repl string) []byte {
		b := write(t, cii.XRechnung, doc)
		if !bytes.Contains(b, []byte(old)) {
			t.Fatalf("the file has no %s", old)
		}
		return bytes.ReplaceAll(b, []byte(old), []byte(repl))
	}
	taxed := partlyReverseCharge() // tax on the reverse-charge part, and totals that include it
	taxed.Breakdown[0].TaxAmount = d("38")
	taxed.TaxTotal, taxed.TaxInclusiveTotal, taxed.AmountDue = d("40.21"), d("271.73"), d("200")
	rate := untaxed("AE")
	rate.Lines[0].TaxRate = d("19")
	const reason, code = "<ram:ExemptionReason>Steuerschuldnerschaft des Leistungsempfängers</ram:ExemptionReason>", "<ram:ExemptionReasonCode>VATEX-EU-AE</ram:ExemptionReasonCode>"
	noReason := replace(untaxed("AE"), reason, "")
	smallTaxed := untaxed("E")
	smallTaxed.Breakdown[0].TaxAmount = d("1")
	smallTaxed.TaxTotal, smallTaxed.TaxInclusiveTotal, smallTaxed.AmountDue = d("1"), d("232.52"), d("160.79")
	smallRate := untaxed("E")
	smallRate.Lines[0].TaxRate = d("19")
	return map[string][]byte{
		"BR-AE-05.rate":      write(t, cii.XRechnung, rate),
		"BR-AE-09.tax":       write(t, cii.XRechnung, taxed),
		"BR-AE-10.no-reason": bytes.ReplaceAll(noReason, []byte(code), nil),
		"BR-E-05.rate":       write(t, cii.XRechnung, smallRate),
		"BR-E-09.tax":        write(t, cii.XRechnung, smallTaxed),
		"BR-E-10.no-reason":  replace(untaxed("E"), "<ram:ExemptionReason>Steuerbefreiung für Kleinunternehmer (§ 19 UStG)</ram:ExemptionReason>", ""),
	}
}

// TestWriteXMLSamples writes the files that scripts/validate-xml.sh gives to
// the KoSIT validator. A file in invalid/ is named after the rule that must
// reject it.
func TestWriteXMLSamples(t *testing.T) {
	dir := os.Getenv("XML_SAMPLE_DIR")
	if dir == "" {
		t.Skip("XML_SAMPLE_DIR not set")
	}
	save := func(name string, b []byte) {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, doc := range valid() {
		save("valid/xrechnung-"+name+".xml", write(t, cii.XRechnung, doc))
		save("valid/en16931-"+name+".xml", write(t, cii.EN16931, doc))
	}
	for name, tc := range invalid() {
		doc := invoice()
		tc.change(&doc)
		save("invalid/"+tc.rule+"."+name+".xml", write(t, cii.XRechnung, doc))
	}
	for name, b := range brokenTax(t) {
		save("invalid/"+name+".xml", b)
	}
	wrong := invoice()
	wrong.TaxInclusiveTotal = d("999.99")
	save("invalid/BR-CO-15.total.xml", write(t, cii.XRechnung, wrong))
}
