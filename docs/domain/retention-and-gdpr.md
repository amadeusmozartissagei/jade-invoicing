# Invoice retention versus the right to erasure

Sources checked on 2026-12-26. This is an engineering summary, not legal advice. What the software does with it is in [ADR 0026](../adr/0026-erasure-and-export.md).

## The conflict

An invoice holds personal data: the name and address of a private customer, a sole proprietor, or a contact person. A person can ask for their data to be erased. Tax law, however, requires invoices to be kept for years:

| Jurisdiction | What must be kept | Period | Starts | Can last longer |
|---|---|---|---|---|
| Germany | Invoices, also copies of the issued ones [UStG-14b] | 8 years | End of the calendar year of issue | Yes: "§ 147 Abs. 3 der Abgabenordnung bleibt unberührt" |
| Germany | Accounting vouchers [AO-147] | 8 years | End of the calendar year of the voucher | Yes: the period does not end "soweit und solange die Unterlagen für Steuern von Bedeutung sind, für welche die Festsetzungsfrist noch nicht abgelaufen ist" |
| Japan | Issuer's copies of qualified invoices [NTA-QA-79] | 7 years | The day after two months have passed since the end of the taxable period of issue | See the next row |
| Japan | Books and documents of a company [NTA-5930] | 7 years | The day after the deadline of the tax return | Yes: 10 years for a business year with a loss (9 years if it began before 2018-04-01) |

More on each: [germany-e-invoicing.md](germany-e-invoicing.md), [japan-qualified-invoice.md](japan-qualified-invoice.md).

So a date that the software computes at issue is the **earliest** end. Only the tenant knows whether a tax assessment is open or a year had a loss.

## European Union: GDPR

All articles are from [GDPR].

**Who decides.** The controller "determines the purposes and means of the processing" (Art. 4(7)); a processor "processes personal data on behalf of the controller" (Art. 4(8)). The tenant decides whom it invoices and why, so it is most likely the controller for its customers' data, and the platform its processor. The processor "assists the controller" with requests of data subjects (Art. 28(3)(e)) and at the end of the service deletes or returns the data, as the controller chooses (Art. 28(3)(g)). So the platform gives the tenant tools, and never answers a data subject itself.

**Erasure.**

- Data must be erased when it is no longer necessary for its purpose (Art. 17(1)(a)), and kept in a form that identifies people no longer than necessary (Art. 5(1)(e)). The second rule needs no request, so it also covers documents whose retention period is over.
- The right does not apply as far as the processing is necessary "for compliance with a legal obligation which requires processing by Union or Member State law to which the controller is subject" (Art. 17(3)(b)), or for legal claims (Art. 17(3)(e)).
- Art. 17(3)(b) names Union and member state law only. **A Japanese retention duty is not covered by it.** A Japanese tenant whose customer is protected by the GDPR has to judge that case itself.
- The controller tells everyone who received the data about the erasure, unless this is impossible or takes disproportionate effort (Art. 19).

**Restriction.** It is "the marking of stored personal data with the aim of limiting their processing in the future" (Art. 4(3)). Restricted data may, apart from being stored, be processed only with consent, for legal claims, to protect another person, or for an important public interest (Art. 18(2)). Recital 67 names ways to do it, such as making the data unavailable to users, and asks that the restriction be "clearly indicated in the system". Art. 17(3)(b) does not demand restriction for data that is kept because of tax law. It follows from the purpose: what is kept for the tax office is not there for anything else (Art. 5(1)(b) and (c)).

**Access and portability.**

- A person gets a copy of their data, on an electronic request "in a commonly used electronic form" (Art. 15(3)), with information such as how long it will be stored (Art. 15(1)(d)). The copy must not harm the rights of others (Art. 15(4)).
- Data that the person provided, and that is processed because of consent or a contract, must be available "in a structured, commonly used and machine-readable format" (Art. 20(1)).
- The purposes, the recipients, and the person's other rights (rest of Art. 15(1)) are things that the tenant knows and the platform does not.

## Japan: APPI

The Act on the Protection of Personal Information, in the version in force since 2026-11-02 [APPI]:

- A business must try to erase personal data without delay when it no longer needs it (Art. 22).
- A person can ask for disclosure, also as an electronic record (Art. 33).
- A person can ask a business to stop using data or to erase it when it is no longer needed (Art. 35(5)). When that is difficult, the business may instead take a measure that protects the person's rights and interests (Art. 35(6)). It tells the person what it did (Art. 35(7)).
- The guidelines of the regulator name a retention duty as an example of such a measure: a business may promise to erase the data at the end of the period, instead of erasing it at once [PPC-GL 3-8-5, example 3]: 「他の法令の規定により保存が義務付けられている保有個人データを遅滞なく消去する代わりに、当該法令の規定による保存期間の終了後に消去することを約束する場合」

So both laws lead to the same design: erase what is not needed now, keep what tax law asks for, and erase that when the period ends.

## What the software must do

1. **Split by legal basis.** Issued documents, their files, and their payments stay. The customer record, drafts, and copies of answers go.
2. **Mark what stays** as restricted, and keep it out of normal lists.
3. **Compute the earliest end for each document**, and show it.
4. **Never delete a document by itself.** List those whose date has passed, and let the tenant decide.
5. **Prove the erasure without the data:** the audit log has who, when, and how many, and no values.
6. **Export** everything about one customer in a machine-readable form.

A kept invoice cannot be pseudonymised, because it must stay complete and unchanged.

## What the tenant must decide

- Whether a request is valid, and who is asking.
- What to do when a claim is still open. An unpaid invoice is kept either way.
- Whether a duty to keep a document is left when its date has passed.
- Whether an export shows data of other people, and what else the answer to the person needs.
- Whether others received the data and must be told.

## Sources

- **[GDPR]** Regulation (EU) 2016/679: https://eur-lex.europa.eu/eli/reg/2016/679/oj/eng. Read from the Publications Office, http://publications.europa.eu/resource/celex/32016R0679 (SHA-256 `962539af03738bf552319ff4ce42d69e5f95a576307c4dfed7bf87e81b646b9d`).
- **[UStG-14b]** § 14b Umsatzsteuergesetz: https://www.gesetze-im-internet.de/ustg_1980/__14b.html
- **[AO-147]** § 147 Abgabenordnung, Abs. 3: https://www.gesetze-im-internet.de/ao_1977/__147.html
- **[NTA-QA-79]** National Tax Agency, Q&A on the invoice system, question 79: https://www.nta.go.jp/taxes/shiraberu/zeimokubetsu/shohi/keigenzeiritsu/pdf/qa/79.pdf (SHA-256 `0f35faa7227268a5e12fa53442ff88504eda2e235cbd4780a85d8525334c73c7`). The text of this PDF could not be extracted; the period was checked against a search excerpt of it and [japan-qualified-invoice.md](japan-qualified-invoice.md).
- **[NTA-5930]** National Tax Agency, Tax Answer No. 5930: https://www.nta.go.jp/taxes/shiraberu/taxanswer/hojin/5930.htm (SHA-256 `c78301ebdc1434e0f799805e80a33d803977477dbb7beb04018b699bf4e49d37`)
- **[APPI]** 個人情報の保護に関する法律: https://laws.e-gov.go.jp/law/415AC0000000057
- **[PPC-GL]** Personal Information Protection Commission, guidelines on the APPI, general rules (通則編): https://www.ppc.go.jp/personalinfo/legal/guidelines_tsusoku/ (SHA-256 `0738b6b78594af73870f0b6ee70ab0c997d836f334606753d06056313df3b5b9`)
