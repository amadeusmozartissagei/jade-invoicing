# Interview notes: slice 2, XRechnung

The decisions are in [ADR 0020](../adr/0020-xrechnung.md), the rules and sources in [germany-xrechnung.md](../domain/germany-xrechnung.md).

**What is an XRechnung?**
- An invoice as XML, in a format that German software can read without a human. Since 2025 every German business must be able to receive such invoices. Issuing them becomes mandatory in steps until 2028.
- EN 16931 is the European standard behind it: about 160 numbered fields, such as BT-1 for the invoice number. XRechnung is the German set of extra rules on top.

**And ZUGFeRD?**
- A PDF with the same XML inside. A person reads the page, software reads the attachment. For tax purposes the XML counts.
- We issue both. The page and both XML files come from the same database rows.

**Why write the XML yourself instead of using a library?**
- The hard part of an invoice is the calculation, and that is already done and frozen when the XML is written. What is left is about 60 fields in a fixed order, and `encoding/xml` does that.
- A library would bring its own calculation, which could disagree with ours by a cent.
- The risk is getting the format wrong. That is what the official validator in CI is for.

**How do you know that it is correct?**
- KoSIT, the agency that publishes XRechnung, publishes the validator too. CI gives it 17 files that must pass and 26 that must fail.
- **Why files that must fail?** A check that always says yes also passes all good files. Each broken file is named after the rule that has to reject it.
- What it does not prove: that the content is true. A wrong VAT ID with a correct form passes.

**What happens when a customer has no email address?**
- XRechnung requires an electronic address for the buyer. If both sides are businesses in Germany, issuing answers `409` and lists every missing field. No number is used, and the same request works once the data is there.
- A private customer still gets the invoice, as a PDF. German law does not ask for an E-Rechnung there.

**Why refuse? You could issue it and fix the XML later.**
- An issued invoice cannot change. That is the law, and a database trigger enforces it. An invoice without a usable XML would stay that way.

**How do you keep the check and the file from drifting apart?**
- One function turns the rows into the writer's input. The check at issue and the worker both use it.
- The check's test cases are also the sample files for KoSIT. If the check refused something valid, or missed something invalid, one of the two test runs would fail.

**Why are amounts on a credit note positive?**
- The type code 381 already says that the money goes back. A minus sign would say it twice. The federal portal and the Peppol guide both state it.

**Why does the credit note not show a bank account?**
- The account on an invoice is where the buyer pays. For a credit note the money goes to the buyer, and we do not know that account. The seller's account there would be wrong.

**The PDF and the XML are made in the background. What if one fails?**
- Each has its own queue, attempts, and status. If the PDF renderer breaks, the XML still arrives, and the client sees `pdf: failed` next to `xrechnung: ready`.

**What does `generator_checked_with` mean?**
- It names the validators that the program passed in CI, with versions. We do not run the validator on each live invoice, because it needs Java, and the server is Go on a free tier. The field says exactly that, and does not claim more.
