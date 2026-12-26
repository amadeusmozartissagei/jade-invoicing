# 0024. Tax at 1% for food in Japan, reverse charge and small businesses in Germany

- **Status:** Accepted
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

Until now a line had one of four rates: 19% and 7% in Germany, 10% and 8% in Japan, all in VAT category `S`. Slice 6 of the [roadmap](../roadmap.md) adds three cases that change what an invoice has to say:

1. **Japan taxes food at 1%** from 1 April 2027 to 31 March 2029. Newspapers stay at 8% ([Japan note](../domain/japan-qualified-invoice.md#tax-rates)).
2. **German reverse charge.** For some supplies between businesses, such as construction work, the buyer owes the VAT (§ 13b UStG). The invoice states no tax and must say why.
3. **German small businesses.** Their supplies are exempt (§ 19 UStG). An invoice that states VAT anyway makes them owe it.

What the law and the validators ask for in 2 and 3 is in [germany-invoices-without-vat.md](../domain/germany-invoices-without-vat.md).

## Decisions

### T1. The 1% rate is a row next to 8%, and the seller says which applies

`app.tax_rates` gets `JP`, `S`, `1.00`, valid from 2027-04-01 to 2029-03-31. 8% stays without an end:

- Newspapers under a subscription keep 8%.
- Some food keeps it after 1 April 2027: subscriptions agreed before 2027 and paid before April, and mail orders under terms offered before 2027.
- All food returns to it on 1 April 2029.

The platform sees a name and a rate, not whether the item is food. It checks that the rate exists on that day. Whether the item is entitled to it is the seller's statement, as it already is for 8% and 10%.

**Rejected:** ending 8% on 31 March 2027 with a flag for newspapers. The transitional cases for food would need a second flag, and a client that forgets it could not invoice at all.

### T2. A Japanese period may use the rate of each of its days

The date of delivery decides the rate, and a monthly invoice may list deliveries from before and after the change (the NTA shows one from 16 March to 15 April 2027). So for a Japanese document with a supply period, a rate is accepted when it is valid on some day of the period.

The last day alone, which was the rule before, is enough in April 2027, because 8% goes on. It fails in April 2029: a closing period from 16 March to 15 April ends on a day without a 1% rate, and the March deliveries need it.

Germany keeps the last day. Its rates in the table have no end, and a source would have to say how a period that crosses a change is split.

This changes ADR 0015's rate check for Japanese periods.

### T3. One mark for one reduced rate, a mark with the rate when there are two

A qualified invoice must show which items are at a reduced rate. 8% and 1% are both reduced.

| Reduced rates on the document | Mark on the line | Note |
|---|---|---|
| One | `※` | `※は軽減税率対象` |
| Both | `※8%`, `※1%` | `※8%・※1%は軽減税率対象` |

The NTA accepts one mark for both rates, because the totals per rate are stated anyway. Two marks cost nothing and answer the reader's question on the line itself.

### T4. No VAT is a category, not a rate of zero

Lines have one of three categories, with the codes of EN 16931: `S` with a rate above 0, `AE` for reverse charge, and `E` for small businesses. `AE` and `E` always have the rate `0`, and the client has to write it.

- `S` with `0` is refused. So a client that forgets the rate, or sends 0 for "unknown", gets an error and never an invoice without VAT.
- `AE` or `E` with 19 is refused too, because one of the two is a mistake.
- The database, the calculation, and the table of rates each hold this rule. The contract describes it.

`Z`, `K`, `G`, and `O` do not exist. Supplies to other countries are not planned ([roadmap](../roadmap.md#not-planned)).

### T5. Reverse charge only between two businesses established in Germany

A document with an `AE` line is refused at issue when the seller or the buyer is not established in Germany, or the buyer is a private person. The test is the one that decides whether an E-Rechnung is needed (ADR 0020, X4).

- **Why refuse a buyer abroad:** the same words are used when a supply is taxed in the other country, and then other rules apply (both VAT IDs, a deadline). The platform cannot tell the two cases apart. An issued invoice cannot be changed, so a refusal is the safer mistake.
- **The buyer needs a VAT ID or a legal registration ID.** § 14a Abs. 5 UStG does not ask for it, but the XML rule BR-AE-02 does, and these documents must be an E-Rechnung.
- **Whether the supply is on the list of § 13b is the seller's statement.** The platform sees a name and a price.

**Rejected:** a warning instead of a refusal. The API has no warnings, and a client that ignores one would have sent a wrong invoice.

### T6. The small-business status belongs to the seller and has dates

The seller profile gets `small_business_from` and `small_business_until`, both inclusive. The status can end on any day, when the turnover passes €100,000, and a supply keeps the rules of its own day. So the status is looked up by the **supply date**, not by the date of the invoice.

On those days every line must be `E`. On every other day no line can be. This is checked when a draft is saved and again when it is issued, because the profile may have changed in between.

- **The client still writes `E` and `0` on each line.** If the platform changed `S` 19% to `E` by itself, the client would send one total to its own books and the invoice would show another.
- **A supply period with a change inside is refused.** Some of it is exempt and some is taxed, and one date cannot say how much. The seller issues one document per part.
- **The dates stay after the status has ended**, so work done before can still be invoiced.

**Rejected:**

- *A yes/no field.* In January, a seller that has just lost the status still invoices work from December. It would have to switch the field back and forth.
- *A separate setting in the API for each document.* The client would repeat the same statement on every invoice, and one mistake costs money.
- *A choice per line without a declaration.* One wrong line is VAT that the seller owes, or an exemption that nobody checked.

### T7. Which categories can be on one document

| Categories | Allowed | Why |
|---|---|---|
| `S` with `AE` | Yes | A craftsman can sell building work and tools on one invoice. Each category has its own breakdown, and the line says "§ 13b" |
| `E` with `S` or `AE` | No | The status covers everything the seller supplies on that day (T6). § 13b is only for taxable supplies |
| Anything but `S` in Japan | No | Exempt sales and exports are not supported there, and nobody has asked for them |

### T8. A credit note has the categories of the invoice it credits

A refund changes the tax of the supply it belongs to. So a German credit note can use the categories of the credited invoice and no others, and T5 and T6 are not checked again. Otherwise a seller could not void an exempt invoice after becoming a taxed business, or credit a customer who has moved abroad.

A corrected invoice restates the supply, so it is checked like an invoice. A wrong status is corrected that way: fix the profile, then issue the corrected invoice.

### T9. A small business does not need an XRechnung

§ 34a UStDV lets small businesses always send another kind of invoice. So the check at issue does not ask for what only an XRechnung needs. If the data happens to be complete, the file is made, and `GET /files` shows whether it has been.

Sending an E-Rechnung needs the buyer's consent, in any form. That is between the seller and the buyer. It holds for the PDF too, because every German PDF of the platform carries the XML.

The platform still requires a supply date, which § 34a does not ask for, because T6 needs it.

### T10. The words on the page and in the XML

| | Reverse charge | Small business |
|---|---|---|
| Reason (BT-120), and the note on the PDF | Steuerschuldnerschaft des Leistungsempfängers | Steuerbefreiung für Kleinunternehmer (§ 19 UStG) |
| Code (BT-121) | `VATEX-EU-AE` | None: the list has no code for this rule |
| On the line, in place of the rate | § 13b | steuerfrei |

- The first reason is the wording of the law. For the second, the law asks for a clear note and prescribes no words.
- A page without any VAT has no tax table, no net total, and no tax total. It shows one sum and the note. "0,00 EUR VAT" would be a statement of tax on an invoice that must not have one.
- The reasons are in one place, `cii.ExemptionReason`, and the PDF prints the same words.

## Consequences

**Positive**

- German sellers can invoice building work, and small businesses can use the platform.
- One table says which rates exist and when. "No VAT" is in it like any other rate.

**Negative, and how we handle it**

- **A buyer abroad under § 13b is refused**, although the law has that case (a German company that builds in Germany for an Austrian builder). It waits until somebody needs it.
- **The status has whole days.** The supply that passes €100,000 is taxed, and an earlier one on the same day is exempt. The seller has to choose which day the status ends and cannot invoice both from one profile.
- **The turnover is not watched.** The platform sees only the invoices that go through it, so it does not warn before €100,000.
- **A Japanese tenant can fill in the small-business dates.** They have no effect there, like other fields of the other country.
- **CI proves the generator, not each live file,** as in ADR 0021.

## How it was checked

- **Validators.** KoSIT accepts 32 XML files and rejects 33, each by the rule it was written for. New among them: reverse charge for all lines, for some lines, with a registration ID only, and as a credit note; a small business's invoice and credit note; and files that break BR-AE-02, 05, 09, 10 and BR-E-05, 09, 10. veraPDF, Mustang, and KoSIT accept the PDFs with reverse charge, with both categories, and of a small business.
- **Page and XML.** A test takes the XML out of each sample PDF and looks for its values on the page, the reason included. It also checks that no page shows a rate of 0%.
- **Mutations.** 72: 64 in the code and 8 database checks removed one at a time. Two were only caught after a test was added: whether Germany really uses the last day of a period, and whether the worker passes on a line's category.

## Follow-ups

- Reverse charge with a buyer or a seller abroad (§ 13b Abs. 1, § 14a Abs. 1 UStG), when a user needs it.
- Slice 8 (GDPR) or an account feature could audit changes of the seller profile. Today the small-business dates change without a record. Issued documents are safe, because they keep their own categories.

## Acceptance criteria

Each one has a test that fails without the change.

**Japan, 1% on food**

1. A Japanese line at 1% is accepted for a supply date from 1 April 2027 to 31 March 2029, and on no day before or after. 8% and 10% stay valid throughout.
2. A document with a supply period accepts a rate that is valid on some day of the period, so a period that crosses the change can state both rates. Germany still uses the last day.
3. The PDF marks lines at 8% and at 1% with ※ and never those at 10%. When a document has both, each mark names its rate. The note explains every mark on the page.
4. A tax amount of zero is printed as `0円`.
5. A return of food sold at 1% is taxed at 1%, also after 31 March 2029.

**Germany, reverse charge**

6. A line in category `AE` has the rate 0. Every other pair of category and rate is refused, by the API, the calculation, and the database.
7. `S` and `AE` can be on one document. Each has its own breakdown, and only `S` adds tax.
8. A document with an `AE` line can only be issued between two businesses established in Germany.
9. The buyer needs a VAT ID or a legal registration ID.
10. The XML states the reason and its code. KoSIT accepts the files, and rejects those with a rate, with a tax, without a reason, or without a buyer ID.
11. The PDF has the note and "§ 13b" on each such line. Without any VAT it states no tax and no rate.
12. A German credit note can only use the categories of the invoice it credits. Crediting and voiding work whatever the customer is now.

**Germany, small businesses**

13. The seller profile holds the first and the last day. An end without a start, or before it, is refused by the API and the database.
14. For a supply on those days every line must be `E`; on other days none can be. Checked when saving and again when issuing.
15. A supply period in which the status changes is refused.
16. `E` cannot be on one document with another category.
17. A document in `E` can be issued without the data that only an XRechnung needs. With that data it gets one.
18. The XML states the reason without a code, and KoSIT accepts it and rejects broken ones. The PDF states the reason, one sum, and no tax.
19. After the status has ended, credit notes and voids of exempt invoices are still exempt.
