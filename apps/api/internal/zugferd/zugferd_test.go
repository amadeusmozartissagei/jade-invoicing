package zugferd_test

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/zugferd"
)

// These tests use a small file written the way Typst 0.15.1 writes one, so
// each part can be broken on its own. The tests with real Typst output are in
// internal/invoicepdf, and CI runs veraPDF, Mustang, and KoSIT on that.

const invoice = `<rsm:CrossIndustryInvoice xmlns:rsm="urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100" xmlns:ram="urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100"><rsm:ExchangedDocumentContext><ram:GuidelineSpecifiedDocumentContextParameter><ram:ID>urn:cen.eu:en16931:2017</ram:ID></ram:GuidelineSpecifiedDocumentContextParameter></rsm:ExchangedDocumentContext></rsm:CrossIndustryInvoice>`

const xmp = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/" xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/" xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#"><dc:title>Rechnung 1</dc:title><pdfaExtension:schemas><rdf:Bag><rdf:li rdf:parseType="Resource"><pdfaSchema:prefix>xmpMM</pdfaSchema:prefix></rdf:li></rdf:Bag></pdfaExtension:schemas><pdfaid:part>3</pdfaid:part><pdfaid:conformance>B</pdfaid:conformance></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="r"?>`

// objects are the numbered objects of the file, from 1.
func objects() []string {
	return []string{
		"<</Type/Pages/Count 0/Kids[]>>",
		"<</Type/Filespec/F(factur-x.xml)/UF(factur-x.xml)/EF<</F 3 0 R/UF 3 0 R>>/AFRelationship/Alternative/Desc(Rechnungsdaten)>>",
		fmt.Sprintf("<</Length %d/Type/EmbeddedFile/Subtype/text#2Fxml/Params<</Size %d/ModDate(D:20261123093000Z)>>>>\nstream\n%s\nendstream", len(invoice), len(invoice), invoice),
		"<</Title(Rechnung 1)>>",
		fmt.Sprintf("<</Length %d/Type/Metadata/Subtype/XML>>\nstream\n%s\nendstream", len(xmp), xmp),
		"<</Type/Catalog/Pages 1 0 R/Metadata 5 0 R/Names<</EmbeddedFiles<</Names[(factur-x.xml)2 0 R]>>>>/AF[2 0 R]>>",
	}
}

