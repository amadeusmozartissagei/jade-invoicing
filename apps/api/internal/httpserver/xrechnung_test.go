package httpserver

import (
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/contracttest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstoretest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// Tests for the XRechnung file (ADR 0020). "Criterion n" refers to the
// acceptance criteria listed there.

// germanTenant returns a tenant whose seller profile is complete.
func (s dbServer) germanTenant(t *testing.T) admin.Created {
	t.Helper()
	c := s.tenant(t, "DE")
	s.completeSeller(t, c)
	return c
}

// wantIncomplete checks that issuing id fails with exactly these errors.
func (s dbServer) wantIncomplete(t *testing.T, key, id string, want map[string]string) {
	t.Helper()
	req, resp := s.issueReq(t, key, id, uuid.NewString(), nil)
	body := readAll(t, resp)
	wantProblem(t, req, resp, http.StatusConflict, "invoice_incomplete")
	wantErrorPointers(t, body, want)
}

func (s dbServer) xrechnungMessages(t *testing.T, id string) int {
	t.Helper()
	return s.count(t, `select count(*) from pgmq.q_write_xrechnung where message->>'invoice_id' = $1`, id)
}

// Criterion 3: a tenant and a customer that have what § 14 UStG asks for, but
// not what an XRechnung needs. Everything is listed at once, no number is
// used, and the same request succeeds once the data is there.
func TestIssueNeedsWhatAnXRechnungNeeds(t *testing.T) {
	s := newDBServer(t)
	c := s.germanTenant(t)
	s.exec(t, `update app.seller_profiles set contact_name = null, contact_phone = null, contact_email = null, iban = null
		where tenant_id = $1`, c.TenantID)
	cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
	s.exec(t, `update app.customers set email = null where id = $1`, cust)
	id := s.readyDraft(t, c, cust)

	s.wantIncomplete(t, c.Key, id, map[string]string{
		"/seller_profile/contact_name": "required", "/seller_profile/contact_phone": "required",
		"/seller_profile/contact_email": "required", "/seller_profile/iban": "required",
		"/customer/email": "required",
	})
	if n := s.count(t, `select count(*) from app.invoice_file_jobs where invoice_id = $1`, id); n != 0 {
		t.Errorf("%d file jobs after a failed issue", n)
	}

	s.completeSeller(t, c)
	s.exec(t, `update app.customers set email = 'eingang@kunde.example' where id = $1`, cust)
	if n := s.issueOK(t, c, id)["number"]; n != "1" {
		t.Errorf("number = %v, want 1: the failed issue must not use one", n)
	}
	s.wantStatuses(t, c.Key, id, "pdf pending", "xrechnung pending")
	if n := s.xrechnungMessages(t, id); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}
}

// Criterion 4: values that are there but that the validator rejects.
func TestIssueRefusesValuesAnXRechnungCannotHave(t *testing.T) {
	s := newDBServer(t)
	line := func(extra string) string {
		return `"lines":[{"name":"Consulting","quantity":"1","unit_price":"95.00","tax_rate":"19"` + extra + `}]`
	}
	for name, tc := range map[string]struct {
		profile, customer string // SQL assignments
		draft             string // JSON members
		want              map[string]string
	}{
		"iban check digits": {profile: `iban = 'DE00000000001234567890'`, want: map[string]string{"/seller_profile/iban": "invalid_value"}},
		"seller vat id":     {profile: `vat_id = '123456789'`, want: map[string]string{"/seller_profile/vat_id": "invalid_value"}},
		"customer vat id":   {customer: `vat_id = 'XX123'`, want: map[string]string{"/customer/vat_id": "invalid_value"}},
		"country":           {customer: `country_code = 'XX', established_in_de = true`, want: map[string]string{"/customer/country_code": "invalid_value"}},
		"blank city":        {customer: `city = ' '`, want: map[string]string{"/customer/city": "required"}},
		"unit code":         {draft: line(`,"unit_code":"ZZ9"`), want: map[string]string{"/lines/0/unit_code": "invalid_value"}},
		"skonto":            {draft: line("") + `,"payment_terms":"#SKONTO#TAGE=14#PROZENT=2#"`, want: map[string]string{"/payment_terms": "invalid_value"}},
		"line period": {
			draft: line(`,"period_start":"2026-09-30","period_end":"2026-11-01"`) + `,"supply_period_start":"2026-10-01","supply_period_end":"2026-10-31"`,
			want:  map[string]string{"/lines/0/period_start": "invalid_period", "/lines/0/period_end": "invalid_period"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := s.germanTenant(t)
			cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
			if tc.profile != "" {
				s.exec(t, `update app.seller_profiles set `+tc.profile+` where tenant_id = $1`, c.TenantID)
			}
			if tc.customer != "" {
				s.exec(t, `update app.customers set `+tc.customer+` where id = $1`, cust)
			}
			if tc.draft == "" {
				tc.draft = line("")
			}
			id := s.newInvoice(t, c, fmt.Sprintf(`{"customer_id":%q,"supply_date":"2026-10-30",%s}`, cust, tc.draft))["id"].(string)
			s.wantIncomplete(t, c.Key, id, tc.want)
		})
	}
}

