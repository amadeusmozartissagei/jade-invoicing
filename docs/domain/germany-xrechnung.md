# Germany: the XRechnung file

Sources checked on 2026-12-26. This is an engineering summary, not tax advice. What an E-Rechnung means for VAT is in [germany-e-invoicing.md](germany-e-invoicing.md), and how the totals are computed in [germany-en16931-calculation.md](germany-en16931-calculation.md). This note covers what a file needs before the official validator accepts it.

## Versions

- **XRechnung 3.0.2** is in force. 3.0 stays valid until at least 31 July 2027. [XR-VERSIONS]
- The validator is KoSIT's, version 1.6.3, with the configuration of 2026-08-31. That configuration holds the CEN rules 1.3.16 and the XRechnung rules 2.6.0. [KOSIT-CONF]
- XRechnung has two XML syntaxes, UBL and UN/CEFACT CII. A ZUGFeRD file always carries CII.

## Document types

| Code (BT-3) | Meaning in XRechnung | Reference to an earlier invoice (BG-3) |
|---|---|---|
| 380 | Invoice | |
| 381 | Commercial credit note | Not required |
| 384 | Correction of an invoice | Required |
| 389 | Self-billing (Gutschrift, § 14 Abs. 2 UStG) | |

[XR-3.0.2 § 13.1] BG-3 "is to be used when a preceding invoice is corrected". [XR-3.0.2, BG-3]

**Amounts in a 381 are positive.** The type says that the document gives money back; the sign does not say it again.

- The federal invoicing portal: with 381 the amount "should not carry an additional negative sign". [BUND-FAQ]
- Peppol: "The function of crediting or debiting is controlled merely by the business document type (e.g. 380 or 381) while the representation of the amount, including its sign, is not affected." [PEPPOL-BIS § 5.6.1]

**A 384 may restate the whole invoice.** This platform's corrected invoice replaces the original and repeats every line.

- KoSIT's own test suite has a 384 that does so, with positive amounts and a payment account. [KOSIT-TS]
- The federal portal describes 384 more narrowly, for a correction or cancellation that is settled as a credit. [BUND-FAQ]
- The BMF leaves the codes open for now. It lists the replacing correction as one kind, and accepts any practical method with a suitable type as long as the final data are clear. [BMF-2026 Rn. 20, 21]

So the codes are a sound choice, not a settled one.

## What the file needs beyond § 14 UStG

A file that breaks one of these rules is rejected.

| Field | Business term | Rule |
|---|---|---|
| Buyer reference; `-` is enough in B2B [BMF-FAQ Q6] | BT-10 | BR-DE-15 |
| Business process. `urn:fdc:peppol.eu:2017:poacc:billing:01:1.0` when the buyer asks for nothing else [XR-3.0.2 § 11.27] | BT-23 | PEPPOL-EN16931-R001 |
| Seller's contact person, phone, and email | BT-41 to BT-43 | BR-DE-2, BR-DE-5 to 7 |
| Seller's electronic address, for answers to the invoice | BT-34 | PEPPOL-EN16931-R020 |
| Buyer's electronic address, to which the invoice goes | BT-49 | PEPPOL-EN16931-R010 |
| City and post code of both | BT-37, 38, 52, 53 | BR-DE-3, 4, 8, 9 |
| Payment instructions. With a credit transfer, the account | BG-16, BT-84 | BR-DE-1, BR-DE-23-a |
| Seller identifier, legal registration, or VAT ID | BT-29, 30, 31 | BR-CO-26 |
| VAT IDs start with an ISO country code, or `EL` for Greece | BT-31, 48 | BR-CO-09 |
| Country codes of ISO 3166-1 | BT-40, 55 | BR-CL-14 |
| A line's period lies within the invoice's | BG-26 | PEPPOL-EN16931-R110, R111 |
| No empty elements | | PEPPOL-EN16931-R008 |

- **The Peppol rules apply outside Peppol too.** KoSIT ships them inside its XRechnung rules, as errors. [XR-SCH]
- **An electronic address can be an email address**, with the scheme `EM`. [XR-SCH], [KOSIT-TS]
- **Only warnings:** a unit code outside UN/ECE Recommendations 20 and 21 (BR-CL-23), and a wrong IBAN checksum (BR-DE-19). [XR-SCH]

**A seller with only a tax number (BT-32).** BR-CO-26 does not count the tax number as an identifier. The federal FAQ answers this error with "fill in BT-31, BT-32, or BT-63", which does not clear it for such a seller. [BUND-FAQ] The validator accepts a file that repeats the tax number as BT-29 (checked in CI). The specification says that BT-29 is usually a number that the buyer gives the seller. [XR-3.0.2, BT-29] No source read recommends a value for this case.

## Skonto

Payment terms (BT-20) are free text, but a line that starts with `#` is a Skonto term that software reads: `#SKONTO#TAGE=14#PROZENT=2.00#`, with an optional `BASISBETRAG=100.00#` at the end. Capital letters, two decimals, and a line break after the last one. Any other line that starts with `#` is rejected. [XR-3.0.2, BR-DE-18]

## Gaps

- **ZRE and OZG-RE, the federal portals, were not tried.** They may ask for more than the validator, such as a Leitweg-ID as buyer reference. The platform does not send files anywhere.
- **One invoice sent in two formats,** as an XRechnung and as a ZUGFeRD file with the same number and content: no source read covers it. [BMF-2024 Rn. 39] is about the same file sent twice.
- **BT-29 for a seller without a VAT ID** has no official recommendation that we found.

## Sources

- **[XR-3.0.2]** KoSIT, *Spezifikation XRechnung*, version 3.0.2, 20 June 2024: https://xeinkauf.de/app/uploads/2024/07/XRechnung-v3.0.2.pdf
  - SHA-256: `2e10f3330e79bcd34a4084f2cb3e40e5011403f5df02eb6ecbfb9a5a70658220`
- **[XR-VERSIONS]** KoSIT, *Versionen und Bundles*: https://xeinkauf.de/xrechnung/versionen-und-bundles/
- **[KOSIT-CONF]** KoSIT, validator configuration for XRechnung, release v2026-08-31: https://github.com/itplr-kosit/validator-configuration-xrechnung/releases/tag/v2026-08-31
- **[XR-SCH]** KoSIT, *XRechnung Schematron* 2.6.0, `src/validation/schematron/cii/XRechnung-CII-validation.sch` and `common.sch`: https://github.com/itplr-kosit/xrechnung-schematron
- **[KOSIT-TS]** KoSIT, *XRechnung test suite*, release v2026-08-31, `src/test/business-cases/standard/01.18a-INVOICE_uncefact.xml` for the 384: https://github.com/itplr-kosit/xrechnung-testsuite/tree/v2026-08-31
- **[PEPPOL-BIS]** OpenPeppol, *Peppol BIS Billing 3.0*: https://docs.peppol.eu/poacc/billing/3.0/bis/
- **[BUND-FAQ]** Federal e-invoicing portal, *Häufig gestellte Fragen*: https://e-rechnung-bund.de/faq/ (a web page without a version)
  - SHA-256 of the copy read: `0635e6a493b1cfa8fdd97f6109ca0ef83bd6c19093cf18f7a96e261992045767`
- **[BMF-2024]**, **[BMF-2026]**, **[BMF-FAQ]**: see [germany-e-invoicing.md](germany-e-invoicing.md#sources)
