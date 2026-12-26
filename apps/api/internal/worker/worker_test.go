package worker

import (
	"bytes"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/cii"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/store"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/typsttest"
)

// Tests for turning the rows of a document into its files (ADR 0020). They
// need no database; internal/httpserver tests the queues.

func num(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func date(s string) *time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return &t
}

// germanDocument is a synthetic document with a different value in every
// column that goes into a file, so a mix-up of two columns shows.
func germanDocument(documentType string) Document {
	d := Document{
		Invoice: store.AppInvoice{
			Jurisdiction: "DE", DocumentType: documentType, Currency: "EUR",
			Number: new("RE-2026-00042"), IssueDate: date("2026-12-26"), IssuedAt: new(time.Date(2026, 12, 26, 9, 30, 0, 0, time.UTC)),
			SupplyDate: date("2026-12-24"), SupplyPeriodStart: date("2026-12-01"), SupplyPeriodEnd: date("2026-12-31"),
			DueDate: date("2027-01-09"), BuyerReference: new("04011000-12345-34"), OrderReference: new("PO-77"),
			Note: new("Vielen Dank für Ihren Auftrag."), PaymentTerms: new("Zahlbar innerhalb von 14 Tagen.\n#SKONTO#TAGE=7#PROZENT=2.00#"),
			LineNetTotal: num("231.52"), TaxExclusiveTotal: num("231.52"), TaxTotal: num("40.21"),
			TaxInclusiveTotal: num("271.73"), PrepaidAmount: num("71.73"), AmountDue: num("200.00"),
		},
		Lines: []store.AppInvoiceLine{
			{
				Name: "Wartung Heizungsanlage", Description: new("Jahreswartung"), Quantity: num("2"), UnitCode: "HUR",
				UnitPrice: num("100"), PriceBaseQuantity: num("1"), TaxCategory: "S", TaxRate: num("19"), LineNetAmount: num("200.00"),
				PeriodStart: date("2026-12-02"), PeriodEnd: date("2026-12-03"),
			},
			{
				Name: "Schrauben", Quantity: num("300"), UnitCode: "C62", UnitPrice: num("10.505"), PriceBaseQuantity: num("100"),
				TaxCategory: "S", TaxRate: num("7"), LineNetAmount: num("31.52"),
			},
		},
		Breakdowns: []store.AppInvoiceTaxBreakdown{
			{TaxCategory: "S", TaxRate: num("19"), TaxableAmount: num("200.00"), TaxAmount: num("38.00")},
			{TaxCategory: "S", TaxRate: num("7"), TaxableAmount: num("31.52"), TaxAmount: num("2.21")},
		},
		Parties: []store.AppInvoiceParty{
			{
				Role: "buyer", Name: new("Testkunde Süd AG"), TradingName: new("Südkunde"),
				AddressLine1: new("Probeweg 7"), AddressLine2: new("Gebäude B"), AddressLine3: new("Tor 3"),
				City: new("München"), PostCode: new("80331"), CountrySubdivision: new("BY"), CountryCode: new("DE"),
				VatID: new("DE111111111"), LegalRegistrationID: new("HRB 000000"),
				ContactName: new("Max Beispiel"), ContactPhone: new("+49 89 0000000"), ContactEmail: new("max@buyer.example"),
				Email: new("eingang@buyer.example"),
			},
			{
				Role: "seller", Name: new("Beispiel Werkstatt GmbH"), TradingName: new("Werkstatt Beispiel"),
				AddressLine1: new("Musterstraße 1"), AddressLine2: new("Hinterhaus"), AddressLine3: new("2. OG"),
				City: new("Berlin"), PostCode: new("10115"), CountrySubdivision: new("BE"), CountryCode: new("DE"),
				VatID: new("DE000000000"), TaxNumber: new("00/000/00000"),
				ContactName: new("Erika Muster"), ContactPhone: new("+49 30 0000000"), ContactEmail: new("rechnung@seller.example"),
				Iban: new("DE79000000001234567890"), Bic: new("XXXXDEXXXXX"), AccountName: new("Beispiel Werkstatt Konto"),
			},
		},
	}
	if documentType != "invoice" {
		d.Preceding = &store.AppInvoice{Number: new("RE-2026-00041"), IssueDate: date("2026-12-20")}
	}
	return d
}

