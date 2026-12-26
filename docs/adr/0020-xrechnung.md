# 0020. Write XRechnung in Go from the issued rows, and refuse to issue what cannot become one

- **Status:** Accepted. [ADR 0024](0024-tax-categories.md) exempts small businesses from X4 (T9).
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

Slice 2 of the [roadmap](../roadmap.md): every issued German document gets an XRechnung 3.0 file next to its PDF. Slice 3 has the container for a ZUGFeRD file ([ADR 0021](0021-zugferd-file-from-a-typst-pdf.md)), but nothing passes it any XML yet.

For VAT the XML is the invoice, and an issued document cannot change. So a document that lacks something the XML needs could never be repaired. Until now, issuing checked only what § 14 UStG asks for ([ADR 0016](0016-issue-void-correct-and-outbox.md), I3).

The rules and their sources are in [germany-xrechnung.md](../domain/germany-xrechnung.md).

## Options for writing the XML

**A. Our own writer with `encoding/xml`.** About 60 fields in a fixed order. No dependency. The official validator, which CI runs, says whether it is right.

**B. A Go e-invoicing library.** It brings its own invoice model and its own calculation. Our totals are already computed, checked, and frozen; a second calculation could disagree with them.

**C. Mustang or another Java tool.** A second runtime that the Go server on Vercel does not have.

## Decision

**Option A.**

### X1. `internal/cii` is a pure function from plain data to bytes

`Write(profile, document)` prints stored amounts and never calculates or rounds. The same document gives the same bytes, so the content-hash keys of [ADR 0017](0017-pdf-rendering-and-storage.md) still work. XRechnung 3.0 and the plain EN 16931 profile share one mapping; they differ in one field, the profile's name.

Syntax: CII, because the ZUGFeRD file needs CII anyway. XRechnung accepts UBL and CII alike.

### X2. Document types

| Document | Code | |
|---|---|---|
| Invoice | 380 | |
| Credit note, also the one a void creates | 381 | Amounts stay positive. Names the credited invoice |
| Corrected invoice | 384 | Restates everything. Names the replaced invoice |

The BMF has not settled the codes. 384 for a full replacement follows KoSIT's own example.

### X3. Where the fields come from

| Field | Value |
|---|---|
| Seller's electronic address (BT-34) | The seller's contact email |
| Buyer's electronic address (BT-49) | The customer's `email`, which the contract already describes as where invoices go. It is now copied to `invoice_parties` at issue |
| Business process (BT-23) | The default of the specification |
| Seller identifier (BT-29) | The tax number again, only when the seller has no VAT ID |
| Payment (BG-16) | SEPA transfer to the seller's IBAN. On a credit note, "not defined" and no account: the money goes to the buyer, whose account the platform does not know |

**Rejected:** new fields for the two electronic addresses. Nobody has asked for an address other than email, such as a Peppol ID.

### X4. Who needs an E-Rechnung

A document needs an XRechnung when seller and buyer are both established in Germany and the buyer is a business. That is the case in which § 14 Abs. 2 UStG demands an E-Rechnung ([source](../domain/germany-e-invoicing.md)). `established_in_de` decides for the customer; when it is not set, the country does.

- **Needed and incomplete:** `409 invoice_incomplete`, before a number is taken. `errors` lists every field at once, together with what § 14 UStG asks for.
- **Not needed** (private customers, customers abroad)**:** issued as before. The XRechnung is made when the data happens to be complete.
- **`GET /files` tells which.** `statuses` lists an `xrechnung` only when there will be one.

**Rejected:**

- *Refusing every German document without the fields.* A private customer without an email address could no longer get an invoice.
- *A setting to turn the check off.* Until the end of 2026 or 2027 a business may still send a PDF, but the platform exists to issue E-Rechnungen, and each document issued without one stays without one.
- *Issuing with a warning.* The client would learn too late that the document has no valid XML.

**A tenant that has not filled in the fields** gets the `409` on its first domestic B2B invoice after the deployment. One `PUT /v1/seller-profile` (contact name, phone, email, IBAN) and the customer's `email` fix it, and the same request then succeeds.

The exemption for invoices up to €250 is not used: a small E-Rechnung is allowed, and one rule is simpler.

### X5. What is checked is what is written

`worker.Document.CII()` is the only mapping from the rows to the writer's input. The check at issue runs `cii.Check` on its result, and the drain runs `cii.Write` on it.

`cii.Check` covers the rules that a tenant's data can break. Its test cases are also sample files, so KoSIT confirms that each refused case is really invalid. It is stricter than the validator in two places, where KoSIT only warns: IBAN check digits, because nobody can pay to a wrong one, and unit codes, because no receiver could read them.

### X6. A void is never refused

Its credit note repeats the parties of the original, which cannot be completed any more. It gets an XRechnung when the original's data allow one, and otherwise only a PDF.

### X7. One queue per kind of file

