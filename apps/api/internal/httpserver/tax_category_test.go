package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/contracttest"
)

// Tests for lines without VAT (ADR 0024). "Criterion n" refers to the
// acceptance criteria listed there.

// businessJSON is a German business customer that VAT can be shifted to.
const businessJSON = `{"kind":"business","name":"Beispiel Bau GmbH","address_line1":"Musterstraße 1","city":"Berlin",` +
	`"post_code":"10115","country_code":"DE","vat_id":"DE111111111","email":"eingang@kunde.example"}`

// lineIn is one line of 100.00 in a tax category.
func lineIn(category, rate string) string {
	return fmt.Sprintf(`{"name":"Work","quantity":"1","unit_price":"100.00","tax_category":%q,"tax_rate":%q}`, category, rate)
}

func invoiceOn(date, customer, lines string) string {
	return fmt.Sprintf(`{"customer_id":%q,"supply_date":%q,"lines":[%s]}`, customer, date, lines)
}

func creditOn(date, original, lines string) string {
	return fmt.Sprintf(`{"document_type":"credit_note","preceding_invoice_id":%q,"supply_date":%q,"lines":[%s]}`, original, date, lines)
}

func (s dbServer) issuedInvoice(t *testing.T, c admin.Created, body string) string {
	t.Helper()
	return s.issueOK(t, c, s.newInvoice(t, c, body)["id"].(string))["id"].(string)
}

// Criteria 6 and 7: a German line under reverse charge has the rate 0 and no
// tax, next to taxed lines. Every other pair of category and rate is refused.
func TestReverseChargeDraft(t *testing.T) {
	s := newDBServer(t)
	de, jp := s.germanTenant(t), s.tenant(t, "JP")
	cust, jpCust := s.newCustomer(t, de, businessJSON)["id"].(string), s.customerID(t, jp)

	got := s.newInvoice(t, de, invoiceOn("2026-10-30", cust, lineIn("AE", "0")+","+lineIn("S", "19")))
	wantFields(t, got, map[string]any{"tax_total": "19.00", "tax_inclusive_total": "219.00"})
	want := []any{
		map[string]any{"tax_category": "AE", "tax_rate": "0", "taxable_amount": "100.00", "tax_amount": "0.00"},
		map[string]any{"tax_category": "S", "tax_rate": "19", "taxable_amount": "100.00", "tax_amount": "19.00"},
	}
	if !reflect.DeepEqual(got["tax_breakdown"], want) {
		t.Errorf("tax_breakdown = %v", got["tax_breakdown"])
	}

	for name, tc := range map[string]struct {
		c             admin.Created
		customer      string
		line          string
		pointer, code string
	}{
		"reverse charge at 19%": {de, cust, lineIn("AE", "19"), "/lines/0/tax_rate", "rate_not_valid"},
		"standard rate of 0":    {de, cust, lineIn("S", "0"), "/lines/0/tax_rate", "rate_not_valid"},
		"no category, 0%":       {de, cust, `{"name":"Work","quantity":"1","unit_price":"1","tax_rate":"0"}`, "/lines/0/tax_rate", "rate_not_valid"},
		"Japan":                 {jp, jpCust, `{"name":"Work","quantity":"1","unit_price":"1","tax_category":"AE","tax_rate":"0"}`, "/lines/0/tax_category", "not_allowed"},
	} {
		t.Run(name, func(t *testing.T) {
			req, resp := s.createInvoice(t, tc.c.Key, uuid.NewString(), invoiceOn("2026-10-30", tc.customer, tc.line))
			wantFieldErrors(t, req, resp, map[string]string{tc.pointer: tc.code})
		})
	}
}