// Criterion 5: only a supply between two businesses established in Germany
// needs an E-Rechnung. The others are issued without, and get an XRechnung
// when their data happens to be complete.
func TestWhoNeedsAnXRechnung(t *testing.T) {
	s := newDBServer(t)
	const address = `"address_line1":"Musterstraße 1","city":"Berlin","post_code":"10115"`
	for name, tc := range map[string]struct {
		customer string
		seller   string // SQL assignments
		needed   bool
	}{
		"business in Germany":              {customer: `"kind":"business","country_code":"DE"`, needed: true},
		"said to be established":           {customer: `"kind":"business","country_code":"AT","established_in_de":true`, needed: true},
		"country not given":                {customer: `"kind":"business"`, needed: true},
		"individual":                       {customer: `"kind":"individual","country_code":"DE"`},
		"business abroad":                  {customer: `"kind":"business","country_code":"AT"`},
		"German address, not established":  {customer: `"kind":"business","country_code":"DE","established_in_de":false`},
		"seller established in no Germany": {customer: `"kind":"business","country_code":"DE"`, seller: `country_code = 'AT'`},
	} {
		t.Run(name, func(t *testing.T) {
			c := s.germanTenant(t)
			if tc.seller != "" {
				s.exec(t, `update app.seller_profiles set `+tc.seller+` where tenant_id = $1`, c.TenantID)
			}
			cust := s.newCustomer(t, c, `{"name":"Beispiel",`+address+`,`+tc.customer+`}`)["id"].(string)
			id := s.readyDraft(t, c, cust)
			if tc.needed {
				want := map[string]string{"/customer/email": "required"}
				if !strings.Contains(tc.customer, "country_code") {
					want["/customer/country_code"] = "required"
				}
				s.wantIncomplete(t, c.Key, id, want)
			} else {
				s.issueOK(t, c, id)
				s.wantStatuses(t, c.Key, id, "pdf pending")
			}
			s.exec(t, `update app.customers set email = 'eingang@kunde.example', country_code = coalesce(country_code, 'DE') where id = $1`, cust)
			complete := s.readyDraft(t, c, cust)
			s.issueOK(t, c, complete)
			s.wantStatuses(t, c.Key, complete, "pdf pending", "xrechnung pending")
		})
	}
}

// Criterion 6: a void is never refused for a missing field, because the
// parties of the original cannot be completed any more.
func TestVoidDoesNotNeedAnXRechnung(t *testing.T) {
	s := newDBServer(t)
	c := s.germanTenant(t)
	void := func(id string) string {
		return s.voidOK(t, c, id)["id"].(string)
	}
	cust := s.newCustomer(t, c, privateCustomerJSON)["id"].(string)
	without := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	// A new document for this customer would now be refused.
	s.exec(t, `update app.customers set kind = 'business' where id = $1`, cust)
	s.wantIncomplete(t, c.Key, s.readyDraft(t, c, cust), map[string]string{"/customer/email": "required"})
	s.wantStatuses(t, c.Key, void(without), "pdf pending")

	// The other way round: the original had everything, the profile has not.
	s.exec(t, `update app.customers set email = 'eingang@kunde.example' where id = $1`, cust)
	with := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	s.exec(t, `update app.customers set email = null where id = $1`, cust)
	s.wantStatuses(t, c.Key, void(with), "pdf pending", "xrechnung pending")
}