func build(objs []string) []byte {
	var b, xref bytes.Buffer
	b.WriteString("%PDF-1.7\n%\x80\x80\x80\x80\n\n")
	for i, o := range objs {
		fmt.Fprintf(&xref, "%010d 00000 n\r\n", b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n\n", i+1, o)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f\r\n%s", len(objs)+1, xref.String())
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 6 0 R/Info 4 0 R/ID[(JoAULs2yGeGFqw==)(JoAULs2yGeGFqw==)]>>\nstartxref\n%d\n%%%%EOF", len(objs)+1, start)
	return b.Bytes()
}

func finish(t *testing.T, pdf []byte) []byte {
	t.Helper()
	out, err := zugferd.Finish(pdf, []byte(invoice))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

var update = regexp.MustCompile(`(?s)^\n5 0 obj\n<</Length (\d+)/Type/Metadata/Subtype/XML>>\nstream\n(.*)\nendstream\nendobj\nxref\n5 1\n(\d{10}) 00000 n\r\ntrailer\n<</Size 7/Root 6 0 R/Info 4 0 R/ID\[\(JoAULs2yGeGFqw==\)<([0-9a-f]{32})>\]/Prev (\d+)>>\nstartxref\n(\d+)\n%%EOF$`)

// Criterion 3: the original file stays as it is, and what follows is one
// incremental update that replaces only the metadata object.
func TestFinishAppendsOneIncrementalUpdate(t *testing.T) {
	pdf := build(objects())
	out := finish(t, pdf)
	if !bytes.HasPrefix(out, pdf) {
		t.Fatal("the original bytes changed")
	}
	m := update.FindSubmatch(out[len(pdf):])
	if m == nil {
		t.Fatalf("unexpected update:\n%s", out[len(pdf):])
	}
	num := func(i int) int { n, _ := strconv.Atoi(string(m[i])); return n }
	if num(1) != len(m[2]) {
		t.Errorf("Length = %d, the stream has %d bytes", num(1), len(m[2]))
	}
	if !bytes.HasPrefix(out[num(3):], []byte("5 0 obj\n")) {
		t.Error("the cross-reference entry does not point to the new object")
	}
	if !bytes.HasPrefix(out[num(6):], []byte("xref\n5 1\n")) {
		t.Error("startxref does not point to the new section")
	}
	if !bytes.HasPrefix(pdf[num(5):], []byte("xref\n0 7\n")) {
		t.Error("Prev does not point to the original section")
	}
}

// Criterion 2: the Factur-X properties, declared in the one list of extension
// schemas, next to everything that was there.
func TestFinishDescribesTheInvoiceInTheMetadata(t *testing.T) {
	pdf := build(objects())
	m := update.FindSubmatch(finish(t, pdf)[len(pdf):])
	if m == nil {
		t.Fatal("no update")
	}
	got := string(m[2])
	for _, want := range []string{
		`xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#"`,
		"<fx:DocumentType>INVOICE</fx:DocumentType>",
		"<fx:DocumentFileName>factur-x.xml</fx:DocumentFileName>",
		"<fx:Version>1.0</fx:Version>",
		"<fx:ConformanceLevel>EN 16931</fx:ConformanceLevel>",
		"<pdfaSchema:namespaceURI>urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#</pdfaSchema:namespaceURI>",
		"<pdfaSchema:prefix>fx</pdfaSchema:prefix>",
		// Kept from the original.
		"<dc:title>Rechnung 1</dc:title>", "<pdfaSchema:prefix>xmpMM</pdfaSchema:prefix>",
		"<pdfaid:part>3</pdfaid:part>", "<pdfaid:conformance>B</pdfaid:conformance>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the metadata lacks %s", want)
		}
	}
	for _, name := range []string{"DocumentType", "DocumentFileName", "Version", "ConformanceLevel"} {
		if !strings.Contains(got, "<pdfaProperty:name>"+name+"</pdfaProperty:name>") {
			t.Errorf("the extension schema does not describe %s", name)
		}
	}
	// XMP allows a property once, so a second list would be invalid.
	if n := strings.Count(got, "<pdfaExtension:schemas>"); n != 1 {
		t.Errorf("%d lists of extension schemas, want 1", n)
	}
	dec := xml.NewDecoder(strings.NewReader(got))
	for {
		if _, err := dec.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("the metadata is not well-formed: %v", err)
		}
	}
}

// Criterion 4: a retried render must give the same bytes, and the second part
// of the ID must change with the content.
func TestFinishIsDeterministic(t *testing.T) {
	id := func(b []byte) string { return string(regexp.MustCompile(`<([0-9a-f]{32})>\]/Prev`).FindSubmatch(b)[1]) }
	a, b := finish(t, build(objects())), finish(t, build(objects()))
	if !bytes.Equal(a, b) {
		t.Fatal("the same input gave different bytes")
	}
	objs := objects()
	objs[3] = "<</Title(Rechnung 2)>>"
	if id(a) == id(finish(t, build(objs))) {
		t.Error("two different files have the same ID")
	}
}

