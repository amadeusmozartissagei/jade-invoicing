# Domain notes

Rules the platform must follow, each with a primary source. These are engineering summaries, not tax or legal advice. Check the sources again before relying on a detail, because rules and versions change.

| Note | Covers | Last checked |
|---|---|---|
| [japan-qualified-invoice.md](japan-qualified-invoice.md) | Japan's Qualified Invoice System: registration numbers, required items, tax rates (with food at 1% from April 2027), rounding, return and corrected invoices, retention | 2026-12-26 |
| [germany-e-invoicing.md](germany-e-invoicing.md) | German B2B e-invoicing: E-Rechnung definition, transition timeline, XRechnung and ZUGFeRD, required items, retention | 2026-11-01 |
| [germany-invoices-without-vat.md](germany-invoices-without-vat.md) | Reverse charge between German businesses (§ 13b UStG) and small businesses (§ 19 UStG): who, what the invoice must say, and the XML | 2026-12-26 |
| [germany-xrechnung.md](germany-xrechnung.md) | What an XRechnung needs to be valid: document types, signs, required fields, Skonto | 2026-12-26 |
| [germany-zugferd.md](germany-zugferd.md) | How a ZUGFeRD file is built: attachment, metadata block, version 2.6 | 2026-12-26 |
| [germany-en16931-mapping.md](germany-en16931-mapping.md) | German mandatory invoice items mapped to EN 16931 business terms (KoSIT/FeRD table) | 2026-11-01 |
| [germany-en16931-calculation.md](germany-en16931-calculation.md) | EN 16931 calculation rules: totals, VAT breakdown, decimals, validator tolerance, XRechnung rules that shape the data model | 2026-11-01 |
| [retention-and-gdpr.md](retention-and-gdpr.md) | Invoice retention versus the right to erasure, in the GDPR and Japan's APPI; access and export | 2026-12-26 |

## Rules that shape the design most

1. **Issued invoices are immutable.** Both countries correct errors with a new document (corrected invoice, return invoice, credit note) that references the original.
2. **Japan rounds tax once per tax rate per invoice**, never per line.
3. **In Germany the structured XML is the invoice.** The PDF is a rendering of the same data, and the XML must be archived unchanged.
4. **German invoice numbers are sequential and unique**, so numbering needs a concurrency-safe counter.
5. **Both countries calculate tax once per rate on the per-rate total**, never per line, so one tax engine with per-jurisdiction rounding serves both.
6. **Retention is 7 years (Japan) or 8 years (Germany)** with different start dates, and it can last longer in both. A German retention duty overrides the GDPR right to erasure for the invoice itself; a Japanese one does not, because Art. 17(3)(b) covers EU and member state law only.

## Gaps to close

- The ZUGFeRD 2.6 specification, which FeRD sends only after a form with contact data (see [germany-zugferd.md](germany-zugferd.md#gaps)).
- A value for the seller identifier (BT-29) when the seller has no VAT ID, and one invoice sent in two formats (see [germany-xrechnung.md](germany-xrechnung.md#gaps)).
- Reverse charge with a buyer or a seller abroad, and supplies of small businesses abroad (see [germany-invoices-without-vat.md](germany-invoices-without-vat.md#gaps)).
- Whether KoSIT/FeRD publish a newer mapping table after the BMF letter of 15 Oct 2026. (The BMF FAQ, as of October 2026, has been read; see the German note.)
- Japanese corporate number check digit and the NTA registration lookup API.
- The current UStAE 14.3, 14.11, and 14c.1: the BMF handbook site blocked automated access, so the document-title notes rely on the 2023 edition. No title is legally required, so this does not block the PDF (see [germany-e-invoicing.md](germany-e-invoicing.md#document-titles-on-the-pdf)).