// Criteria 8 and 11: the drain writes the XML of the issued document, once,
// and GET /files says what its generator was checked with.
func TestDrainWritesTheXRechnung(t *testing.T) {
	s := newFileServer(t, "")
	c := s.germanTenant(t)
	cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
	invoice := s.issueOK(t, c, s.readyDraft(t, c, cust))
	id := invoice["id"].(string)
	// The file shows the parties as they were at issue.
	s.exec(t, `update app.customers set email = 'neu@kunde.example', name = 'Anders GmbH' where id = $1`, cust)
	s.exec(t, `update app.seller_profiles set contact_name = 'Anders' where tenant_id = $1`, c.TenantID)

	if r := s.drain(t); r["write_xrechnung"].Done != 1 || r["render_pdf"].Done != 1 {
		t.Fatalf("drain = %+v; log: %s", r, s.logs)
	}
	s.wantStatuses(t, c.Key, id, "pdf ready", "xrechnung ready")
	files := s.files(t, c.Key, id)
	if len(files) != 2 {
		t.Fatalf("files = %+v", files)
	}
	pdf, xml := files[0], files[1]
	if xml.Kind != "xrechnung" || xml.ContentType != "application/xml" {
		t.Errorf("file = %+v", xml)
	}
	if !strings.Contains(xml.URL, "/"+id+"/xrechnung/"+xml.SHA256+".xml") {
		t.Errorf("the URL does not name the document, kind, and hash: %s", xml.URL)
	}
	body := string(download(t, xml.URL))
	for _, want := range []string{
		"xrechnung_3.0</ram:ID>", "<ram:ID>" + invoice["number"].(string) + "</ram:ID>", "<ram:TypeCode>380</ram:TypeCode>",
		"<ram:GrandTotalAmount>" + invoice["tax_inclusive_total"].(string) + "</ram:GrandTotalAmount>",
		"<ram:PersonName>Erika Muster</ram:PersonName>", `<ram:URIID schemeID="EM">rechnung@seller.example</ram:URIID>`,
		"<ram:Name>Beispiel Handels GmbH</ram:Name>", `<ram:URIID schemeID="EM">eingang@kunde.example</ram:URIID>`,
		"<ram:IBANID>DE79000000001234567890</ram:IBANID>", "<ram:BuyerReference>-</ram:BuyerReference>",
		"<ram:Name>Consulting, October</ram:Name>", "<ram:Name>Technical book</ram:Name>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the XML lacks %s", want)
		}
	}
	if len(pdf.CheckedWith) != 3 || len(xml.CheckedWith) != 1 || !strings.HasPrefix(xml.CheckedWith[0], "KoSIT validator ") {
		t.Errorf("generator checked with: pdf %q, xrechnung %q", pdf.CheckedWith, xml.CheckedWith)
	}

	// A repeated message leaves the file alone.
	s.exec(t, `select pgmq.send('write_xrechnung', jsonb_build_object('tenant_id', $1::text, 'invoice_id', $2::text))`, c.TenantID, id)
	if r := s.drain(t)["write_xrechnung"]; r.Done != 1 {
		t.Errorf("second drain = %+v", r)
	}
	if n := s.count(t, `select count(*) from app.invoice_files where invoice_id = $1`, id); n != 2 {
		t.Errorf("%d files, want 2", n)
	}
}

// Criterion 8: every type of document has an XRechnung, and one that refers
// to an earlier invoice names it.
func TestEveryDocumentTypeGetsAnXRechnung(t *testing.T) {
	s := newFileServer(t, "")
	c := s.germanTenant(t)
	cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
	issue := func(body string) string {
		return s.issueOK(t, c, s.newInvoice(t, c, body)["id"].(string))["id"].(string)
	}
	first := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string) // 1
	corrected := issue(fmt.Sprintf(`{"document_type":"corrected_invoice","preceding_invoice_id":%q,"supply_date":"2026-10-30","lines":%s}`, first, deLines))
	credit := issue(fmt.Sprintf(`{"document_type":"credit_note","preceding_invoice_id":%q,"supply_date":"2026-10-30",`+
		`"lines":[{"name":"Discount","quantity":"1","unit_price":"50.00","tax_rate":"19"}]}`, corrected)) // 3, for 2
	other := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string) // 4
	void := s.voidOK(t, c, other)["id"].(string)                      // 5
	s.drain(t)
	for _, tc := range []struct{ id, code, preceding string }{
		{first, "380", ""}, {corrected, "384", "1"}, {credit, "381", "2"}, {void, "381", "4"},
	} {
		files := s.files(t, c.Key, tc.id)
		if len(files) != 2 {
			t.Fatalf("%s: files = %+v; log: %s", tc.code, files, s.logs)
		}
		body := string(download(t, files[1].URL))
		if !strings.Contains(body, "<ram:TypeCode>"+tc.code+"</ram:TypeCode>") {
			t.Errorf("%s: another type code", tc.code)
		}
		if got := strings.Contains(body, "<ram:InvoiceReferencedDocument>"); got != (tc.preceding != "") {
			t.Errorf("%s: names a preceding invoice: %v", tc.code, got)
		}
		if tc.preceding != "" && !strings.Contains(body, "<ram:IssuerAssignedID>"+tc.preceding+"</ram:IssuerAssignedID>") {
			t.Errorf("%s: does not name invoice %s", tc.code, tc.preceding)
		}
	}
}