// untaxedDocument is germanDocument with every line in a category without VAT.
func untaxedDocument(documentType, category string) Document {
	d := germanDocument(documentType)
	for i := range d.Lines {
		d.Lines[i].TaxCategory, d.Lines[i].TaxRate = category, num("0.00")
	}
	d.Breakdowns = []store.AppInvoiceTaxBreakdown{{TaxCategory: category, TaxRate: num("0.00"), TaxableAmount: num("231.52"), TaxAmount: num("0")}}
	d.Invoice.TaxTotal, d.Invoice.TaxInclusiveTotal, d.Invoice.AmountDue = num("0"), num("231.52"), num("159.79")
	return d
}

// partlyReverseCharge is germanDocument with VAT on the second line only.
func partlyReverseCharge(documentType string) Document {
	d := germanDocument(documentType)
	d.Lines[0].TaxCategory, d.Lines[0].TaxRate = "AE", num("0.00")
	d.Breakdowns[0] = store.AppInvoiceTaxBreakdown{TaxCategory: "AE", TaxRate: num("0.00"), TaxableAmount: num("200.00"), TaxAmount: num("0")}
	d.Invoice.TaxTotal, d.Invoice.TaxInclusiveTotal, d.Invoice.AmountDue = num("2.21"), num("233.73"), num("162.00")
	return d
}

// samples are the documents that the validators see as the drain makes them,
// by file name.
func samples() map[string]Document {
	return map[string]Document{
		"document-invoice":                    germanDocument("invoice"),
		"document-credit_note":                germanDocument("credit_note"),
		"document-corrected_invoice":          germanDocument("corrected_invoice"),
		"document-reverse_charge":             untaxedDocument("invoice", "AE"),
		"document-reverse_charge_credit_note": partlyReverseCharge("credit_note"),
		"document-small_business":             untaxedDocument("invoice", "E"),
	}
}

// Criterion 2: every column reaches the field it belongs to.
func TestDocumentAsCII(t *testing.T) {
	want := cii.Document{
		Type: cii.CreditNote, Number: "RE-2026-00042", IssueDate: *date("2026-12-26"), Currency: "EUR",
		SupplyDate: date("2026-12-24"), SupplyPeriodStart: date("2026-12-01"), SupplyPeriodEnd: date("2026-12-31"),
		DueDate: date("2027-01-09"), BuyerReference: "04011000-12345-34", OrderReference: "PO-77",
		Note: "Vielen Dank für Ihren Auftrag.", PaymentTerms: "Zahlbar innerhalb von 14 Tagen.\n#SKONTO#TAGE=7#PROZENT=2.00#",
		Seller: cii.Party{
			Name: "Beispiel Werkstatt GmbH", TradingName: "Werkstatt Beispiel",
			AddressLine1: "Musterstraße 1", AddressLine2: "Hinterhaus", AddressLine3: "2. OG",
			PostCode: "10115", City: "Berlin", Subdivision: "BE", CountryCode: "DE",
			VATID: "DE000000000", TaxNumber: "00/000/00000",
			ContactName: "Erika Muster", ContactPhone: "+49 30 0000000", ContactEmail: "rechnung@seller.example",
			ElectronicAddress: "rechnung@seller.example",
			IBAN:              "DE79000000001234567890", BIC: "XXXXDEXXXXX", AccountName: "Beispiel Werkstatt Konto",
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
				Name: "Wartung Heizungsanlage", Description: "Jahreswartung", Quantity: num("2"), UnitCode: "HUR",
				UnitPrice: num("100"), PriceBaseQuantity: num("1"), TaxCategory: "S", TaxRate: num("19"), NetAmount: num("200.00"),
				PeriodStart: date("2026-12-02"), PeriodEnd: date("2026-12-03"),
			},
			{
				Name: "Schrauben", Quantity: num("300"), UnitCode: "C62", UnitPrice: num("10.505"), PriceBaseQuantity: num("100"),
				TaxCategory: "S", TaxRate: num("7"), NetAmount: num("31.52"),
			},
		},
		Breakdown: []cii.TaxSubtotal{
			{TaxCategory: "S", TaxRate: num("19"), TaxableAmount: num("200.00"), TaxAmount: num("38.00")},
			{TaxCategory: "S", TaxRate: num("7"), TaxableAmount: num("31.52"), TaxAmount: num("2.21")},
		},
		LineNetTotal: num("231.52"), TaxExclusiveTotal: num("231.52"), TaxTotal: num("40.21"),
		TaxInclusiveTotal: num("271.73"), PrepaidAmount: num("71.73"), AmountDue: num("200.00"),
		Preceding: &cii.Reference{Number: "RE-2026-00041", IssueDate: *date("2026-12-20")},
	}
	if got := germanDocument("credit_note").CII(); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	// A draft, as the check at issue passes it, has no number or issue date.
	draft := germanDocument("invoice")
	draft.Invoice.Number, draft.Invoice.IssueDate = nil, nil
	if defects := cii.Check(cii.XRechnung, draft.CII()); len(defects) != 0 {
		t.Errorf("defects of a complete draft: %+v", defects)
	}
}

