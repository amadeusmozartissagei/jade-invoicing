# Germany: the ZUGFeRD file

Sources checked on 2026-12-26. This is an engineering summary, not tax advice. What a ZUGFeRD invoice means for VAT is in [germany-e-invoicing.md](germany-e-invoicing.md); this note covers how the file is built.

ZUGFeRD (called Factur-X in France; the two are technically identical) is a PDF/A-3 that carries the invoice as CII XML. [FERD-2.6]

## Version

- **ZUGFeRD 2.6 = Factur-X 1.10** is the current release. FeRD's page dates it 2 December 2026; the release data inside its validation rules say 8 December 2026. It is **valid from 4 January 2027** and backward compatible. [FERD-2.6], [FX-SCH]
- It is based on UN/CEFACT CII D25A-1, backward compatible to D16B. [FERD-2.6]
- Another version is planned for spring 2027, to match EN 16931-1:2026. [FERD-NEWS]

## Rules for the file

Section numbers are those of the specification 1.07.2 (ZUGFeRD 2.3.2). The last column says what changed up to 2.6, from the second-hand source [KALTBLUT]; see "Gaps".

| Rule | 1.07.2 | Up to 2.6 |
|---|---|---|
| The file is PDF/A-3; the level (a, b, u) does not matter | § 6 | Same |
| The XML is named `factur-x.xml` (`xrechnung.xml` only for the XRECHNUNG profile) | § 6.2 | Same |
| MIME type `text/xml` | § 6.2 | `application/xml` is allowed too |
| The embedded file should have `Params` with a `ModDate` | § 6.2 | Same |
| It is listed in the `Names` tree and in the `AF` array of the document catalog, so it belongs to the whole document | § 6.2, § 6.2.1 | Same |
| In Germany, `AFRelationship` **must be `Alternative`** for the profiles BASIC, EN 16931, EXTENDED, and XRECHNUNG | § 6.2.2 | Same; a breach is now fatal (BR-HYBRID-11) |
| The XMP metadata has the four `fx` properties below and describes them in a PDF/A extension schema | § 6.3.1 | Same |
| The profile in the metadata should match the XML's | BR-HYBRID-15 | Same |

`Alternative` means that both parts show the same invoice ("identisches Mehrstück"). [FX-1.07.2 § 6.2.2]

## The metadata block

Namespace `urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#` (the `#` belongs to it), prefix `fx`. [FX-1.07.2 § 6.3.1]

| Property | Value for this platform |
|---|---|
| `fx:DocumentType` | `INVOICE`, always |
| `fx:DocumentFileName` | `factur-x.xml`, the same as the attachment's name |
| `fx:Version` | `1.0`. This is the version of the metadata convention, not of ZUGFeRD |
| `fx:ConformanceLevel` | `EN 16931` |

PDF/A allows properties of one's own only with a description in the same file. The text of that description comes from [FX-XMP].

## Gaps

- **The 2.6 specification itself was not read.** FeRD and FNFE send the package only after a form with name and e-mail address, which the agent did not fill in. The rules above come from the full text of 1.07.2 and from [KALTBLUT], an open-source project's section-by-section notes on 2.6. The 2.6 validation rules for the XML are the official ones and were run (ADR 0021).
- **Mustang does not check `AFRelationship`**, so no validator in CI proves that rule. `internal/zugferd` and its tests do.

## Sources

- **[FERD-2.6]** FeRD, *ZUGFeRD 2.6*: https://www.ferd-net.de/publikationen-produkte/publikationen/detailseite/zugferd-26-english, listed with its date on https://www.ferd-net.de/standards/zugferd
- **[FERD-NEWS]** FeRD, *ZUGFeRD 2.6: Neues Release bringt die E-Rechnung weiter voran*: https://www.ferd-net.de/aktuelles-veranstaltungen/aktuelles/news/zugferd-26-neues-release-bringt-die-e-rechnung-weiter-voran
- **[FX-1.07.2]** FNFE-MPE and FeRD, *Factur-X Version 1.07.2 (ZUGFeRD v. 2.3.2)*, German edition, 15 November 2024.
  - Copy read, hosted by a third party: https://easyfirma.net/wp-content/uploads/2024/12/1.-FACTUR-X-1.07.2-DE.pdf
  - SHA-256: `3b5b67352886a6d73bffc879d948bd1db13fd1196b8d698987d0c929e556d07a`
- **[FX-SCH]** Factur-X 1.10.0, Schematron for the EN 16931 profile, as shipped in Mustang 2.27.0 (`schematron/ZF_260/FACTUR-X_EN16931.sch`): https://github.com/ZUGFeRD/mustangproject/tree/core-2.27.0/validator/src/main/resources/schematron/ZF_260
- **[FX-XMP]** PDFlib GmbH, *Sample FACTUR-X XMP with the required PDF/A extension schema description*, copy in atgp/factur-x at commit `0e81564`: https://github.com/atgp/factur-x/blob/0e815649792dafe9cc0c2b1bc2d1032a33376ef5/xmp/Factur-X_extension_schema.xmp
  - SHA-256: `049ffcacca8519b914eebf12e8a6f9d94749c12c31e94e2f931627fae5f85f4a`
- **[KALTBLUT]** Second-hand: phax/kaltblut, *ZUGFeRD 2.6 / Factur-X 1.10, PDF technical requirements*, commit `6a5a6f0`: https://github.com/phax/kaltblut/blob/6a5a6f0be571e1d48e54e686ac5b99dedfb7668c/docs/2.6.md
