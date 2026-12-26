# Interview notes: slice 6, tax categories

The decisions and their sources are in [ADR 0024](../adr/0024-tax-categories.md). The law is in the [Japan note](../domain/japan-qualified-invoice.md#tax-rates) and in [Germany: invoices without VAT](../domain/germany-invoices-without-vat.md).

**What changed for users?**
- Japanese sellers can charge 1% on food from April 2027 to March 2029.
- German sellers can issue invoices where the customer owes the VAT, for example for building work.
- German small businesses can use the platform at all. They must not show VAT.

## Japan

**Japan changes a tax rate. How much code is that?**
- The rate itself is one new row in a table with a first and a last day. The check at issue was already "is this rate valid on the supply date".
- The rest is the invoice's look. 8% and 1% are both reduced rates and must be marked. When both are on one invoice, each mark names its rate.

**Why did you not end the 8% rate?**
- Newspapers keep it, some food contracts from before 2027 keep it, and all food returns to it in 2029. I found that in the tax agency's Q&A.

**An invoice for 16 March to 15 April 2029: which rate?**
- Both. In Japan each delivery has the rate of its own day. So the platform accepts a rate that is valid on any day of the period. Before, it looked at the last day only, and the March deliveries could not have been invoiced.

## Germany

**An invoice without VAT has a rate of 0%. Why a category too?**
- 0 can mean three things: the customer owes the tax, the seller is exempt, or somebody forgot the rate. Only the first two are allowed, and each needs its own sentence on the invoice.
- So "no VAT" is a category that the client has to choose, together with a rate of 0. A standard line with 0 is an error, and so is a reverse-charge line with 19.
- The database checks the same, so a mistake in Go cannot store such a row.

**What is reverse charge?**
- Normally the seller collects the VAT and pays it to the tax office. For some supplies between businesses the buyer pays it directly. The invoice then shows no tax and says "Steuerschuldnerschaft des Leistungsempfängers".

**Why refuse a foreign customer?**
- The same sentence is used when the supply is taxed in the customer's country, but the rules for the invoice are different. The platform cannot see which case it is. An issued invoice cannot be changed, so I refuse what I cannot check.

**Does the platform check that the work really falls under reverse charge?**
- No. It sees a name and a price. It checks who the two parties are. What was sold is the seller's statement.

**Why is the small-business status two dates and not a switch?**
- Because a supply keeps the rules of the day it was made. In January the seller may still invoice work from December. With a switch it would have to turn the status off and on again.
- The date of supply is looked up in the seller's profile. If the status changes inside a supply period, the platform asks for two invoices.

**Why not set the exemption automatically?**
- The client calculated a total before it called the API. If the platform silently removed the VAT, the client's books and the invoice would differ. An error is better than a surprise.

**A seller was a small business last year. A customer from then returns something today. VAT or not?**
- No VAT. A refund follows the original sale. So a credit note can use only the categories of the invoice it credits, and today's status is not checked.

**Do small businesses get an XRechnung?**
- When their data is complete. The law lets them send any kind of invoice, so missing data does not stop them. For other domestic B2B invoices it does.

## How it was checked

- KoSIT's validator accepts the samples and rejects the broken ones: with a rate, with a tax, without a reason. A validator that accepts everything would prove nothing.
- A test reads the XML out of the PDF and looks for its values on the page.
- The mutation check breaks each rule in turn and expects a test to fail.

## What is missing

- Reverse charge across borders.
- The platform does not add up the seller's turnover, so it does not warn before the limit.
- The status has whole days. If the limit is passed in the middle of a day, the seller has to choose.
