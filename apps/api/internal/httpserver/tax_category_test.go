package httpserver

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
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
