# 0021. Finish the ZUGFeRD file in Go, on top of Typst's PDF

- **Status:** Accepted. This is the first half of slice 3: the file. Issuing and storing it is the second half, [ADR 0020](0020-xrechnung.md), X8.
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review

## Context

A ZUGFeRD file is a PDF/A-3 with the invoice attached as XML, plus a block in the PDF's XMP metadata that says so. The rules and their sources are in [germany-zugferd.md](../domain/germany-zugferd.md).

Typst 0.15.1 writes PDF/A-3b and attaches files, but it cannot add its own XMP ([ADR 0006](0006-pdf-generation-with-typst.md)). The roadmap asked for a spike: let Go add the block, and build on it only if veraPDF, Mustang, and KoSIT accept the file.

## Options

**A. Go appends the block as an incremental update.** PDF lets a program change a file by adding new versions of objects at its end. Only the metadata object changes. Small, but the code must read a little of the PDF.

**B. A Go PDF library, such as `pdfcpu` (Apache-2.0).** It reads any PDF. We have exactly one producer, pinned by digest, and need to replace one object, so a general parser adds a dependency without a need.

**C. Mustang, which builds ZUGFeRD files itself.** It is Java, a second runtime that the Go server on Vercel does not have.

**D. Wait for Typst.** Custom XMP is an open request ([typst#5667][typst-5667]).

## Decision

**Option A.** The spike passed on 2026-12-26, so its code became the package `internal/zugferd`: one function, `Finish(pdf, invoice)`, standard library only.

- **Z1. Typst attaches, Go describes.** `invoice.typ` attaches the XML when `Input.InvoiceXML` is set. `Finish` then adds the metadata.
- **Z2. Refuse what is not expected.** `Finish` knows the layout that the pinned Typst writes: one classic cross-reference table, a plain XMP stream, one attachment. Anything else is an error. A failed render is retried and logged; a wrong invoice would be archived for eight years.
- **Z3. Always the EN 16931 profile.** `Finish` reads the profile from the XML and refuses any other, an XRechnung included, because the metadata would contradict it.
- **Z4. The attachment is checked too**, for its name, `Alternative`, `text/xml`, and size. Mustang does not check the relationship, so nothing else would notice a mistake.
- **Z5. IDs.** The first part of the PDF's ID stays. The second part is a hash of the new content, so the same input still gives the same bytes ([ADR 0017](0017-pdf-rendering-and-storage.md), D2).
- **Z6. The new part joins the existing list of extension schemas.** Typst already writes one, and XMP allows a property only once.
- **Z7. Validators.** `scripts/fetch-validators.sh` gets them, pinned by version and SHA-256; `scripts/validate-pdfs.sh` runs them, in CI in a job of its own and by hand without Docker. They never ship with the server.

| Tool | Version | License | What it proves |
|---|---|---|---|
| veraPDF | 1.30.4 | GPL-3.0+ or MPL-2.0+ | PDF/A-3b, including the described metadata |
| Mustang | 2.27.0 | Apache-2.0 | ZUGFeRD metadata; the XML against the 2.6 rules |
| KoSIT validator, configuration 2026-08-31 | 1.6.3 | Apache-2.0 | The XML, extracted from the PDF, against EN 16931 |

## Acceptance criteria

1. The attached XML is byte for byte the input, under the right name, relationship, and type, and the page does not change.
2. The metadata has the `fx` properties and their description, and keeps everything Typst wrote.
3. The original bytes are the start of the new file; one incremental update follows.
4. The same input gives the same bytes.
5. A PDF with another structure is refused.
6. XML that is not CII in the EN 16931 profile is refused.
7. Without XML, a render gives the same bytes as before this change.
8. veraPDF, Mustang, and KoSIT accept the sample, and each rejects a file that is broken for it.

Criteria 2 to 6 are tested in `internal/zugferd`; 1, 4, and 6 with real Typst output in `internal/invoicepdf`; 8 in CI. Criterion 7 was checked once by comparing all six samples with those of the commit before; a test keeps ZUGFeRD parts out of plain PDFs.

## What the spike found

- **Typst names an attachment by its path from the project root.** The file was first called `templates/factur-x.xml`, which ZUGFeRD forbids. Z4 caught it before any validator ran. A leading slash fixes it.
- **Mustang's exit code cannot be trusted.** For a file without the ZUGFeRD metadata, and for one that is not valid PDF/A, version 2.27.0 lists the errors, then ends with "valid" and exit code 0. The script counts the verdict of each part instead. Only the files that must fail showed this.
- **Cost.** `Finish` takes about 0.6 ms. The sample grows from 36.5 to 44.4 KB.

## Consequences

**Positive**

- No new runtime, dependency, or service. The PDF without XML is untouched.
- The validators run the same way on Hamza's machine and in CI.

**Negative, and how we handle it**

- **A Typst update can change the layout.** Then every ZUGFeRD render fails, and so do the tests, before the update is merged.
- **CI needs `software.verapdf.org`**, which has no copy on GitHub. An outage makes CI red, not production.
- **CI proves the generator, not each live file.** The validation record of slice 3 must say that.

**Checks**

- 35 mutations: 33 failed a test, three of them only after the tests got new cases. The two left cannot change what is refused, because a later check refuses the same input.

## Follow-ups

- Second half of slice 3: render with the XML from `internal/cii`, which must use the plain EN 16931 profile here (Z3); store the file; test that PDF and XML show the same values.
- Hamza: get the 2.6 package from FeRD, which asks for a name and an e-mail address, and compare its chapter 6 with the domain note.
- Slice 2 adds its own KoSIT step. Both can use one script once both are merged.

[typst-5667]: https://github.com/typst/typst/issues/5667