// Criteria 8 and 9: only between two businesses established in Germany, and
// only when the buyer can be identified.
func TestWhoCanBeChargedInReverse(t *testing.T) {
	s := newDBServer(t)
	const address = `"address_line1":"Musterstraße 1","city":"Berlin","post_code":"10115","email":"eingang@kunde.example"`
	refused := map[string]string{"/lines/1/tax_category": "not_allowed"}
	for name, tc := range map[string]struct {
		customer string
		seller   string // SQL assignments
		want     map[string]string
	}{
		"business in Germany":  {customer: `"kind":"business","country_code":"DE","vat_id":"DE111111111"`},
		"legal registration":   {customer: `"kind":"business","country_code":"DE","legal_registration_id":"HRB 000000"`},
		"nothing to identify":  {customer: `"kind":"business","country_code":"DE"`, want: map[string]string{"/customer/vat_id": "required"}},
		"established here":     {customer: `"kind":"business","country_code":"AT","established_in_de":true,"vat_id":"ATU00000000"`},
		"business abroad":      {customer: `"kind":"business","country_code":"AT","vat_id":"ATU00000000"`, want: refused},
		"not established here": {customer: `"kind":"business","country_code":"DE","established_in_de":false,"vat_id":"DE111111111"`, want: refused},
		"individual":           {customer: `"kind":"individual","country_code":"DE"`, want: refused},
		"seller abroad":        {customer: `"kind":"business","country_code":"DE","vat_id":"DE111111111"`, seller: `country_code = 'AT'`, want: refused},
	} {
		t.Run(name, func(t *testing.T) {
			c := s.germanTenant(t)
			if tc.seller != "" {
				s.exec(t, `update app.seller_profiles set `+tc.seller+` where tenant_id = $1`, c.TenantID)
			}
			cust := s.newCustomer(t, c, `{"name":"Beispiel",`+address+`,`+tc.customer+`}`)["id"].(string)
			id := s.newInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("S", "19")+","+lineIn("AE", "0")))["id"].(string)
			if tc.want != nil {
				s.wantIncomplete(t, c.Key, id, tc.want)
				return
			}
			s.issueOK(t, c, id)
			s.wantStatuses(t, c.Key, id, "pdf pending", "xrechnung pending")
		})
	}
}

// Criterion 12: a German credit note takes back what was charged, so it has
// the categories of the invoice it credits and no other. What the customer is
// now does not matter.
func TestGermanCreditNoteKeepsTheCategories(t *testing.T) {
	s := newDBServer(t)
	c := s.germanTenant(t)
	cust := s.newCustomer(t, c, businessJSON)["id"].(string)
	reverse := s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("AE", "0")))
	taxed := s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("S", "19")))
	both := s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("S", "19")+","+lineIn("AE", "0")))
	toVoid := s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("AE", "0")))

	for name, tc := range map[string]struct {
		original, line string
		refused        bool
	}{
		"VAT back that was not charged": {reverse, lineIn("S", "19"), true},
		"no VAT back that was charged":  {taxed, lineIn("AE", "0"), true},
		"reverse charge back":           {reverse, lineIn("AE", "0"), false},
		"one of two":                    {both, lineIn("AE", "0"), false},
	} {
		req, resp := s.createInvoice(t, c.Key, uuid.NewString(), creditOn("2026-10-30", tc.original, tc.line))
		if tc.refused {
			wantFieldErrors(t, req, resp, map[string]string{"/lines/0/tax_category": "not_allowed"})
		} else if resp.StatusCode != http.StatusCreated {
			t.Errorf("%s: %d %s", name, resp.StatusCode, readAll(t, resp))
		}
	}

	s.exec(t, `update app.customers set country_code = 'AT' where id = $1`, cust)
	credit := s.newInvoice(t, c, creditOn("2026-10-30", both, lineIn("AE", "0")))["id"].(string)
	wantFields(t, s.issueOK(t, c, credit), map[string]any{"tax_total": "0.00", "tax_inclusive_total": "100.00"})
	wantFields(t, s.voidOK(t, c, toVoid), map[string]any{"tax_total": "0.00", "tax_inclusive_total": "100.00"})
}

