# Interview notes: slice 3, ZUGFeRD

Covers the first half: building the file. Issuing and storing it comes with the second half.

**What is a ZUGFeRD file?**
- One PDF that people read, with the same invoice inside as XML that software reads. In Germany the XML is the invoice; the page is a view of it.

**What makes a PDF with an attached XML a ZUGFeRD file?**
- **The attachment:** called `factur-x.xml`, attached to the whole document, marked as an "alternative" of the page.
- **The metadata:** four properties that say "this is an invoice, this is its file, this is its profile", and a description of those properties, which the archive format PDF/A demands.

**Typst cannot write that metadata. How did you solve it?**
- A PDF may be changed by adding to its end: a new version of one object, a small table that says where it is, and a link to the old table. Go adds a new version of the metadata object. The original bytes stay as they were.

**Why not a PDF library?**
- A library reads any PDF. We have one producer, Typst, at a pinned version, and replace one object. That is about 300 lines of Go with the standard library.

**Is it not risky to parse PDF with regular expressions?**
- It would be, for unknown files. This code accepts one exact layout and refuses everything else. If a new Typst version writes files differently, tests fail before the update is merged. A failed render can be repeated; a wrong invoice stays in an archive for eight years.

**How do you know the files are valid?**
- Three independent programs check a sample in CI: veraPDF the archive format, Mustang the ZUGFeRD metadata, KoSIT the invoice rules on the XML taken out of the PDF.
- Each one also gets a broken file that it must reject. That showed that Mustang lists errors in the PDF part and still ends with "valid" and exit code 0. A check of the exit code would have been green forever.

**Does CI prove that every live invoice is valid?**
- No. It proves the generator on samples. The Java validators do not run on the Go server.

**What did the strict check find?**
- Typst named the attachment `templates/factur-x.xml`, after its folder. ZUGFeRD needs exactly `factur-x.xml`. Our own code refused the file before a validator saw it.

**Why refuse an XRechnung in this step?**
- The metadata names the profile. An XRechnung inside a file that says "EN 16931" would contradict itself, and the specification gives it another file name.
