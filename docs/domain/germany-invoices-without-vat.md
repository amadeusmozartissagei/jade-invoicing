# Germany: invoices without VAT

Sources checked on 2026-12-26. This is an engineering summary, not tax advice. It covers the two cases that the platform supports: the buyer owes the VAT (reverse charge), and the seller is a small business. What every invoice needs is in [germany-e-invoicing.md](germany-e-invoicing.md).

## Reverse charge between businesses in Germany (§ 13b UStG)

For some supplies the buyer owes the VAT, not the seller.

- **Which supplies.** § 13b Abs. 2 has a closed list. Those that a seller established in Germany can make to another German business include: construction work (Nr. 4), scrap and waste of Anlage 3 (Nr. 7), cleaning of buildings (Nr. 8), gold (Nr. 9), mobile phones, tablets, game consoles, and chips from €5,000 per transaction (Nr. 10), metals of Anlage 4 from €5,000 (Nr. 11), and telecommunications services (Nr. 12). [UStG-13b Abs. 2]
- **Which buyers.** A business, in some cases also another legal person. For construction and cleaning, the buyer must itself provide such services on a lasting basis. For telecommunications, its main activity with such services must be to provide them. [UStG-13b Abs. 5]
- **Only taxable supplies.** The list covers "steuerpflichtige Umsätze", so a small business, whose supplies are exempt, does not shift VAT to the buyer. [UStG-13b Abs. 2]

**On the invoice:** [UStG-14a Abs. 5]

- The words **"Steuerschuldnerschaft des Leistungsempfängers"** are required.
- The rule about stating the tax separately (§ 14 Abs. 4 Satz 1 Nr. 8) does not apply. An amount of VAT that is stated without being owed is owed because it is stated. [UStG-14c]
- Everything else that § 14 Abs. 4 asks for stays. The simplified rules for small-amount invoices do not apply. [UStDV-33]
- Such an invoice between domestic businesses must be an E-Rechnung. [BMF-2025 Rn. 17]

**Across a border, other rules apply:**

- A German seller whose supply is taxed in another member state writes the same words, but both VAT IDs are required, and for services there is a deadline: the 15th of the following month. [UStG-14a Abs. 1]
- A seller established abroad follows the invoice rules of its own country. [UStG-14 Abs. 7]

## Small businesses (§ 19 UStG, since 2025)

- **Who.** A business established in Germany whose turnover was at most €25,000 in the previous calendar year and has not passed €100,000 in the current one. [UStG-19 Abs. 1]
- **What it means.** Since 1 January 2025 its supplies in Germany are exempt ("steuerfrei"). Before, the tax was only not collected. [UStG-19 Abs. 1], [BMF-KU Rn. 3]
- **It can be waived**, for at least five calendar years. [UStG-19 Abs. 3]
- **The status can end in the middle of a year.** The supply whose payment passes €100,000 is already taxed in full. [BMF-KU, UStAE 19.7 Abs. 1]
- **The supply decides, not the invoice.** A supply made before the change is exempt even when it is paid later, unless the limit of the current year was passed. A supply made before a change in the other direction stays taxed. [BMF-KU, UStAE 19.7 Abs. 1 and 5]
- **Later changes of the price follow the original supply:** a refund for an exempt supply is exempt, also after the seller has become a taxed business, and the other way round. [BMF-KU, UStAE 19.7 Abs. 3 and 8] In general, a change of the price corrects the tax of the supply it belongs to, also under § 13b. [UStG-17 Abs. 1]

**On the invoice**, at least: [UStDV-34a]

1. full name and address of both parties
2. the seller's tax number, VAT ID, or small-business ID (Kleinunternehmer-Identifikationsnummer)
3. the date of issue
4. the quantity and kind of the goods, or the scope and kind of the service
5. the price **in one sum**, with a note that the exemption for small businesses applies. Plain words are enough if they are clear, such as "steuerfreier Kleinunternehmer". [BMF-KU, UStAE 14.7a Abs. 1]
6. "Gutschrift" when the buyer issues the invoice

- **No VAT may be stated.** A small business that states VAT owes it, unless the buyer is a consumer and the supply was really made. [BMF-KU Rn. 5, UStAE 14c.1 Abs. 2]
- **An E-Rechnung is never required.** The invoice may always be a sonstige Rechnung. [UStDV-34a Satz 4] An E-Rechnung is possible when the buyer agrees, in any form. [BMF-KU, UStAE 14.7a Abs. 3]

