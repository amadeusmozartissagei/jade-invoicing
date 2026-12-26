package httpserver

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
)

// Tests for erasing and exporting (ADR 0026). "Criterion n" refers to the
// acceptance criteria listed there.

func (s dbServer) eraseReq(t *testing.T, key, customer string) (*http.Request, *http.Response) {
	t.Helper()
	return s.send(t, key, "POST", "/v1/customers/"+customer+"/erase", "", map[string]string{"Idempotency-Key": uuid.NewString()})
}

func (s dbServer) erase(t *testing.T, c admin.Created, customer string) jsonObject {
	t.Helper()
	got, _ := s.call(t, c.Key, "POST", "/v1/customers/"+customer+"/erase", "", uuid.NewString(), http.StatusOK)
	return got
}

const noDutyToKeep = `{"no_duty_to_keep":true}`

func (s dbServer) eraseDocument(t *testing.T, c admin.Created, id string) {
	t.Helper()
	s.call(t, c.Key, "POST", "/v1/invoices/"+id+"/erase", noDutyToKeep, uuid.NewString(), http.StatusOK)
}

func (s dbServer) eraseDocumentReq(t *testing.T, key, id string) (*http.Request, *http.Response) {
	t.Helper()
	return s.send(t, key, "POST", "/v1/invoices/"+id+"/erase", noDutyToKeep, map[string]string{"Idempotency-Key": uuid.NewString()})
}

