package invoicepdf_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
)

// germanXML is germanInvoice as a CII file in the EN 16931 profile.
func germanXML(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/factur-x.xml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func render(t *testing.T, r *invoicepdf.Renderer, in invoicepdf.Input) []byte {
	t.Helper()
	pdf, err := r.Render(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return pdf.Bytes
}

// attached returns the factur-x.xml that pdfdetach finds in pdf.
func attached(t *testing.T, pdf []byte) []byte {
	t.Helper()
	bin, err := exec.LookPath("pdfdetach")
	if err != nil {
		missing(t, "pdfdetach (poppler) not found")
	}
	dir := t.TempDir()
	in, out := filepath.Join(dir, "doc.pdf"), filepath.Join(dir, "out.xml")
	if err := os.WriteFile(in, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command(bin, "-savefile", "factur-x.xml", "-o", out, in).CombinedOutput(); err != nil {
		t.Fatalf("pdfdetach: %v: %s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ADR 0021, criteria 1 and 4: a reader finds exactly the bytes of the XML,
// the page still shows the invoice, and a retried render gives the same file.
func TestZUGFeRDCarriesTheInvoiceXML(t *testing.T) {
	r := renderer(t)
	in := germanInvoice()
	in.InvoiceXML = germanXML(t)
	pdf := render(t, r, in)
	if got := attached(t, pdf); !bytes.Equal(got, in.InvoiceXML) {
		t.Errorf("the attached XML has %d bytes, want the %d of the invoice", len(got), len(in.InvoiceXML))
	}
	if got, want := pdfText(t, pdf), text(t, r, germanInvoice()); got != want {
		t.Errorf("the page changed\n--- with XML ---\n%s\n--- without ---\n%s", got, want)
	}
	if !bytes.Equal(pdf, render(t, r, in)) {
		t.Error("two renders of the same input differ")
	}
}

// ADR 0021, criterion 7: without XML nothing changes.
func TestNoXMLNoZUGFeRD(t *testing.T) {
	pdf := render(t, renderer(t), germanInvoice())
	for _, s := range []string{"factur-x", "/AF[", "/Prev"} {
		if bytes.Contains(pdf, []byte(s)) {
			t.Errorf("a PDF without XML contains %q", s)
		}
	}
}

// The finishing step reads Typst's file structure, so it must hold for more
// than the short sample: several pages, Japanese fonts, and a document number
// that looks like the metadata's own markup.
func TestZUGFeRDWithOtherDocuments(t *testing.T) {
	long := germanInvoice()
	for range 7 {
		long.Lines = append(long.Lines, long.Lines...)
	}
	japanese := germanInvoice()
	japanese.Buyer.Name = "株式会社サンプル商事"
	markup := germanInvoice()
	markup.Number = `</rdf:Bag></pdfaExtension:schemas></rdf:RDF><fx:Version>(\)`
	r := renderer(t)
	for name, in := range map[string]invoicepdf.Input{"long": long, "japanese name": japanese, "markup in the number": markup} {
		t.Run(name, func(t *testing.T) {
			in.InvoiceXML = germanXML(t)
			if got := attached(t, render(t, r, in)); !bytes.Equal(got, in.InvoiceXML) {
				t.Error("the attached XML is not the invoice")
			}
		})
	}
}

// ADR 0021, criterion 6: the metadata always says EN 16931.
func TestZUGFeRDRefusesAnXRechnung(t *testing.T) {
	in := germanInvoice()
	in.InvoiceXML = bytes.Replace(germanXML(t), []byte("urn:cen.eu:en16931:2017"),
		[]byte("urn:cen.eu:en16931:2017#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0"), 1)
	if _, err := renderer(t).Render(context.Background(), in); err == nil || !strings.Contains(err.Error(), "profile") {
		t.Fatalf("err = %v, want a refusal that names the profile", err)
	}
}

// TestWriteZUGFeRDSamples writes the files that scripts/validate-pdfs.sh gives
// to veraPDF, Mustang, and KoSIT: one that all three must accept, and one for
// each of them to reject, which shows that they really look (criterion 8).
func TestWriteZUGFeRDSamples(t *testing.T) {
	dir := os.Getenv("PDF_SAMPLE_DIR")
	if dir == "" {
		t.Skip("PDF_SAMPLE_DIR not set")
	}
	r := renderer(t)
	in := germanInvoice()
	in.InvoiceXML = germanXML(t)
	valid := render(t, r, in)

	replace := func(b []byte, old, repl string) []byte {
		if len(old) != len(repl) || !bytes.Contains(b, []byte(old)) {
			t.Fatalf("cannot replace %q in place", old)
		}
		return bytes.ReplaceAll(b, []byte(old), []byte(repl))
	}
	wrong := in
	wrong.InvoiceXML = replace(in.InvoiceXML, "<ram:GrandTotalAmount>271.71<", "<ram:GrandTotalAmount>999.99<")
	typstOnly := valid[:bytes.Index(valid, []byte("%%EOF"))+len("%%EOF")]

	for name, pdf := range map[string][]byte{
		"zugferd/de-invoice.pdf": valid,
		// Without the update it is still PDF/A-3b, but not ZUGFeRD.
		"invalid/no-zugferd-metadata.pdf": typstOnly,
		// The schema no longer describes the fx properties, so not PDF/A.
		"invalid/no-extension-schema.pdf": replace(valid, "<pdfaSchema:namespaceURI>urn:factur-x:", "<pdfaSchema:namespaceURI>urn:factur-y:"),
		"invalid/wrong-total.pdf":         render(t, r, wrong),
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, pdf, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