## In the XML

One VAT breakdown per category, with the rate 0, the tax 0, and the reason for it. [KOSIT-CONF]

| | Reverse charge | Small business |
|---|---|---|
| Category (BT-118, BT-151) | `AE` | `E` |
| Reason in words (BT-120) | "Steuerschuldnerschaft des Leistungsempfängers" [KOSIT-FERD-2025] | Free text that names the exemption |
| Reason as a code (BT-121) | `VATEX-EU-AE` | None. The VATEX list has no code for the German rule, only one for the French one (`VATEX-FR-FRANCHISE`) |
| Seller | Tax number or VAT ID (BR-AE-02) | Tax number or VAT ID (BR-E-02) |
| Buyer | VAT ID or legal registration ID (BR-AE-02) | |
| Rate, tax | BR-AE-05, BR-AE-09 | BR-E-05, BR-E-09 |
| A reason is required | BR-AE-10 | BR-E-10 |

## Design implications

- **Whether a supply is on the § 13b list is the seller's statement.** The platform sees a name and a price. It checks who the parties are, not what is sold.
- **The status of a small business belongs to the seller and to a time,** not to a line. It is declared with dates and looked up by the date of supply (ADR 0024).
- **A credit note has the categories of the invoice it credits.**
- **A document of a small business does not need to become an XRechnung.**

## Gaps

- **A buyer abroad under § 13b.** § 13b does not ask where the buyer is established, so a German company that builds in Germany for an Austrian builder can owe this invoice too. The platform refuses the case, because it cannot tell it from a supply taxed in the other country.
- **Supplies of a small business abroad** (§ 19a UStG and the rules of the other country) are not checked.
- **Turnover.** Nothing here adds up the seller's turnover against the limits. Other income and other tools would be missing.
- **The current UStAE** was read as amended by [BMF-KU]. Whether a later letter changed these sections was not checked.

## Sources

- **[UStG-13b]** § 13b UStG: https://www.gesetze-im-internet.de/ustg_1980/__13b.html
- **[UStG-14]** § 14 UStG: https://www.gesetze-im-internet.de/ustg_1980/__14.html
- **[UStG-14a]** § 14a UStG: https://www.gesetze-im-internet.de/ustg_1980/__14a.html
- **[UStG-14c]** § 14c UStG: https://www.gesetze-im-internet.de/ustg_1980/__14c.html
- **[UStG-17]** § 17 UStG: https://www.gesetze-im-internet.de/ustg_1980/__17.html
- **[UStG-19]** § 19 UStG: https://www.gesetze-im-internet.de/ustg_1980/__19.html
- **[UStDV-33]** § 33 UStDV: https://www.gesetze-im-internet.de/ustdv_1980/__33.html
- **[UStDV-34a]** § 34a UStDV: https://www.gesetze-im-internet.de/ustdv_1980/__34a.html
- **[BMF-KU]** BMF-Schreiben vom 18. März 2025, *Sonderregelung für Kleinunternehmer; Neufassung des § 19 UStG und Neueinführung des § 19a UStG durch das Jahressteuergesetz 2024*, GZ III C 3 - S 7360/00027/044/105, DOK COO.7005.100.2.11558647, 21 pages. Cited by margin number and by the UStAE sections that it writes.
  - Copy read: hosted by the diocese of Trier, https://www.bistum-trier.de/export/sites/portal/unser-bistum/.galleries/dokumente/2025-03-18-sonderregelung-kleinunternehmer.pdf. The ministry's own page answered with an error on 2026-12-26.
  - SHA-256 of the copy: `627921c9261891e4727bc07a7c5d24df6ebff2e1793ad1aa7019445f1dc5607d`
- **[KOSIT-CONF]** See [germany-xrechnung.md](germany-xrechnung.md#sources). The rules are in `EN16931-CII-validation.xsl`, the codes in its VATEX list.
- **[KOSIT-FERD-2025]** See [germany-en16931-mapping.md](germany-en16931-mapping.md#sources).
- **[BMF-2025]** See [germany-e-invoicing.md](germany-e-invoicing.md#sources).