// keptUntil moves the end of an issued document's retention period, which no
// one can do through the API or with an UPDATE.
func (s dbServer) keptUntil(t *testing.T, day string, ids ...string) {
	t.Helper()
	err := pgx.BeginFunc(t.Context(), s.admin, func(tx pgx.Tx) error {
		for _, sql := range []string{
			`alter table app.invoices disable trigger invoices_guard`,
			`update app.invoices set retention_until = '` + day + `' where id::text in ('` + strings.Join(ids, "','") + `')`,
			`alter table app.invoices enable trigger invoices_guard`,
		} {
			if _, err := tx.Exec(t.Context(), sql); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// whereIs lists the tables that hold text, in any column of any row, also as
// bytes.
func (s dbServer) whereIs(t *testing.T, text string) []string {
	t.Helper()
	rows, err := s.admin.Query(t.Context(), `
		select format('%I.%I', schemaname, tablename) from pg_tables where schemaname in ('app', 'pgmq', 'net') order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	found := []string{}
	for _, table := range tables {
		if s.count(t, `select count(*) from `+table+` t where strpos(to_jsonb(t)::text, $1) > 0 or strpos(to_jsonb(t)::text, $2) > 0`,
			text, hex.EncodeToString([]byte(text))) > 0 {
			found = append(found, table)
		}
	}
	return found
}

func (s dbServer) listed(t *testing.T, c admin.Created, path string) []string {
	t.Helper()
	got, _ := s.call(t, c.Key, "GET", path, "", "", http.StatusOK)
	list := ids(got)
	sort.Strings(list)
	return list
}

func sorted(list ...string) []string {
	sort.Strings(list)
	return list
}

// Criteria 1, 3, and 5. Each value is searched in every table before and
// after, so a table that nobody thought of fails the test.
func TestErasingACustomerLeavesItsDataInIssuedDocumentsOnly(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	s.completeSeller(t, c)

	mark := "mark" + uuid.NewString()[:8]
	fields := []string{
		"external_ref", "name", "trading_name", "address_line1", "address_line2", "address_line3", "city", "country_subdivision",
		"vat_id", "legal_registration_id", "default_buyer_reference", "contact_name", "contact_phone",
	}
	body := map[string]any{"kind": "business", "post_code": "10115", "country_code": "DE", "established_in_de": true,
		"contact_email": mark + "contact_email@example.com", "email": mark + "email@example.com"}
	for _, f := range fields {
		body[f] = mark + f
	}
	body["vat_id"] = "DE" + mark + "vat_id"
	b, _ := json.Marshal(body)
	cust := s.newCustomer(t, c, string(b))["id"].(string)
	fields = append(fields, "contact_email", "email")

	draftOf := func(note string) string {
		return s.newInvoice(t, c, fmt.Sprintf(`{"customer_id":%q,"supply_date":"2026-10-30","note":%q,"order_reference":%q,"payment_terms":%q,"lines":[`+
			`{"name":%q,"description":%q,"quantity":"1","unit_price":"100","tax_rate":"19"}]}`,
			cust, note+"note", note+"order", note+"terms", note+"line", note+"text"))["id"].(string)
	}
	issued := draftOf(mark + "kept")
	s.issueOK(t, c, issued)
	s.pay(t, c, issued, `{"amount":"19.00","paid_on":"2026-11-20","method":"`+mark+`method"}`)
	draftOf(mark + "draft")

	for _, f := range fields {
		if got := s.whereIs(t, mark+f); !slices.Contains(got, "app.customers") || !slices.Contains(got, "app.idempotency_keys") {
			t.Fatalf("before: %s is in %v; the search does not work", f, got)
		}
	}
	if got := s.whereIs(t, mark+"draft"); len(got) != 3 { // invoices, invoice_lines, idempotency_keys
		t.Fatalf("before: the draft's texts are in %v", got)
	}

	got := s.erase(t, c, cust)
	wantFields(t, got, map[string]any{
		"customer_id": cust, "deleted_drafts": 1.0, "kept_documents": 1.0, "open_documents": 1.0,
		"kept_until": s.text(t, `select retention_until::text from app.invoices where id = $1`, issued),
	})
	for _, f := range fields {
		for _, table := range s.whereIs(t, mark+f) {
			if table != "app.invoice_parties" && (table != "app.invoices" || f != "default_buyer_reference") {
				t.Errorf("after: %s is still in %s", f, table)
			}
		}
	}
	if got := s.whereIs(t, mark+"draft"); len(got) != 0 {
		t.Errorf("after: the draft's texts are still in %v", got)
	}
	if got := s.whereIs(t, mark+"keptnote"); !slices.Equal(got, []string{"app.invoices"}) {
		t.Errorf("after: the issued invoice's note is in %v", got)
	}

	want := `api_key customer.create {}; api_key customer.erase {"deleted_drafts": 1, "kept_documents": 1}`
	if got := s.audits(t, cust); got != want {
		t.Errorf("audit log:\n got %s\nwant %s", got, want)
	}

	// Paid in full, and asked again.
	s.pay(t, c, issued, `{"amount":"100.00","paid_on":"2026-11-20"}`)
	again := s.erase(t, c, cust)
	if again["erased_at"] != got["erased_at"] || again["deleted_drafts"] != 0.0 || again["kept_documents"] != 1.0 || again["open_documents"] != 0.0 {
		t.Errorf("second answer = %v, first %v", again, got)
	}
	if got := s.audits(t, cust); got != want {
		t.Errorf("the second request changed the audit log: %s", got)
	}
}

func (s dbServer) text(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var v string
	if err := s.admin.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// Criterion 3, without documents.
func TestErasingACustomerWithoutDocuments(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "JP")
	got := s.erase(t, c, s.newCustomer(t, c, customerJSON)["id"].(string))
	wantFields(t, got, map[string]any{"deleted_drafts": 0.0, "kept_documents": 0.0, "open_documents": 0.0, "kept_until": nil})
}

// Criterion 2.
func TestAnErasedCustomerDoesNotExist(t *testing.T) {
	s := newDBServer(t)
	c, _ := s.billable(t, "DE")
	const body = `{"kind":"business","name":"Beispiel Handels GmbH","address_line1":"Musterstraße 1","city":"Berlin",` +
		`"post_code":"10115","country_code":"DE","email":"eingang@kunde.example","external_ref":"cust-1"}`
	cust := s.newCustomer(t, c, body)["id"].(string)
	other := s.newCustomer(t, c, customerJSON)["id"].(string)
	issued := s.issuedFor(t, c, cust, "")["id"].(string)
	draft := s.readyDraft(t, c, other)
	s.erase(t, c, cust)

	path := "/v1/customers/" + cust
	req, resp := s.do(t, c.Key, "GET", path, "")
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	req, resp = s.send(t, c.Key, "PATCH", path, `{"name":"Back again"}`, nil)
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	if slices.Contains(s.listed(t, c, "/v1/customers"), cust) {
		t.Error("the erased customer is in the list")
	}

	req, resp = s.createInvoice(t, c.Key, uuid.NewString(), fmt.Sprintf(`{"customer_id":%q,"lines":%s}`, cust, deLines))
	wantFieldErrors(t, req, resp, map[string]string{"/customer_id": "invalid_value"})
	for _, docType := range []string{"credit_note", "corrected_invoice"} {
		req, resp = s.createInvoice(t, c.Key, uuid.NewString(),
			fmt.Sprintf(`{"document_type":%q,"preceding_invoice_id":%q,"supply_date":"2026-10-30","lines":%s}`, docType, issued, deLines))
		wantFieldErrors(t, req, resp, map[string]string{"/preceding_invoice_id": "invalid_value"})
	}
	req, resp = s.patchInvoice(t, c.Key, draft, `"1"`, fmt.Sprintf(`{"customer_id":%q}`, cust))
	wantFieldErrors(t, req, resp, map[string]string{"/customer_id": "invalid_value"})

	s.newCustomer(t, c, body) // external_ref is free again
}

// Criteria 4 and 9.
func TestDocumentsOfAnErasedCustomerAreRestricted(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	other := s.newCustomer(t, c, customerJSON)["id"].(string)
	kept, voided := s.issuedFor(t, c, cust, "")["id"].(string), s.issuedFor(t, c, cust, "")["id"].(string)
	normal, draft := s.issuedFor(t, c, s.newCustomer(t, c, fullCustomerJSON)["id"].(string), "")["id"].(string), s.readyDraft(t, c, other)
	before, _ := s.call(t, c.Key, "GET", "/v1/invoices/"+kept, "", "", http.StatusOK)
	if before["restricted_at"] != nil {
		t.Errorf("restricted_at = %v before the erasure", before["restricted_at"])
	}

	erased := s.erase(t, c, cust)
	after, _ := s.call(t, c.Key, "GET", "/v1/invoices/"+kept, "", "", http.StatusOK)
	if after["restricted_at"] != erased["erased_at"] {
		t.Errorf("restricted_at = %v, want %v", after["restricted_at"], erased["erased_at"])
	}
	delete(before, "restricted_at")
	delete(after, "restricted_at")
	wantFields(t, after, before)

	s.pay(t, c, kept, paymentJSON("119.00"))
	s.wantPaymentState(t, c, kept, "issued 119.00 of 119.00, paid")
	note := s.voidOK(t, c, voided)
	credit := note["id"].(string)
	if note["restricted_at"] != erased["erased_at"] {
		t.Errorf("the credit note's restricted_at = %v", note["restricted_at"])
	}
	// One is paid, one is voided, and nobody owes anything for a credit note.
	wantFields(t, s.erase(t, c, cust), map[string]any{"kept_documents": 3.0, "open_documents": 0.0})

	s.keptUntil(t, "2020-12-31", kept, normal)
	for path, want := range map[string][]string{
		"/v1/invoices":                     sorted(normal, draft),
		"/v1/invoices?restricted=false":    sorted(normal, draft),
		"/v1/invoices?restricted=true":     sorted(kept, voided, credit),
		"/v1/invoices?customer_id=" + cust: {},
		"/v1/invoices?customer_id=" + cust + "&status=issued&restricted=true": sorted(kept, credit),
		"/v1/invoices?retention_ended=true":                                   sorted(kept, normal),
		"/v1/invoices?retention_ended=true&restricted=true":                   {kept},
		"/v1/invoices?retention_ended=true&restricted=false":                  {normal},
		"/v1/invoices?retention_ended=false":                                  sorted(normal, draft),
	} {
		if got := s.listed(t, c, path); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}

	// A cursor belongs to its filters.
	page, _ := s.call(t, c.Key, "GET", "/v1/invoices?restricted=true&limit=1", "", "", http.StatusOK)
	req, resp := s.do(t, c.Key, "GET", "/v1/invoices?limit=1&cursor="+page["next_cursor"].(string), "")
	wantProblem(t, req, resp, http.StatusBadRequest, "bad_request")
}

// Criterion 9: the last day still counts, in the tenant's time zone.
func TestRetentionEndsAfterItsLastDay(t *testing.T) {
	s := newFileServer(t, "typst-is-not-needed")
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)

	s.keptUntil(t, today(t, "Europe/Berlin").Format("2006-01-02"), id)
	if got := s.listed(t, c, "/v1/invoices?retention_ended=true"); len(got) != 0 {
		t.Errorf("listed on its last day: %v", got)
	}
	req, resp := s.eraseDocumentReq(t, c.Key, id)
	wantProblem(t, req, resp, http.StatusConflict, "retention_not_over")

	s.keptUntil(t, today(t, "Europe/Berlin").AddDate(0, 0, -1).Format("2006-01-02"), id)
	if got := s.listed(t, c, "/v1/invoices?retention_ended=true"); !slices.Equal(got, []string{id}) {
		t.Errorf("listed the day after: %v", got)
	}
	s.eraseDocument(t, c, id)
}

// Criterion 6.
func TestErasingIsPerTenant(t *testing.T) {
	s := newFileServer(t, "typst-is-not-needed")
	a, custA := s.billable(t, "DE")
	b := s.tenant(t, "DE")
	id := s.issuedFor(t, a, custA, "")["id"].(string)
	s.keptUntil(t, "2020-12-31", id)

	req, resp := s.eraseReq(t, b.Key, custA)
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	req, resp = s.eraseDocumentReq(t, b.Key, id)
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	req, resp = s.do(t, b.Key, "GET", "/v1/customers/"+custA+"/export", "")
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	s.call(t, a.Key, "GET", "/v1/customers/"+custA, "", "", http.StatusOK)
	s.call(t, a.Key, "GET", "/v1/invoices/"+id, "", "", http.StatusOK)
}

// Criterion 7. Each case stops one request right before a query, starts the
// other one there, and lets it do what a missing lock would allow.
func TestErasingWhileAnInvoiceIsMade(t *testing.T) {
	s := newDBServer(t)
	c, _ := s.billable(t, "DE")
	drafts := func(cust string) int {
		return s.count(t, `select count(*) from app.invoices where customer_id = $1 and status = 'draft'`, cust)
	}
	during := func(t *testing.T, query string, first, second func(dbServer) *http.Response) (a, b *http.Response) {
		done := make(chan *http.Response, 1)
		racing := s.interrupted(t, query, func() {
			go func() { done <- second(s) }()
			waitABit()
		})
		a = first(racing)
		return a, <-done
	}
	create := func(cust string) func(dbServer) *http.Response {
		return func(s dbServer) *http.Response {
			_, resp := s.createInvoice(t, c.Key, uuid.NewString(), fmt.Sprintf(`{"customer_id":%q,"supply_date":"2026-10-30","lines":%s}`, cust, deLines))
			return resp
		}
	}
	move := func(id, cust string) func(dbServer) *http.Response {
		return func(s dbServer) *http.Response {
			_, resp := s.patchInvoice(t, c.Key, id, `"1"`, fmt.Sprintf(`{"customer_id":%q}`, cust))
			return resp
		}
	}
	issue := func(id string) func(dbServer) *http.Response {
		return func(s dbServer) *http.Response {
			_, resp := s.issueReq(t, c.Key, id, uuid.NewString(), nil)
			return resp
		}
	}
	erase := func(cust string) func(dbServer) *http.Response {
		return func(s dbServer) *http.Response {
			_, resp := s.eraseReq(t, c.Key, cust)
			return resp
		}
	}
	want := func(t *testing.T, a, b *http.Response, wantA, wantB int) {
		t.Helper()
		if a.StatusCode != wantA || b.StatusCode != wantB {
			t.Errorf("answers %d and %d, want %d and %d: %s %s", a.StatusCode, b.StatusCode, wantA, wantB, readAll(t, a), readAll(t, b))
		}
	}

	t.Run("created before", func(t *testing.T) {
		cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
		a, b := during(t, "name: CreateInvoice ", create(cust), erase(cust))
		want(t, a, b, http.StatusCreated, http.StatusOK)
		if n := drafts(cust); n != 0 {
			t.Errorf("%d drafts left", n)
		}
	})
	t.Run("created after", func(t *testing.T) {
		cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
		a, b := during(t, "name: DeleteStoredAnswers", erase(cust), create(cust))
		want(t, a, b, http.StatusOK, http.StatusUnprocessableEntity)
		if n := drafts(cust); n != 0 {
			t.Errorf("%d drafts left", n)
		}
	})
	t.Run("moved to the customer before", func(t *testing.T) {
		cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
		id := s.readyDraft(t, c, s.newCustomer(t, c, fullCustomerJSON)["id"].(string))
		a, b := during(t, "name: UpdateDraft", move(id, cust), erase(cust))
		want(t, a, b, http.StatusOK, http.StatusOK)
		if n := drafts(cust); n != 0 {
			t.Errorf("%d drafts left", n)
		}
	})
	t.Run("issued before", func(t *testing.T) {
		cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
		id := s.readyDraft(t, c, cust)
		a, b := during(t, "name: InsertParty", issue(id), erase(cust))
		want(t, a, b, http.StatusOK, http.StatusOK)
		got, _ := s.call(t, c.Key, "GET", "/v1/invoices/"+id, "", "", http.StatusOK)
		if got["restricted_at"] == nil {
			t.Error("the document that was issued meanwhile is not restricted")
		}
	})
	t.Run("issued after", func(t *testing.T) {
		cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
		id := s.readyDraft(t, c, cust)
		a, b := during(t, "name: DeleteCustomerDrafts", erase(cust), issue(id))
		want(t, a, b, http.StatusOK, http.StatusNotFound)
	})
}

type exportResp struct {
	CustomerID string         `json:"customer_id"`
	ErasedAt   *string        `json:"erased_at"`
	Customer   map[string]any `json:"customer"`
	Documents  []struct {
		Invoice  map[string]any   `json:"invoice"`
		Payments []map[string]any `json:"payments"`
		Files    []fileResp       `json:"files"`
	} `json:"documents"`
	NextCursor *string `json:"next_cursor"`
}

func (s dbServer) export(t *testing.T, c admin.Created, customer, cursor string) (exportResp, int) {
	t.Helper()
	path := "/v1/customers/" + customer + "/export"
	if cursor != "" {
		path += "?cursor=" + cursor
	}
	s.call(t, c.Key, "GET", path, "", "", http.StatusOK) // checks the contract
	_, resp := s.do(t, c.Key, "GET", path, "")
	b := readAll(t, resp)
	var got exportResp
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got, len(b)
}

// Criterion 8.
func TestExportHasEverythingAboutACustomer(t *testing.T) {
	s := newFileServer(t, "")
	c := s.tenant(t, "DE")
	s.completeSeller(t, c)
	cust := s.newCustomer(t, c, privateCustomerJSON)["id"].(string)
	issued := s.issuedFor(t, c, cust, `,"note":"Deliver to the back door"`)["id"].(string)
	s.pay(t, c, issued, paymentJSON("50.00"))
	draft := s.readyDraft(t, c, cust)
	s.readyDraft(t, c, s.newCustomer(t, c, customerJSON)["id"].(string)) // another customer's
	s.drain(t)

	got, _ := s.export(t, c, cust, "")
	customer, _ := s.call(t, c.Key, "GET", "/v1/customers/"+cust, "", "", http.StatusOK)
	wantFields(t, got.Customer, customer)
	if got.CustomerID != cust || got.ErasedAt != nil || got.NextCursor != nil || len(got.Documents) != 2 {
		t.Fatalf("export = %+v", got)
	}
	for i, id := range []string{draft, issued} { // newest first
		invoice, _ := s.call(t, c.Key, "GET", "/v1/invoices/"+id, "", "", http.StatusOK)
		wantFields(t, got.Documents[i].Invoice, invoice)
	}
	if d := got.Documents[0]; len(d.Payments) != 0 || len(d.Files) != 0 {
		t.Errorf("draft: %+v", d)
	}
	d := got.Documents[1]
	if len(d.Payments) != 1 || d.Payments[0]["amount"] != "50.00" {
		t.Errorf("payments = %v", d.Payments)
	}
	if len(d.Files) != 1 || !strings.HasPrefix(string(download(t, d.Files[0].URL)), "%PDF-") {
		t.Errorf("files = %+v", d.Files)
	}

	erased := s.erase(t, c, cust)
	got, _ = s.export(t, c, cust, "")
	if got.Customer != nil || got.ErasedAt == nil || *got.ErasedAt != erased["erased_at"] ||
		len(got.Documents) != 1 || got.Documents[0].Invoice["id"] != issued {
		t.Errorf("export after the erasure = %+v", got)
	}
}

// Criterion 8: Vercel's limit is 4.5 MB (ADR 0001).
func TestExportPagesStayBelowTheResponseLimit(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	other := s.newCustomer(t, c, customerJSON)["id"].(string)
	// About 200 kB to send and 1.2 MB to receive, because JSON escapes "<".
	line := fmt.Sprintf(`{"name":"Work","description":%q,"quantity":"1","unit_price":"1","tax_rate":"19"}`, strings.Repeat("<", 1000))
	body := fmt.Sprintf(`{"customer_id":%q,"lines":[%s]}`, cust, strings.TrimSuffix(strings.Repeat(line+",", 200), ","))
	var want []string
	for range 5 {
		want = append(want, s.newInvoice(t, c, body)["id"].(string))
	}
	slices.Reverse(want)

	var got []string
	pages, cursor := 0, ""
	for {
		page, size := s.export(t, c, cust, cursor)
		if size > 4_500_000 {
			t.Errorf("page %d has %d bytes", pages, size)
		}
		for _, d := range page.Documents {
			got = append(got, d.Invoice["id"].(string))
		}
		if pages++; page.NextCursor == nil || pages > 10 {
			break
		}
		cursor = *page.NextCursor
	}
	if !slices.Equal(got, want) || pages != 3 {
		t.Errorf("%d pages with %v, want 3 with %v", pages, got, want)
	}
	first, _ := s.export(t, c, cust, "")
	req, resp := s.do(t, c.Key, "GET", "/v1/customers/"+other+"/export?cursor="+*first.NextCursor, "")
	wantProblem(t, req, resp, http.StatusBadRequest, "bad_request")
}

// Criterion 8: a page also ends after 100 documents.
func TestExportPagesHaveAtMost100Documents(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	s.readyDraft(t, c, cust)
	s.exec(t, `insert into app.invoices (tenant_id, document_type, customer_id, series_id, jurisdiction, currency)
		select tenant_id, document_type, customer_id, series_id, jurisdiction, currency
		from app.invoices, generate_series(1, 100) where customer_id = $1`, cust)
	first, _ := s.export(t, c, cust, "")
	if len(first.Documents) != 100 || first.NextCursor == nil {
		t.Fatalf("%d documents, cursor %v", len(first.Documents), first.NextCursor)
	}
	if rest, _ := s.export(t, c, cust, *first.NextCursor); len(rest.Documents) != 1 || rest.NextCursor != nil {
		t.Errorf("%d documents left, cursor %v", len(rest.Documents), rest.NextCursor)
	}
}

// Criterion 10.
func TestErasingADocumentRemovesItsRowsAndFiles(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.pay(t, c, id, paymentJSON("50.00"))
	s.drain(t)
	files := s.files(t, c.Key, id)
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	number := s.text(t, `select number from app.invoices where id = $1`, id)
	issueDate := s.text(t, `select issue_date::text from app.invoices where id = $1`, id)

	path := "/v1/invoices/" + id + "/erase"
	req, resp := s.eraseDocumentReq(t, c.Key, id)
	wantProblem(t, req, resp, http.StatusConflict, "retention_not_over")
	s.keptUntil(t, "2020-12-31", id)
	for _, body := range []string{`{}`, `{"no_duty_to_keep":false}`} {
		req, resp = s.send(t, c.Key, "POST", path, body, map[string]string{"Idempotency-Key": uuid.NewString()})
		wantProblem(t, req, resp, http.StatusUnprocessableEntity, "validation_failed")
	}

	key := uuid.NewString()
	first, _ := s.call(t, c.Key, "POST", path, noDutyToKeep, key, http.StatusOK)
	if first["invoice_id"] != id {
		t.Errorf("answer = %v", first)
	}
	if resp, err := http.Get(files[0].URL); err != nil || resp.StatusCode < 400 {
		t.Errorf("the file can still be downloaded: %v %v", resp, err)
	}
	// What is left: the history, without a person in it, and the answer to
	// this request.
	want := []string{"app.audit_log", "app.events", "app.idempotency_keys", "pgmq.a_render_pdf"}
	if got := s.whereIs(t, id); !slices.Equal(got, want) {
		t.Errorf("the ID is still in %v, want %v", got, want)
	}
	if n := s.count(t, `select count(*) from app.idempotency_keys where strpos(convert_from(response_body, 'UTF8'), $1) > 0`, id); n != 1 {
		t.Errorf("%d stored answers have the document, want 1", n)
	}
	if got, want := s.audits(t, id), fmt.Sprintf(
		`api_key invoice.erase {"number": %q, "issue_date": %q, "retention_until": "2020-12-31"}`, number, issueDate); !strings.HasSuffix(got, want) {
		t.Errorf("audit log:\n got %s\nwant %s", got, want)
	}

	req, resp = s.do(t, c.Key, "GET", "/v1/invoices/"+id, "")
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	if again, _ := s.call(t, c.Key, "POST", path, noDutyToKeep, key, http.StatusOK); again["erased_at"] != first["erased_at"] {
		t.Errorf("replay = %v, want %v", again, first)
	}
	req, resp = s.eraseDocumentReq(t, c.Key, id)
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
}

// Criterion 10: a credit note prints the number of its invoice.
func TestErasingADocumentThatAnotherOneRefersTo(t *testing.T) {
	s := newFileServer(t, "typst-is-not-needed")
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)
	credit := s.voidOK(t, c, id)["id"].(string)
	draft := s.readyDraft(t, c, cust)
	s.keptUntil(t, "2020-12-31", id, credit)

	req, resp := s.eraseDocumentReq(t, c.Key, id)
	wantProblem(t, req, resp, http.StatusConflict, "document_referenced")
	got, _ := s.call(t, c.Key, "GET", "/v1/invoices?retention_ended=true", "", "", http.StatusOK)
	if list := ids(got); !slices.Equal(list, []string{credit, id}) {
		t.Fatalf("list = %v, want the credit note first", list)
	}
	for _, id := range ids(got) {
		s.eraseDocument(t, c, id)
	}
	req, resp = s.eraseDocumentReq(t, c.Key, draft)
	wantProblem(t, req, resp, http.StatusConflict, "retention_not_over")
}

// Criterion 12.
func TestErasingADocumentWhileStorageFails(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.pay(t, c, id, paymentJSON("50.00"))
	s.drain(t)
	s.keptUntil(t, "2020-12-31", id)

	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusForbidden) // the SDK does not try this one again
	}))
	defer down.Close()
	store, err := objstore.New(objstore.Config{Endpoint: down.URL, Region: "local", AccessKeyID: "test", SecretAccessKey: "test", Bucket: "invoice-files"})
	if err != nil {
		t.Fatal(err)
	}
	broken := s.withFiles(t, store)
	key := uuid.NewString()
	send := func(s dbServer) (*http.Request, *http.Response) {
		return s.send(t, c.Key, "POST", "/v1/invoices/"+id+"/erase", noDutyToKeep, map[string]string{"Idempotency-Key": key})
	}
	req, resp := send(broken)
	wantProblem(t, req, resp, http.StatusInternalServerError, "internal_error")
	if len(s.files(t, c.Key, id)) != 1 || len(s.payments(t, c, id)) != 1 {
		t.Error("the document lost its files or payments")
	}
	if _, resp := send(s); resp.StatusCode != http.StatusOK {
		t.Errorf("the same request later: %d %s", resp.StatusCode, readAll(t, resp))
	}
}
