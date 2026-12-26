// The words of the page. English is the source; ja.ts has the same shape.
// Every sentence states something the repository shows. A number that can
// change, such as a tax rate, comes from the API's answer instead.
import { RUNS_PER_DAY, RUNS_PER_VISITOR } from "../limits-public.ts"

export const en = {
  meta: {
    title: "jade-invoicing: German and Japanese invoices through an API",
    description:
      "Issue a German or Japanese invoice through a live API and follow it from draft to archived PDF, XRechnung, and signed webhook. No sign-up. Open source.",
    run: "One invoice, step by step",
  },
  skip: "Skip to the content",
  nav: { label: "Site", source: "Source code", contract: "API contract", other: "日本語", home: "jade-invoicing, to the start" },

  hero: {
    title: "An invoice in five strokes.",
    lead: "jade-invoicing is an API that issues invoices under German and Japanese tax rules. Choose one of four invoices and follow it from draft to archived file. Each step is a real request to the live API, shown with its answer.",
    aside: "No account, nothing to type. It takes about a minute.",
    choose: "Choose an invoice",
    chart: "The character 玉, jade, with its five strokes numbered in writing order.",
  },
  strokes: [
    { name: "Draft", what: "The tax is worked out" },
    { name: "Issue", what: "Numbered, then locked" },
    { name: "Files", what: "PDF, and XML for Germany" },
    { name: "Webhook", what: "Signed, sent, checked" },
    { name: "On record", what: "In the API's own log" },
  ],

  picker: {
    title: "Four invoices, two tax systems",
    lead: "You decide which one. The seller, the buyer, and the goods are invented and fixed, so nothing you type can reach the API.",
    countries: { de: "Germany", jp: "Japan" },
    sellers: { de: "Muster Software GmbH, Munich", jp: "見本茶舗株式会社, a tea merchant" },
    columns: { item: "Item", quantity: "Qty × price", rate: "Tax", net: "Net" },
    start: "Create the draft",
    starting: "Creating the draft…",
  },
  scenarios: {
    "de-rates": {
      title: "Two tax rates on one invoice",
      what: "Consulting and books are taxed differently. You get a ZUGFeRD PDF and an XRechnung.",
      gloss: ["Consulting", "Textbook"],
    },
    "de-void": {
      title: "An invoice that has to be voided",
      what: "An issued invoice is never deleted. A second document, the Rechnungskorrektur, takes it back.",
      gloss: ["Software licence, 12 months"],
    },
    "jp-rounding": {
      title: "One yen that matters",
      what: "Tax is rounded once per rate. Rounding every line is not allowed, and here it would give a different tax.",
      gloss: ["Sencha tea", "Gyokuro tea", "Assorted sweets", "Teacup", "Delivery"],
    },
    "jp-return": {
      title: "The goods come back",
      what: "The seller issues a return invoice, 適格返還請求書, that names the original.",
      gloss: ["Matcha", "Tea whisk"],
    },
  },

  checks: {
    title: "What you see, and where it is written down",
    rows: [
      { claim: "Numbers have no gaps, also when many invoices are issued at the same moment.", link: "ADR 0016", href: "docs/adr/0016-issue-void-correct-and-outbox.md" },
      { claim: "An issued invoice cannot change. The database refuses it, whatever the code does.", link: "ADR 0007", href: "docs/adr/0007-data-model-invariants-in-postgres.md" },
      { claim: "CI checks the XML with KoSIT's validator, and the PDFs with veraPDF and Mustang.", link: "ADR 0021", href: "docs/adr/0021-zugferd-file-from-a-typst-pdf.md" },
      { claim: "A webhook is signed, tried again for up to three days, and never sent into a private network.", link: "ADR 0022", href: "docs/adr/0022-webhook-delivery-worker.md" },
      { claim: "Each tax rule in the code names its legal source.", link: "Rules and sources", href: "docs/domain/README.md" },
      { claim: `Everything runs on free plans, and an issued invoice is kept for good. So there are ${RUNS_PER_DAY} runs a day for each country, ${RUNS_PER_VISITOR} of them for one visitor.`, link: "ADR 0023", href: "docs/adr/0023-public-demo.md" },
      { claim: "An AI coding agent wrote the code under Hamza Pratama's direction. The log says who decided what, and what went wrong.", link: "How it was built", href: "docs/ai-workflow.md" },
    ],
  },
  footer: {
    by: "Made by Hamza Pratama, software engineer.",
    portfolio: "Portfolio",
    disclaimer: "All companies, people, and numbers on this page are invented. This is not legal or tax advice.",
  },

  run: {
    back: "All four invoices",
    journal: "Journal",
    document: "Document",
    now: {
      draft: "The draft is ready. Issuing gives it a number and locks it.",
      issued: "The invoice is issued. Its files and the webhook are on their way.",
      toVoid: "The invoice is issued and locked. Now it turns out to be wrong.",
      toReturn: "The invoice is issued and locked. Now the buyer sends the goods back.",
      voided: "Both documents stand. Their files and webhooks are on their way.",
      complete: (seconds: string) => `Finished. The webhook arrived ${seconds} seconds after the invoice was issued.`,
      completePlain: "Finished. All five strokes are written.",
      failed: "The invoice is issued, but one of its files could not be made.",
      slow: "This takes longer than usual. The invoice is safe, and this page keeps looking.",
      stopped: "This page has stopped looking for news. Reload it to look again.",
    },
    actions: {
      issue: "Issue the invoice",
      issuing: "Issuing…",
      void: { "de-void": "Void the invoice", "jp-return": "Issue the return invoice" },
      voiding: "Working…",
      next: (title: string) => `Next: ${title}`,
    },
    made: (when: string) => `Run of ${when}`,

    draft: "The API took the lines and worked out the tax. A draft has no number and can still change.",
    perRate: (rate: string, base: string, tax: string) => `${rate} of ${base} is ${tax}`,
    issueWait: "Not issued yet.",
    issue: (number: string) => `The invoice is now number ${number}, the next one in the seller's series. From here on the database refuses every change to it.`,
    rounding: {
      caption: "Consumption tax on this invoice",
      once: "Rounded once per rate",
      onceNote: "on the invoice",
      line: "Rounded on every line",
      lineNote: "not allowed",
      source: "National Tax Agency, Q&A 57 (Japanese)",
    },
    voidStroke: { "de-void": "Void", "jp-return": "Return" },
    voidWait: { "de-void": "Not voided yet.", "jp-return": "Nothing returned yet." },
    void: {
      "de-void": (credit: string, invoice: string) => `Rechnungskorrektur ${credit} takes back invoice ${invoice}, with the same amounts and the reason. Neither document is ever deleted.`,
      "jp-return": (credit: string, invoice: string) => `Return invoice ${credit} names invoice ${invoice}, its date, and its tax rates. Neither document is ever deleted.`,
    },
    filesWait: "The files are made after the invoice is issued.",
    files: "Made from the stored amounts, in the background. A file never changes afterwards.",
    filesPending: "The API makes the files in the background. That usually takes 3 to 15 seconds.",
    fileNames: { zugferd: "PDF/A-3 with its XML inside (ZUGFeRD)", pdf: "PDF/A-3", xrechnung: "XRechnung, the invoice as XML" },
    fileStatus: { pending: "In progress", failed: "Could not be made" },
    fileFailed: "The API tried five times and has put this file on a list for repair. The invoice itself is issued and unchanged.",
    download: "Download",
    hookWait: "The API sends an event when the invoice is issued.",
    hookPending: "Waiting for the API to call this site.",
    hook: "The API called this site. The signature and the time were right, so the answer was 204. The message names the invoice and holds no personal data.",
    hookGone: "This site no longer has the message. The API's log below still knows about it.",
    hookOld: "This run is old. Neither this site nor the last page of the API's log still has its messages.",
    hookChecked: "Signature checked",
    logWait: "The API records every attempt.",
    log: (attempts: number) => (attempts === 1 ? "The API's own log says the same: delivered at the first attempt." : `The API's own log says the same: delivered after ${attempts} attempts.`),
    logMore: "Without an answer it would have tried again for up to three days.",
    events: { "invoice.issued": "Invoice issued", "invoice.voided": "Invoice voided", "credit_note.issued": "Credit note issued" } as Record<string, string>,
    later: "The first answer is no longer kept here. This is what the API says today.",
  },

  exchange: { request: "Request", response: "Response", received: "Received", key: "the demo's key", ms: "ms" },
  sheet: { view: "How to show the document", which: "Which document", preview: "Preview", pdf: "PDF", xml: "XML", loading: "Opening the PDF…", failed: "The PDF could not be shown. You can still download it.", page: (name: string) => `The PDF of ${name}. The preview has the same content as text.`, open: "Open the PDF", digest: "SHA-256 matches the API's" },

  notices: {
    unavailable: { title: "The API does not answer right now.", body: "Try again in a moment. If you have started a run, it is safe: it is kept by the API and not by this page.", retry: "Try again" },
    limit: { title: "Today's runs are used up.", body: "Issued invoices are kept for good, so this demo makes only a few a day. New ones start at 00:00 UTC.", latest: "This is the most recent finished run instead. It is as real as yours would have been, but there is nothing left to press." },
    notFound: { title: "There is no such run.", body: "The address may be incomplete.", home: "To the four invoices" },
    offline: "The connection is slow or gone. Trying again…",
  },
}

export type Text = typeof en