func renderer(t *testing.T) *invoicepdf.Renderer {
	t.Helper()
	r, err := invoicepdf.New(invoicepdf.Options{TypstPath: typsttest.Path(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// poppler runs one of Poppler's tools on pdf and returns its output file.
func poppler(t *testing.T, pdf []byte, tool string, args ...string) string {
	t.Helper()
	bin, err := exec.LookPath(tool)
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s (poppler) not found in CI", tool)
		}
		t.Skipf("%s (poppler) not found", tool)
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.pdf"), filepath.Join(dir, "out")
	if err := os.WriteFile(in, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	for i, a := range args {
		args[i] = strings.NewReplacer("IN", in, "OUT", out).Replace(a)
	}
	if b, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", tool, err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Criterion 10: the page and the attached XML state the same document. The
// XML is read back from the PDF, and every value of it that the page prints
// is looked up in the page's text. The page leaves out what only software
// needs: contacts, trading names, and the buyer's register number.
func TestPDFAndItsXMLShowTheSame(t *testing.T) {
	r := renderer(t)
	for name, doc := range samples() {
		t.Run(name, func(t *testing.T) {
			pdf, checkedWith, err := doc.pdf(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(checkedWith, zugferdChecks) {
				t.Errorf("checked with %q", checkedWith)
			}
			page := strings.Join(strings.Fields(poppler(t, pdf, "pdftotext", "-enc", "UTF-8", "-layout", "IN", "OUT")), "")
			attached := poppler(t, pdf, "pdfdetach", "-savefile", "factur-x.xml", "-o", "OUT", "IN")
			if !strings.Contains(attached, "<ram:ID>"+string(cii.EN16931)+"</ram:ID>") {
				t.Fatal("the attachment is not in the EN 16931 profile")
			}

			// How the page prints an XML value, by element name.
			plain := func(v string) string { return v }
			german := func(v string) string { return strings.Replace(v, ".", ",", 1) }
			day := func(v string) string { return v[6:] + "." + v[4:6] + "." + v[:4] }
			printed := map[string]func(string) string{
				"ID": plain, "IssuerAssignedID": plain, "Name": plain, "Description": plain, "Content": plain, "BuyerReference": plain,
				"LineOne": plain, "LineTwo": plain, "LineThree": plain, "PostcodeCode": plain, "CityName": plain,
				"IBANID": plain, "BICID": plain, "AccountName": plain,
				"BilledQuantity": german, "ChargeAmount": german, "BasisQuantity": german, "LineTotalAmount": german,
				"BasisAmount": german, "CalculatedAmount": german, "TaxBasisTotalAmount": german, "GrandTotalAmount": german,
				"TotalPrepaidAmount": german, "DuePayableAmount": german, "RateApplicablePercent": german,
				"ExemptionReason": plain, "DateTimeString": day,
			}
			notOnThePage := []string{string(cii.EN16931), "urn:fdc:peppol.eu:2017:poacc:billing:01:1.0", "HRB 000000"}
			dec, element, seen := xml.NewDecoder(strings.NewReader(attached)), "", 0
			for {
				tok, err := dec.Token()
				if err != nil {
					break
				}
				switch tok := tok.(type) {
				case xml.StartElement:
					element = tok.Name.Local
				case xml.EndElement:
					element = ""
				case xml.CharData:
					show, value := printed[element], string(tok)
					if show == nil || slices.Contains(notOnThePage, value) {
						continue
					}
					// Without VAT the page says so in words, not as a rate or tax
					// of zero (ADR 0024).
					if element == "RateApplicablePercent" && value == "0" || element == "CalculatedAmount" && value == "0.00" {
						continue
					}
					seen++
					if want := strings.Join(strings.Fields(show(value)), ""); !strings.Contains(page, want) {
						t.Errorf("%s %q is in the XML, but %q is not on the page", element, value, want)
					}
				}
			}
			if strings.Contains(page, "0%") {
				t.Error("the page shows a rate of 0%")
			}
			if seen < 45 {
				t.Errorf("only %d values compared", seen)
			}
		})
	}
}

// Criterion 10: a document that is not valid in the plain profile, and a
// Japanese one, have a PDF without XML.
func TestPDFWithoutXML(t *testing.T) {
	r := renderer(t)
	unit := germanDocument("invoice")
	unit.Lines[0].UnitCode = "ZZ9"
	japanese := germanDocument("invoice")
	japanese.Invoice.Jurisdiction = "JP"
	for name, d := range map[string]Document{"unit code": unit, "japanese": japanese} {
		pdf, checkedWith, err := d.pdf(t.Context(), r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if bytes.Contains(pdf, []byte("factur-x")) || !slices.Equal(checkedWith, pdfChecks) {
			t.Errorf("%s: the PDF carries an XML, or says so: %q", name, checkedWith)
		}
	}
}

// Criterion 11: the versions recorded with a file are the ones CI runs.
func TestRecordedChecksAreTheOnesCIRuns(t *testing.T) {
	b, err := os.ReadFile("../../scripts/fetch-validators.sh")
	if err != nil {
		t.Fatal(err)
	}
	version := func(check, after string) string {
		_, v, _ := strings.Cut(check, after)
		v, _, _ = strings.Cut(v, ",")
		return v
	}
	for _, want := range []string{
		"validator-" + version(kositCheck, "KoSIT validator ") + "-standalone.jar",
		"validator-configuration-" + version(kositCheck, "XRechnung configuration ") + ".zip",
		"verapdf-greenfield-" + version(veraPDFCheck, "veraPDF ") + "-installer.zip",
		"Mustang-CLI-" + version(mustangCheck, "Mustang ") + ".jar",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("fetch-validators.sh does not fetch %s", want)
		}
	}
}

// TestWriteDocumentSamples writes one file of each type, made the way the
// drain makes them, for scripts/validate-xml.sh and validate-pdfs.sh.
func TestWriteDocumentSamples(t *testing.T) {
	xmlDir, pdfDir := os.Getenv("XML_SAMPLE_DIR"), os.Getenv("PDF_SAMPLE_DIR")
	if xmlDir == "" && pdfDir == "" {
		t.Skip("XML_SAMPLE_DIR and PDF_SAMPLE_DIR not set")
	}
	write := func(path string, b []byte, err error) {
		if err == nil {
			err = os.MkdirAll(filepath.Dir(path), 0o700)
		}
		if err == nil {
			err = os.WriteFile(path, b, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, d := range samples() {
		if xmlDir != "" {
			b, err := cii.Write(cii.XRechnung, d.CII())
			write(filepath.Join(xmlDir, "valid", name+".xml"), b, err)
		}
		if pdfDir != "" {
			b, _, err := d.pdf(t.Context(), renderer(t))
			write(filepath.Join(pdfDir, "zugferd", name+".pdf"), b, err)
		}
	}
}
