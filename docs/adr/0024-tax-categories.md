# 0024. Tax at 1% for food in Japan, reverse charge and small businesses in Germany

- **Status:** Accepted
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

Until now a line had one of four rates: 19% and 7% in Germany, 10% and 8% in Japan, all in VAT category `S`. Slice 6 of the [roadmap](../roadmap.md) adds three cases that change what an invoice has to say:

1. **Japan taxes food at 1%** from 1 April 2027 to 31 March 2029. Newspapers stay at 8% ([Japan note](../domain/japan-qualified-invoice.md#tax-rates)).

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

## Acceptance criteria

Each one has a test that fails without the change.

**Japan, 1% on food**

1. A Japanese line at 1% is accepted for a supply date from 1 April 2027 to 31 March 2029, and on no day before or after. 8% and 10% stay valid throughout.
2. A document with a supply period accepts a rate that is valid on some day of the period, so a period that crosses the change can state both rates. Germany still uses the last day.
3. The PDF marks lines at 8% and at 1% with ※ and never those at 10%. When a document has both, each mark names its rate. The note explains every mark on the page.
4. A tax amount of zero is printed as `0円`.
5. A return of food sold at 1% is taxed at 1%, also after 31 March 2029.
