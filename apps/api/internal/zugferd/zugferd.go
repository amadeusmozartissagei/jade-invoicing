// Package zugferd turns a PDF/A-3b that carries an invoice as XML into a
// ZUGFeRD file (also called Factur-X), profile EN 16931 (ADR 0021).
//
// Typst writes the PDF and attaches the XML. What it cannot write is the
// block in the PDF's XMP metadata that says "this is a ZUGFeRD invoice, and
// the data is in factur-x.xml". Finish adds that block as an incremental
// update, the way the PDF format itself provides for changes: the original
// bytes stay, and a new version of the metadata object follows them.
//
// It is not a PDF library. It knows the one layout that the pinned Typst
// version writes and refuses everything else, so a new Typst version either
// still works or fails a test, and never gives a broken invoice.
package zugferd

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

// FileName is the name the specification requires for the attached XML
// (docs/domain/germany-zugferd.md).
const FileName = "factur-x.xml"

// profile is the EN 16931 profile's identifier in the XML (BT-24).
const profile = "urn:cen.eu:en16931:2017"

const namespace = "urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#"

// properties is what ZUGFeRD readers look for.
const properties = `<rdf:Description rdf:about="" xmlns:fx="` + namespace + `">` +
	`<fx:DocumentType>INVOICE</fx:DocumentType>` +
	`<fx:DocumentFileName>` + FileName + `</fx:DocumentFileName>` +
	`<fx:Version>1.0</fx:Version>` +
	`<fx:ConformanceLevel>EN 16931</fx:ConformanceLevel>` +
	`</rdf:Description>`

// extensionSchema describes those properties, because PDF/A allows properties
// that are not predefined only with a description in the same file.
var extensionSchema = `<rdf:li rdf:parseType="Resource">` +
	`<pdfaSchema:schema>Factur-X PDFA Extension Schema</pdfaSchema:schema>` +
	`<pdfaSchema:namespaceURI>` + namespace + `</pdfaSchema:namespaceURI>` +
	`<pdfaSchema:prefix>fx</pdfaSchema:prefix>` +
	`<pdfaSchema:property><rdf:Seq>` +
	property("DocumentFileName", "name of the embedded XML invoice file") +
	property("DocumentType", "INVOICE") +
	property("Version", "The actual version of the Factur-X XML schema") +
	property("ConformanceLevel", "The conformance level of the embedded Factur-X data") +
	`</rdf:Seq></pdfaSchema:property></rdf:li>`

func property(name, description string) string {
	return `<rdf:li rdf:parseType="Resource">` +
		`<pdfaProperty:name>` + name + `</pdfaProperty:name>` +
		`<pdfaProperty:valueType>Text</pdfaProperty:valueType>` +
		`<pdfaProperty:category>external</pdfaProperty:category>` +
		`<pdfaProperty:description>` + description + `</pdfaProperty:description></rdf:li>`
}

// Finish returns pdf as a ZUGFeRD file. pdf must be Typst's PDF/A-3b output
// with invoice, a CII file in the EN 16931 profile, attached as FileName. The
// same input gives the same bytes.
func Finish(pdf, invoice []byte) ([]byte, error) {
	if err := checkProfile(invoice); err != nil {
		return nil, fmt.Errorf("zugferd: %w", err)
	}
	f, err := parse(pdf)
	if err != nil {
		return nil, fmt.Errorf("zugferd: unexpected PDF: %w", err)
	}
	catalog, err := f.object(f.root)
	if err != nil {
		return nil, fmt.Errorf("zugferd: unexpected PDF: catalog: %w", err)
	}
	if err := f.checkAttachment(catalog, len(invoice)); err != nil {
		return nil, fmt.Errorf("zugferd: unexpected PDF: attachment: %w", err)
	}
	number, xmp, err := f.metadata(catalog)
	if err != nil {
		return nil, fmt.Errorf("zugferd: unexpected PDF: metadata: %w", err)
	}
	xmp, err = describe(xmp)
	if err != nil {
		return nil, fmt.Errorf("zugferd: unexpected PDF: metadata: %w", err)
	}

	var out bytes.Buffer
	out.Write(pdf)
	out.WriteByte('\n')
	object := out.Len()
	fmt.Fprintf(&out, "%d 0 obj\n<</Length %d/Type/Metadata/Subtype/XML>>\nstream\n%s\nendstream\nendobj\n", number, len(xmp), xmp)
	xref := out.Len()
	// The first part of the ID names the document for good; the second one
	// names this version of the file (ISO 32000-1, 14.4).
	version := sha256.Sum256(out.Bytes())
	fmt.Fprintf(&out, "xref\n%d 1\n%010d 00000 n\r\n", number, object)
	fmt.Fprintf(&out, "trailer\n<</Size %d/Root %d 0 R/Info %d 0 R/ID[%s<%x>]/Prev %d>>\nstartxref\n%d\n%%%%EOF",
		len(f.entries), f.root, f.info, f.id, version[:16], f.xref, xref)
	return out.Bytes(), nil
}