// Criterion 5: anything that is not laid out as expected is refused.
func TestFinishRefusesUnexpectedPDFs(t *testing.T) {
	object := func(n int, old, repl string) func() []byte {
		return func() []byte {
			objs := objects()
			if !strings.Contains(objs[n-1], old) {
				t.Fatalf("object %d lacks %q", n, old)
			}
			objs[n-1] = strings.Replace(objs[n-1], old, repl, 1)
			return build(objs)
		}
	}
	// metadata keeps the stream's length right, so only the content is wrong.
	metadata := func(old, repl string) func() []byte {
		return func() []byte {
			changed := strings.Replace(xmp, old, repl, 1)
			if changed == xmp {
				t.Fatalf("the metadata lacks %q", old)
			}
			objs := objects()
			objs[4] = fmt.Sprintf("<</Length %d/Type/Metadata/Subtype/XML>>\nstream\n%s\nendstream", len(changed), changed)
			return build(objs)
		}
	}
	file := func(old, repl string) func() []byte {
		return func() []byte {
			b := build(objects())
			if !bytes.Contains(b, []byte(old)) {
				t.Fatalf("the file lacks %q", old)
			}
			return bytes.Replace(b, []byte(old), []byte(repl), 1)
		}
	}
	cases := map[string]func() []byte{
		"empty":                  func() []byte { return nil },
		"not a PDF":              func() []byte { return []byte("hello") },
		"cut off":                func() []byte { b := build(objects()); return b[:len(b)-3] },
		"finished already":       func() []byte { return finish(t, build(objects())) },
		"encrypted":              file("/Info 4 0 R", "/Info 4 0 R/Encrypt 1 0 R"),
		"cross-reference stream": file("xref\n0 7\n", "XREF\n0 7\n"),
		"table is shorter than said": func() []byte {
			b := file("xref\n0 7\n", "xref\n0 8\n")()
			trailer, end := bytes.Index(b, []byte("trailer")), bytes.LastIndex(b, []byte("\nstartxref"))
			return append(b[:trailer:trailer], b[end:]...)
		},
		"startxref outside the file":  file("startxref\n", "startxref\n9"),
		"size is not the entry count": file("/Size 7", "/Size 8"),
		"root outside the table":      file("/Root 6 0 R", "/Root 9 0 R"),
		"entry points elsewhere":      file("6 0 obj", "7 0 obj"),
		"entry is free":               file(" 00000 n\r\ntrailer", " 00000 f\r\ntrailer"),
		"no metadata":                 object(6, "/Metadata 5 0 R", ""),
		"two metadata entries":        object(6, "/Metadata 5 0 R", "/Metadata 5 0 R/Metadata 5 0 R"),
		"metadata is compressed":      object(5, "/Subtype/XML", "/Subtype/XML/Filter/FlateDecode"),
		"metadata length too long":    object(5, "<</Length ", "<</Length 1"),
		"metadata length too short":   object(5, fmt.Sprintf("<</Length %d", len(xmp)), fmt.Sprintf("<</Length %d", len(xmp)-1)),
		"no attachment":               object(6, "/AF[2 0 R]", ""),
		"two attachments":             object(6, "/AF[2 0 R]", "/AF[2 0 R 2 0 R]"),
		"lists name different files":  object(6, "/AF[2 0 R]", "/AF[1 0 R]"),
		"two versions of the file":    object(2, "/UF 3 0 R", "/UF 1 0 R"),
		"attachment not listed":       object(6, "/Names<</EmbeddedFiles<</Names[(factur-x.xml)2 0 R]>>>>", ""),
		"attachment has another name": object(2, "/F(factur-x.xml)", "/F(invoice.xml)"),
		"attachment is only data":     object(2, "/Alternative", "/Data"),
		"attachment is not text/xml":  object(3, "text#2Fxml", "text#2Fcsv"),
		"attachment is another file":  object(3, "/Size ", "/Size 1"),
		"no extension schemas":        metadata("<pdfaExtension:schemas><rdf:Bag>", "<pdfaExtension:schemas><rdf:Seq>"),
		"two RDF blocks":              metadata("</rdf:RDF>", "</rdf:RDF></rdf:RDF>"),
		"already described":           metadata("<dc:title>", "<fx:Version>1.0</fx:Version><dc:title>"),
		"not PDF/A-3":                 metadata("<pdfaid:part>3<", "<pdfaid:part>2<"),
	}
	for name, pdf := range cases {
		t.Run(name, func(t *testing.T) {
			if out, err := zugferd.Finish(pdf(), []byte(invoice)); err == nil {
				t.Errorf("accepted, %d bytes", len(out))
			}
		})
	}
}

// Criterion 6: the metadata says EN 16931, so the XML must say it too
// (BR-HYBRID-15).
func TestFinishRefusesOtherXML(t *testing.T) {
	const profile = "urn:cen.eu:en16931:2017"
	cases := map[string]string{
		"XRechnung":     strings.Replace(invoice, profile, profile+"#compliant#urn:xeinkauf.de:kosit:xrechnung_3.0", 1),
		"no profile":    strings.Replace(invoice, profile, "", 1),
		"another root":  strings.ReplaceAll(invoice, "CrossIndustryInvoice:100", "CrossIndustryOrder:100"),
		"not XML":       "invoice",
		"unclosed":      strings.TrimSuffix(invoice, "</rsm:CrossIndustryInvoice>"),
		"two documents": invoice + invoice,
	}
	for name, x := range cases {
		t.Run(name, func(t *testing.T) {
			// The attachment's recorded size fits, so only the XML is wrong.
			objs := objects()
			objs[2] = strings.Replace(objs[2], fmt.Sprintf("/Size %d", len(invoice)), fmt.Sprintf("/Size %d", len(x)), 1)
			_, err := zugferd.Finish(build(objs), []byte(x))
			if err == nil {
				t.Fatal("accepted")
			}
			if strings.Contains(err.Error(), "attach") {
				t.Errorf("refused for another reason: %v", err)
			}
		})
	}
}
