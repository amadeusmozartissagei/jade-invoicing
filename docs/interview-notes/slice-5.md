# Interview notes: slice 5, the demo page

The decisions and their sources are in [ADR 0023](../adr/0023-public-demo.md).

**What does the page show?**
- Four fixed invoices, two for each country. A visitor picks one and follows it: draft, issue, files, webhook, and the API's own log.
- Every step is a real request to the live API. The page shows the request and the response, so you see the product and not only a form.

**Where are the API keys?**
- On the demo's server. The browser talks only to that server. A test loads the page, collects everything the browser received, and looks for keys.

**Issued invoices can never be deleted, and anybody can press the button. How do you keep it free?**
- There are 12 runs a day for each country, 4 of them for one visitor. I measured the files and the database rows of the largest run. At full use every day, 1 GB of storage lasts about 450 days.

**How do you count to 12 with several servers and no shared memory?**
- I don't count. The day has 12 idempotency keys with fixed names. To start a run, the server creates the draft with one of them.
- If the key is new, the run starts. If the API answers "I know this key", the slot is taken and the server tries the next one.
- The API stores the key in the same transaction as the draft. So two requests at the same moment cannot get the same slot, and a restart changes nothing.

**Why not a counter in a cache?**
- Vercel's cache has no atomic "add one", and it may forget entries. Two requests could both read 11 and both continue.

**How do you know who a visitor is?**
- A hash of the day and the IP address picks 4 of the 12 slots. Nothing about the visitor is stored.
- An IPv6 customer gets billions of addresses, so I use only the first half of the address, the network.
- **What is the disadvantage?** A new visitor's 4 slots can all be taken while others are free. When half of the day is used, that happens to 3 of 100. They see a finished run instead.

**What can an attacker do?**
- Use up the day with three or more addresses. Then others see the newest finished run, with the whole story.
- Send many requests. A firewall rule stops an address after 200 in 10 minutes. One address could still use up the month's free function calls in a few days. I accept that, wrote it down, and get an alert when half is used ([slice 8](slice-8.md)).
- They cannot read other documents: a run must belong to one of the four invented buyers. They cannot send text to the API, because there is no field for text.

**Somebody opens the link of my run while it is in the middle. What do they see?**
- The same state as I do. The page keeps nothing itself. It reads the invoice, the files, and the deliveries from the API each time.
- The webhook message itself is the exception, because the API does not keep it for reading. It is in a cache for 30 days. When it is gone, the page says so and shows the API's log.

**How do you check a webhook?**
- With the official library: the signature over the ID, the time, and the body, and a time within 5 minutes. Only then the answer is a 2xx. Otherwise the API would think it was delivered.

**Your API refuses to send webhooks to private addresses. How do you test that on one machine?**
- With a second command that uses the same handler and replaces only the part that opens the connection. The production program has no setting to switch the protection off, because somebody could switch it off by mistake.

**What is the one yen about?**
- In Japan, tax is rounded once per rate on an invoice, not on every line. The prices are chosen so that the wrong way gives ¥1,563 and the right way ¥1,564.
- A test checks that the difference is one yen for every rounding a seller can choose, also with the 1% food rate from April 2027.

**What did the tests find?**
- A button that was switched off while it was working lost the keyboard focus, so a keyboard user had to start at the top of the page.
- One line of the drawing still moved for visitors who asked for no motion.
- Looking at the screenshots found something in the API: the credit note of a German invoice had one English sentence on it.

**Why a strict Content Security Policy? It costs a static page.**
- It says which scripts may run. If somebody finds a way to insert a script, the browser does not run it. The price is that each page is made for its request, because the policy has a new random value each time.

## How it was checked

- 36 unit tests, and 14 tests in a real browser against the real API with a local database.
- The browser tests also run an accessibility check in each main state, one whole run with only the keyboard on a phone, and the page without motion.
- 52 mutations: a rule is broken on purpose, and a test has to fail.

## What is missing

- An alert before a free limit is reached (slice 8).
- A better way to stop one patient attacker than blocking the address by hand.