// checkProfile makes sure the XML is what the metadata will say it is
// (BR-HYBRID-15).
func checkProfile(invoice []byte) error {
	var doc struct {
		XMLName xml.Name `xml:"urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100 CrossIndustryInvoice"`
		Profile string   `xml:"ExchangedDocumentContext>GuidelineSpecifiedDocumentContextParameter>ID"`
	}
	dec := xml.NewDecoder(bytes.NewReader(invoice))
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("the invoice is not a CII file: %w", err)
	}
	for {
		switch t, err := dec.Token(); {
		case errors.Is(err, io.EOF):
			if doc.Profile != profile {
				return fmt.Errorf("the invoice's profile is %q, not %q", doc.Profile, profile)
			}
			return nil
		case err != nil:
			return fmt.Errorf("the invoice is not a CII file: %w", err)
		default:
			if _, ok := t.(xml.StartElement); ok {
				return errors.New("the invoice is more than one XML document")
			}
		}
	}
}

// file is a PDF with one classic cross-reference table and no updates.
type file struct {
	b          []byte
	xref       int   // where the table starts
	entries    []int // where each object starts; 0 for a free entry
	root, info int   // object numbers of the catalog and the document information
	id         string
}

var (
	endRe     = regexp.MustCompile(`\nstartxref\n(\d{1,10})\n%%EOF\n?$`)
	xrefRe    = regexp.MustCompile(`^xref\n0 (\d{1,7})\n`)
	entryRe   = regexp.MustCompile(`^(\d{10}) \d{5} ([nf])\r\n$`)
	trailerRe = regexp.MustCompile(`^trailer\n<</Size (\d{1,7})/Root (\d{1,7}) 0 R/Info (\d{1,7}) 0 R/ID\[(\([A-Za-z0-9+/=]+\))\([A-Za-z0-9+/=]+\)\]>>$`)

	metadataRefRe = regexp.MustCompile(`/Metadata (\d{1,7}) 0 R`)
	metadataRe    = regexp.MustCompile(`^<</Length (\d{1,9})/Type/Metadata/Subtype/XML>>\nstream\n`)

	attachedRe = regexp.MustCompile(`/Names<</EmbeddedFiles<</Names\[\(factur-x\.xml\)(\d{1,7}) 0 R\]>>>>/AF\[(\d{1,7}) 0 R\]`)
	filespecRe = regexp.MustCompile(`^<</Type/Filespec/F\(factur-x\.xml\)/UF\(factur-x\.xml\)/EF<</F (\d{1,7}) 0 R/UF (\d{1,7}) 0 R>>/AFRelationship/Alternative/`)
	embeddedRe = regexp.MustCompile(`^<</Length \d{1,9}/Type/EmbeddedFile(?:/Filter/FlateDecode)?/Subtype/text#2Fxml/Params<</Size (\d{1,9})/ModDate\(D:\d{14}Z\)>>(?:/Filter/FlateDecode)?>>\nstream\n`)
)

// atoi reads digits that a pattern above has already limited in number.
func atoi(b []byte) int {
	n, _ := strconv.Atoi(string(b))
	return n
}

func parse(b []byte) (*file, error) {
	end := endRe.FindSubmatchIndex(b)
	if end == nil {
		return nil, errors.New("no startxref at the end")
	}
	f := &file{b: b, xref: atoi(b[end[2]:end[3]])}
	if f.xref > end[0] {
		return nil, errors.New("startxref points outside the file")
	}
	table := b[f.xref:end[0]]
	head := xrefRe.FindSubmatch(table)
	if head == nil {
		return nil, errors.New("no cross-reference table at startxref")
	}
	table = table[len(head[0]):]
	const entryLen = 20
	size := atoi(head[1])
	if len(table) < size*entryLen {
		return nil, errors.New("the cross-reference table is too short")
	}
	f.entries = make([]int, size)
	for i := range f.entries {
		e := entryRe.FindSubmatch(table[i*entryLen : (i+1)*entryLen])
		if e == nil {
			return nil, fmt.Errorf("cross-reference entry %d is malformed", i)
		}
		if e[2][0] == 'n' {
			f.entries[i] = atoi(e[1])
		}
	}
	trailer := trailerRe.FindSubmatch(table[size*entryLen:])
	if trailer == nil {
		return nil, errors.New("the trailer has other entries than expected")
	}
	if atoi(trailer[1]) != size {
		return nil, errors.New("the trailer's size is not the number of entries")
	}
	f.root, f.info, f.id = atoi(trailer[2]), atoi(trailer[3]), string(trailer[4])
	return f, nil
}