// Criterion 13: the seller declares from when until when it is a small
// business.
func TestSmallBusinessProfile(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	for _, tc := range []struct{ from, until string }{
		{`"2025-01-01"`, `null`},
		{`"2025-01-01"`, `"2026-12-31"`},
		{`"2025-01-01"`, `"2025-01-01"`}, // one day
		{`null`, `null`},
	} {
		req, resp := s.do(t, c.Key, "PUT", "/v1/seller-profile", `{"small_business_from":`+tc.from+`,"small_business_until":`+tc.until+`}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT %s to %s: %d; log: %s", tc.from, tc.until, resp.StatusCode, s.logs)
		}
		contracttest.ValidateResponse(t, req, resp)
		_, resp = s.do(t, c.Key, "GET", "/v1/seller-profile", "")
		var got map[string]json.RawMessage
		decodeJSON(t, resp, &got)
		if string(got["small_business_from"]) != tc.from || string(got["small_business_until"]) != tc.until {
			t.Errorf("read back %s to %s, want %s to %s", got["small_business_from"], got["small_business_until"], tc.from, tc.until)
		}
	}
	for body, want := range map[string]map[string]string{
		`{"small_business_until":"2026-12-31"}`:                                    {"/small_business_from": "required"},
		`{"small_business_from":"2026-01-02","small_business_until":"2026-01-01"}`: {"/small_business_until": "invalid_period"},
	} {
		req, resp := s.do(t, c.Key, "PUT", "/v1/seller-profile", body)
		wantFieldErrors(t, req, resp, want)
	}
}

// smallBusiness is a German tenant that is a small business from from to
// until, which are dates in SQL or null.
func (s dbServer) smallBusiness(t *testing.T, from, until string) admin.Created {
	t.Helper()
	c := s.germanTenant(t)
	s.declareSmallBusiness(t, c, from, until)
	return c
}

func (s dbServer) declareSmallBusiness(t *testing.T, c admin.Created, from, until string) {
	t.Helper()
	s.exec(t, `update app.seller_profiles set small_business_from = `+from+`, small_business_until = `+until+` where tenant_id = $1`, c.TenantID)
}

// Criteria 14, 15, and 16: on the days the seller is a small business it
// charges no VAT at all, and on every other day nobody may use its exemption.
// The day of supply decides.
func TestSmallBusinessChargesNoVAT(t *testing.T) {
	s := newDBServer(t)
	c := s.smallBusiness(t, `'2026-02-01'`, `'2026-10-31'`)
	cust := s.newCustomer(t, c, businessJSON)["id"].(string)
	never := s.germanTenant(t)
	open := s.smallBusiness(t, `'2025-01-01'`, `null`)
	jp := s.tenant(t, "JP")

	on := func(day string) string { return `"supply_date":"` + day + `"` }
	period := func(from, to string) string {
		return `"supply_period_start":"` + from + `","supply_period_end":"` + to + `"`
	}
	exempt, taxed, reverse := lineIn("E", "0"), lineIn("S", "19"), lineIn("AE", "0")
	refused := map[string]string{"/lines/0/tax_category": "not_allowed"}
	changes := map[string]string{"/supply_period_end": "invalid_period"}
	for name, tc := range map[string]struct {
		c           admin.Created
		when, lines string
		want        map[string]string
	}{
		"day before":            {c, on("2026-01-31"), taxed, nil},
		"day before, exempt":    {c, on("2026-01-31"), exempt, refused},
		"first day":             {c, on("2026-02-01"), exempt, nil},
		"first day, taxed":      {c, on("2026-02-01"), taxed, refused},
		"last day":              {c, on("2026-10-31"), exempt, nil},
		"last day, taxed":       {c, on("2026-10-31"), taxed, refused},
		"day after":             {c, on("2026-11-01"), taxed, nil},
		"day after, exempt":     {c, on("2026-11-01"), exempt, refused},
		"reverse charge":        {c, on("2026-05-01"), reverse, refused},
		"exempt and taxed":      {c, on("2026-05-01"), exempt + "," + taxed, map[string]string{"/lines/1/tax_category": "not_allowed"}},
		"exempt at 19%":         {c, on("2026-05-01"), lineIn("E", "19"), map[string]string{"/lines/0/tax_rate": "rate_not_valid"}},
		"never small":           {never, on("2026-05-01"), exempt, refused},
		"still small":           {open, on("2026-12-01"), exempt, nil},
		"Japan":                 {jp, on("2026-05-01"), exempt, refused},
		"period before":         {c, period("2026-01-01", "2026-01-31"), taxed, nil},
		"period inside":         {c, period("2026-02-01", "2026-10-31"), exempt, nil},
		"period after":          {c, period("2026-11-01", "2026-11-30"), taxed, nil},
		"period over the start": {c, period("2026-01-31", "2026-02-01"), exempt, changes},
		"period over the end":   {c, period("2026-10-31", "2026-11-01"), taxed, changes},
		"a day in the period":   {c, on("2026-10-31") + "," + period("2026-10-01", "2026-11-30"), exempt, nil},
	} {
		t.Run(name, func(t *testing.T) {
			customer := cust
			if tc.c != c {
				customer = s.customerID(t, tc.c)
			}
			req, resp := s.createInvoice(t, tc.c.Key, uuid.NewString(), `{"customer_id":"`+customer+`",`+tc.when+`,"lines":[`+tc.lines+`]}`)
			if tc.want != nil {
				wantFieldErrors(t, req, resp, tc.want)
			} else if resp.StatusCode != http.StatusCreated {
				t.Errorf("%d %s", resp.StatusCode, readAll(t, resp))
			}
		})
	}

	// Moving the supply date out of the time as a small business.
	inv := s.newInvoice(t, c, invoiceOn("2026-10-31", cust, exempt))
	wantFields(t, inv, map[string]any{"tax_total": "0.00", "tax_inclusive_total": "100.00"})
	id := inv["id"].(string)
	_, get := s.do(t, c.Key, "GET", "/v1/invoices/"+id, "")
	req, resp := s.patchInvoice(t, c.Key, id, get.Header.Get("ETag"), `{"supply_date":"2026-11-01"}`)
	wantFieldErrors(t, req, resp, map[string]string{"/supply_date": "not_allowed"})

	// The status is read again at issue: it may have changed since the draft.
	s.declareSmallBusiness(t, c, `'2026-02-01'`, `'2026-10-30'`)
	s.wantIncomplete(t, c.Key, id, refused)
	s.declareSmallBusiness(t, c, `'2026-02-01'`, `'2026-10-31'`)
	s.issueOK(t, c, id)
}

// Criterion 17: a small business may send any kind of invoice, so data that
// only an XRechnung needs never stops it. It gets the file when the data is
// complete. What the law asks of its invoices is still required.
func TestSmallBusinessNeedsNoXRechnung(t *testing.T) {
	s := newDBServer(t)
	c := s.smallBusiness(t, `'2025-01-01'`, `null`)
	cust := s.newCustomer(t, c, businessJSON)["id"].(string)
	s.wantStatuses(t, c.Key, s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("E", "0"))), "pdf pending", "xrechnung pending")

	s.exec(t, `update app.seller_profiles set contact_phone = null, iban = null where tenant_id = $1`, c.TenantID)
	s.wantStatuses(t, c.Key, s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("E", "0"))), "pdf pending")

	s.exec(t, `update app.seller_profiles set vat_id = null, tax_number = null where tenant_id = $1`, c.TenantID)
	id := s.newInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("E", "0")))["id"].(string)
	s.wantIncomplete(t, c.Key, id, map[string]string{"/seller_profile/vat_id": "required"})
}

// Criterion 19: what was invoiced without VAT is credited and voided without
// VAT, also when the seller is no small business any more.
func TestCreditAfterTheTimeAsASmallBusiness(t *testing.T) {
	s := newDBServer(t)
	c := s.smallBusiness(t, `'2025-01-01'`, `null`)
	cust := s.newCustomer(t, c, businessJSON)["id"].(string)
	first := s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("E", "0")))
	second := s.issuedInvoice(t, c, invoiceOn("2026-10-30", cust, lineIn("E", "0")))
	s.declareSmallBusiness(t, c, `'2025-01-01'`, `'2026-10-31'`)

	req, resp := s.createInvoice(t, c.Key, uuid.NewString(), creditOn("2026-11-15", first, lineIn("S", "19")))
	wantFieldErrors(t, req, resp, map[string]string{"/lines/0/tax_category": "not_allowed"})
	untaxed := map[string]any{"tax_total": "0.00", "tax_inclusive_total": "100.00"}
	credit := s.newInvoice(t, c, creditOn("2026-11-15", first, lineIn("E", "0")))["id"].(string)
	wantFields(t, s.issueOK(t, c, credit), untaxed)
	wantFields(t, s.voidOK(t, c, second), untaxed)
}
