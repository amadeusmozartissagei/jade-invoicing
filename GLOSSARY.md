# jade-invoicing

A platform that issues invoices following Japanese and German invoice rules, on behalf of client companies that integrate it through an API.

## Parties

**Tenant**:
A client company of the platform; it issues documents to its own customers and belongs to exactly one jurisdiction.
_Avoid_: Client, account, organization

**Seller profile**:
The tenant's own details as they will appear on its documents (legal name, address, tax identifiers, registration number).
_Avoid_: Company profile, issuer settings

**Customer**:
A business or individual the tenant issues documents to.
_Avoid_: Client, account, recipient

**Party**:
The seller or the buyer as recorded on one issued document, frozen at the moment of issue.
_Avoid_: Snapshot, contact

**Jurisdiction**:
The country whose invoice rules a tenant follows: Germany (DE) or Japan (JP).
_Avoid_: Region, locale, country setting

## Documents

**Document**:
Any of the three things the platform issues: an invoice, a credit note, or a corrected invoice. The API names its resource for all three "invoices", and its `document_type` field tells them apart.
_Avoid_: Invoice (when all three are meant), bill

**Invoice**:
A document that requests payment for supplies (UNTDID 1001 code 380); in Japan a qualified invoice, 適格請求書.
_Avoid_: Bill, receipt

**Credit note**:
A document from the seller that reduces an earlier invoice, fully or in part (code 381); in Japan a return invoice, 適格返還請求書.
_Avoid_: Gutschrift (that word means self-billing in German VAT law), refund, return

**Corrected invoice**:
A document that replaces an issued invoice with an error, restating all its items and referring to it (code 384); in Japan 修正した適格請求書.
_Avoid_: Amended invoice, reissue

**Preceding invoice**:
The issued invoice or corrected invoice that a credit note or corrected invoice refers to.
_Avoid_: Original (when ambiguous), parent

**Line**:
One item on a document: what was supplied, how much, at what net price and tax rate.
_Avoid_: Item row, position

## Lifecycle

**Draft**:
A document that has no number and no legal effect, and can still be edited or deleted.
_Avoid_: Pending, unsaved invoice

**Issue**:
The act that gives a draft its number and legal effect and freezes it for good.
_Avoid_: Send, finalize, publish

**Void**:
Cancelling an issued invoice in full by issuing a credit note for its whole amount.
_Avoid_: Cancel, delete, storno

**Correct**:
Replacing an issued invoice by issuing a corrected invoice that refers to it.
_Avoid_: Edit, amend

**Number series**:
A tenant's sequence of document numbers with a fixed prefix, which never skips a number; no two series of a tenant can give the same one.
_Avoid_: Counter, sequence, numbering scheme

## Money and tax

**Supply date**:
The date the goods or services were supplied, or the period they were supplied over; in Japan 取引年月日. On a Japanese credit note it is the return date.
_Avoid_: Delivery date, service date, transaction date

**Return date**:
The day a return, discount, or rebate is made, 返還等の年月日; a Japanese credit note states it next to the supply date of the invoice it credits.
_Avoid_: Refund date, credit date

**Issue date**:
The date a document was issued, in the tenant's time zone.
_Avoid_: Invoice date, created date

**Tax category**:
Why a line has VAT or has none: standard (S), reverse charge (AE), or exempt (E). Only standard lines have a rate above zero.
_Avoid_: Tax type, tax code, zero rate (when AE or E is meant)

**Reverse charge**:
A supply between businesses for which the buyer owes the VAT, not the seller; in German Steuerschuldnerschaft des Leistungsempfängers.
_Avoid_: Tax-free, exempt, zero-rated

**Small business**:
A German seller with a turnover low enough that its supplies are exempt from VAT, Kleinunternehmer; the seller declares from when until when it is one.
_Avoid_: Freelancer, SME, micro business

**Tax breakdown**:
A document's net total and tax for one tax category and rate; tax is computed once per breakdown, never per line.
_Avoid_: Tax summary, VAT lines

**Tax rounding**:
How a breakdown's tax is rounded to the currency unit: commercially in Germany, by the tenant's choice of down, up, or half up in Japan.
_Avoid_: Rounding mode (when line amounts are meant)

**Prepaid amount**:
Advance payments received before issue and deducted from the amount due.
_Avoid_: Deposit, down payment

**Payment**:
Money received for an issued invoice, recorded after issue and never changed; an invoice is paid when its payments reach the amount due.
_Avoid_: Settlement, receipt

**Retention period**:
How long an issued document must be kept at least: 8 years from the end of the issue year in Germany, 7 years from two months after the fiscal year end in Japan.
_Avoid_: Archive period, TTL

**Erasure**:
Removing data for good because no reason to keep it is left: of a customer on request, with its drafts, or of an issued document after its retention period.
_Avoid_: Deletion (that is for drafts), anonymisation

**Restricted document**:
An issued document whose customer was erased; it is kept only because tax law asks for it, and left out of normal lists.
_Avoid_: Blocked, archived, hidden

**Export**:
All data about one customer in one machine-readable answer, for a request for access.
_Avoid_: Backup, report, dump

## Output

**Document file**:
A rendered, archived file of an issued document, such as its PDF; it is never rendered again.
_Avoid_: Attachment, export, printout

**File job**:
The work of making one document file that does not exist yet: pending while it is being tried, failed once all attempts are used.
_Avoid_: Task, render request

**E-Rechnung**:
A structured electronic invoice as § 14 UStG defines it; German businesses must exchange these for domestic supplies.
_Avoid_: E-invoice, PDF invoice

**XRechnung**:
A German document file that is only XML, in the German profile of EN 16931.
_Avoid_: E-Rechnung (the legal term, which ZUGFeRD files meet too), XML file

**ZUGFeRD file**:
A German document file that shows the document as a PDF and carries it as XML; the XML is the invoice for tax purposes.
_Avoid_: Hybrid PDF, Factur-X (the French name), e-invoice (when XRechnung is meant too)

**Event**:
A record that something happened to a document (issued, voided, corrected, paid), sent to the tenant by webhook.
_Avoid_: Notification, message, callback

**Webhook endpoint**:
A URL of the tenant's that receives events.
_Avoid_: Callback URL, hook, subscriber

**Delivery**:
The sending of one event to one webhook endpoint, retries included; it ends as succeeded or dead.
_Avoid_: Notification, send, message

**Attempt**:
One request of a delivery to the endpoint's URL, with its result.
_Avoid_: Try, retry (only the second and later ones)

**Redelivery**:
Starting a dead delivery over, on the tenant's request.
_Avoid_: Resend, replay (that is a repeated request with an idempotency key)

**Signing secret**:
The key shared with one webhook endpoint, with which the receiver checks that an event comes from the platform.
_Avoid_: Webhook key, token, API key

## Demo

**Scenario**:
One of the four fixed invoices that a visitor of the demo page can choose, with a buyer of its own.
_Avoid_: Example, template, use case

**Run**:
One pass through a scenario, from the draft to the recorded webhook; it is identified by its invoice.
_Avoid_: Session, demo, trial

**Slot**:
The right to start one run on one day; each country has a fixed number of them, and a slot is used up by creating the draft.
_Avoid_: Quota, credit, token