// object returns what follows "n 0 obj", up to the end of the file's body.
func (f *file) object(n int) ([]byte, error) {
	if n >= len(f.entries) || f.entries[n] == 0 || f.entries[n] >= f.xref {
		return nil, fmt.Errorf("object %d is not in the file", n)
	}
	b, ok := bytes.CutPrefix(f.b[f.entries[n]:f.xref], fmt.Appendf(nil, "%d 0 obj\n", n))
	if !ok {
		return nil, fmt.Errorf("object %d is not where the table says", n)
	}
	return b, nil
}

// dictionary returns object n up to its end; n must not be a stream.
func dictionary(object []byte) []byte {
	d, _, _ := bytes.Cut(object, []byte("\nendobj\n"))
	return d
}

// checkAttachment makes sure the XML is attached the way ZUGFeRD wants it in
// Germany: to the whole document, under the fixed name, as an alternative to
// the page, as text/xml.
func (f *file) checkAttachment(catalog []byte, size int) error {
	refs := attachedRe.FindSubmatch(dictionary(catalog))
	if refs == nil || !bytes.Equal(refs[1], refs[2]) {
		return errors.New("the document does not have exactly one attachment named " + FileName)
	}
	spec, err := f.object(atoi(refs[1]))
	if err != nil {
		return err
	}
	m := filespecRe.FindSubmatch(dictionary(spec))
	if m == nil || !bytes.Equal(m[1], m[2]) {
		return errors.New("not an alternative named " + FileName)
	}
	embedded, err := f.object(atoi(m[1]))
	if err != nil {
		return err
	}
	e := embeddedRe.FindSubmatch(embedded)
	if e == nil {
		return errors.New("not a text/xml file with a date")
	}
	if atoi(e[1]) != size {
		return errors.New("not the same size as the invoice")
	}
	return nil
}

// metadata returns the number and the content of the XMP metadata object.
func (f *file) metadata(catalog []byte) (int, []byte, error) {
	refs := metadataRefRe.FindAllSubmatch(dictionary(catalog), -1)
	if len(refs) != 1 {
		return 0, nil, fmt.Errorf("the catalog names %d, want 1", len(refs))
	}
	n := atoi(refs[0][1])
	b, err := f.object(n)
	if err != nil {
		return 0, nil, err
	}
	m := metadataRe.FindSubmatch(b)
	if m == nil {
		return 0, nil, errors.New("not a plain XMP stream")
	}
	b, length := b[len(m[0]):], atoi(m[1])
	if length > len(b) || !bytes.HasPrefix(b[length:], []byte("\nendstream\nendobj\n")) {
		return 0, nil, errors.New("the stream's length is wrong")
	}
	return n, b[:length], nil
}

// describe adds the ZUGFeRD block to the XMP metadata. The description joins
// the list of extension schemas that Typst writes, because XMP allows only
// one such list.
func describe(xmp []byte) ([]byte, error) {
	if !bytes.Contains(xmp, []byte("<pdfaid:part>3</pdfaid:part>")) {
		return nil, errors.New("not PDF/A-3")
	}
	if bytes.Contains(xmp, []byte("<fx:")) {
		return nil, errors.New("already has a ZUGFeRD block")
	}
	for _, in := range []struct{ before, add string }{
		{"</rdf:Bag></pdfaExtension:schemas>", extensionSchema},
		{"</rdf:RDF>", properties},
	} {
		if bytes.Count(xmp, []byte(in.before)) != 1 || bytes.Count(xmp, []byte("<pdfaExtension:schemas><rdf:Bag>")) != 1 {
			return nil, fmt.Errorf("want %s exactly once", in.before)
		}
		xmp = bytes.Replace(xmp, []byte(in.before), []byte(in.add+in.before), 1)
	}
	return xmp, nil
}