`write_xrechnung` next to `render_pdf`, each with its own attempts and status. A PDF that cannot be rendered does not hold up the XML, or the other way round. The drain does the XML first: it takes milliseconds. A drain still ends within the same time as before.

**Rejected:** one message that makes both files. One failure would repeat, and finally give up, both.

### X8. A German PDF is a ZUGFeRD file, and its kind stays `pdf`

This is the second half of slice 3. The worker attaches the XML in the plain EN 16931 profile when `cii.Check` accepts it for that profile. That needs far less than XRechnung, so nearly every German PDF has it.

- **Kind `pdf`,** because it is one file, and clients that ask for `pdf` keep getting the document to read. A second entry `zugferd` would be the same invoice twice.
- **Page and XML come from the same rows.** A test reads the XML back from the PDF and looks for each of its values on the page. It found one gap: the page left out the supply period when a supply date was given too.
- **Two files, one invoice.** Both state the same number and content. A PDF that states other data than its XML could count as a second invoice, and sending the same file twice is harmless ([BMF-2024 Rn. 32, 39](../domain/germany-e-invoicing.md)). For one invoice in two formats we found no source, so a client should send its customer one of the two.

### X9. Each file records what its generator was checked with

`invoice_files.generator_checked_with`, in the API under the same name: for example `KoSIT validator 1.6.3, XRechnung configuration 2026-08-31`. With the file's `sha256`, that is the validation record.

It is a statement about the program, and the contract says so: these validators check sample files in CI, not this file. A test compares the recorded versions with the ones that CI downloads.

**Rejected:** a file of kind `validation_report`. It would look like a report on this invoice.

### X10. The validator decides in CI

`scripts/validate-xml.sh` gives KoSIT 17 files that it must accept and 26 that it must reject. Each broken file is named after the rule that has to reject it, so a rejection for another reason fails too. Three of the good files, and three of the ZUGFeRD samples, are made by the drain's own code. The validators and versions are those of ADR 0021.

Code lists: the countries and units in `internal/cii/codes` are the values that the validator's configuration has.

## Acceptance criteria

1. KoSIT accepts a file of every document type in both profiles, and rejects each broken file by the expected rule.
2. Every value of a document is in the element the standard gives it. Absent values leave no element.
3. A domestic B2B document that lacks what an XRechnung needs is not issued. All missing fields are listed at once. No number is used, and issuing works once they are there.
4. Values that are there but wrong are refused at their field: IBAN, VAT ID prefix, country, unit code, Skonto syntax, a line's period.
5. Private customers and customers abroad need nothing new, and get an XRechnung when the data is complete.
6. A void is never refused for a missing field.
7. Japan is unchanged.
8. The drain writes the XML once per document, under its content hash. A credit note and a corrected invoice name the earlier invoice.
9. Neither kind of file holds up the other. A failed XRechnung can be queued again.
10. The page of a German PDF and the XML inside show the same values. A document that the plain profile cannot express has a PDF without XML.
11. Each file lists the checks of its generator, with the versions that CI runs.
12. The buyer's email address is the one at the time of issue.

## Consequences

**Positive**

- A domestic B2B invoice either has a valid XRechnung or is not issued.
- No new dependency or service.
- Slice 3 is complete: German documents have both formats.

**Negative, and how we handle it**

- **The migration must be pushed before the code is deployed.** It only adds, so the running version keeps working with it.
- **Tenants with incomplete profiles must act** (X4). The message names each field.
- **Older documents get no XRechnung.** They have no buyer email, and cannot change. A PDF that is made again from now on carries the XML.
- **A document between the migration and the deployment** is issued by the old version and has only a PDF.
- **A valid file is not a true one.** The validator checks form and sums, not whether the VAT ID exists.
- **A new validator configuration** can reject what passes today. KoSIT releases one about twice a year; updating the pin shows it in CI first.

**How it was checked**

- **Tests.** The writer and the check: `internal/cii`. The mapping from rows, and the PDF against its XML: `internal/worker/worker_test.go`. Issue, void, the drain, and `GET /files` over HTTP: `xrechnung_test.go`, `issue_test.go`, and `files_test.go` in `internal/httpserver`.
- **Validators, in CI and locally.** `scripts/validate-xml.sh` runs KoSIT on files that must pass and on files that must fail, each by a named rule. `scripts/validate-pdfs.sh` runs veraPDF, Mustang, and KoSIT on the PDFs. The samples include an invoice, a credit note, and a corrected invoice made by the drain's own code from rows.
- **Mutation check.** 87 deliberate faults in the writer, the check, the mapping, issuing, and the queues. Seven were only caught after a test was added or made stricter: a base quantity of 1, a period with one end, a line period in the plain EN 16931 profile (two faults), a Japanese period on the page, a field reported twice, and a Japanese document with complete data. One showed a condition that could never matter, which was removed. The existing tests caught the others.

## Follow-ups

- **XRechnung 4.0** is on the roadmap's list of things not planned.
- **Hamza:** the demo tenant in production needs its contact data, an IBAN, and customer emails before it can issue again to a business.