// Criterion 9: each kind has its own queue, attempts, and status.
func TestFilesDoNotHoldEachOtherUp(t *testing.T) {
	issued := func(s dbServer) (admin.Created, string) {
		c := s.germanTenant(t)
		cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
		return c, s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	}
	t.Run("pdf fails", func(t *testing.T) {
		s := newFileServer(t, filepath.Join(t.TempDir(), "no-typst"))
		c, id := issued(s)
		s.drain(t)
		s.wantStatuses(t, c.Key, id, "pdf pending", "xrechnung ready")
	})
	t.Run("xrechnung fails", func(t *testing.T) {
		s := newFileServer(t, "")
		c, id := issued(s)
		s.exec(t, `update pgmq.q_write_xrechnung set read_ct = 5 where message->>'invoice_id' = $1`, id)
		s.drain(t)
		s.wantStatuses(t, c.Key, id, "pdf ready", "xrechnung failed")

		// The operator's command of ADR 0019 makes it again.
		if files, err := admin.RequeueFiles(t.Context(), s.admin, new(uuid.MustParse(id))); err != nil || len(files) != 1 {
			t.Fatalf("requeued %v, %v", files, err)
		}
		s.drain(t)
		s.wantStatuses(t, c.Key, id, "pdf ready", "xrechnung ready")
	})
}

// Criterion 7: Japan has no XRechnung. That it needs nothing new to issue is
// in TestIssueIncomplete.
func TestJapanHasNoXRechnung(t *testing.T) {
	s := newFileServer(t, "")
	c := s.tenant(t, "JP")
	// Data that would do for an XRechnung, so nothing but the jurisdiction decides.
	s.completeSeller(t, c)
	cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
	id := s.issueOK(t, c, s.newInvoice(t, c, fmt.Sprintf(
		`{"customer_id":%q,"supply_date":"2026-10-30","lines":[{"name":"Tea","quantity":"1","unit_price":"1000","tax_rate":"8"}]}`, cust))["id"].(string))["id"].(string)
	s.drain(t)
	s.wantStatuses(t, c.Key, id, "pdf ready")
	files := s.files(t, c.Key, id)
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	if strings.Contains(string(download(t, files[0].URL)), "factur-x") {
		t.Error("the Japanese PDF carries an XML")
	}
	if got := files[0].CheckedWith; !slices.Equal(got, []string{"veraPDF 1.30.4, PDF/A-3b"}) {
		t.Errorf("generator checked with %q", got)
	}
}

// Criterion 12: the buyer's address for invoices is part of the document.
func TestBuyerEmailIsCopiedAtIssue(t *testing.T) {
	s := newDBServer(t)
	c := s.germanTenant(t)
	cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
	id := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	s.exec(t, `update app.customers set email = 'neu@kunde.example' where id = $1`, cust)
	req, resp := s.do(t, c.Key, "GET", "/v1/invoices/"+id, "")
	contracttest.ValidateResponse(t, req, resp)
	var got struct {
		Parties []map[string]any `json:"parties"`
	}
	decodeJSON(t, resp, &got)
	for _, p := range got.Parties {
		want := map[string]any{"seller": nil, "buyer": "eingang@kunde.example"}[p["role"].(string)]
		if p["email"] != want {
			t.Errorf("%s email = %v, want %v", p["role"], p["email"], want)
		}
	}
}

// Without Storage neither queue is read; without Typst the XML still is.
func TestXRechnungNeedsOnlyStorage(t *testing.T) {
	s := newFileServer(t, "")
	r := dbServer{h: New(Config{
		Logger: slog.New(slog.DiscardHandler), DB: dbtest.APIPool(t), Files: objstoretest.Store(t), DrainToken: testDrainToken,
	}), admin: s.admin, logs: s.logs}.drain(t)
	if _, ok := r[worker.XRechnungQueue]; !ok || len(r) != 1 {
		t.Errorf("queues read = %v, want only %s", r, worker.XRechnungQueue)
	}
}
