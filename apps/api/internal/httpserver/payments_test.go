package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
)

// Tests for payments (ADR 0025). "Criterion n" refers to the acceptance
// criteria listed there.

// billable is a tenant that can issue invoices to one customer.
func (s dbServer) billable(t *testing.T, jurisdiction string) (admin.Created, string) {
	t.Helper()
	c := s.tenant(t, jurisdiction)
	s.completeSeller(t, c)
	return c, s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
}

// issuedFor issues an invoice of one line without a fraction: net 100, so
// 119.00 EUR or 110 JPY. extra adds members to the draft.
func (s dbServer) issuedFor(t *testing.T, c admin.Created, cust, extra string) invoiceResp {
	t.Helper()
	rate := "19"
	if s.count(t, `select count(*) from app.tenants where id = $1 and jurisdiction = 'JP'`, c.TenantID) == 1 {
		rate = "10"
	}
	return s.issueOK(t, c, s.newInvoice(t, c, fmt.Sprintf(
		`{"customer_id":%q,"supply_date":"2026-10-30","lines":[{"name":"Work","quantity":"1","unit_price":"100","tax_rate":%q}]%s}`,
		cust, rate, extra))["id"].(string))
}

// waitABit gives a concurrent request the time to do what a missing lock
// would let it do.
func waitABit() { time.Sleep(300 * time.Millisecond) }

func paymentJSON(amount string) string {
	return fmt.Sprintf(`{"amount":%q,"paid_on":"2026-11-20"}`, amount)
}

func (s dbServer) pay(t *testing.T, c admin.Created, invoice, body string) jsonObject {
	t.Helper()
	got, _ := s.call(t, c.Key, "POST", "/v1/invoices/"+invoice+"/payments", body, uuid.NewString(), http.StatusCreated)
	return got
}

func (s dbServer) payReq(t *testing.T, key, invoice, body string) (*http.Request, *http.Response) {
	t.Helper()
	return s.send(t, key, "POST", "/v1/invoices/"+invoice+"/payments", body, map[string]string{"Idempotency-Key": uuid.NewString()})
}

func (s dbServer) payments(t *testing.T, c admin.Created, invoice string) []any {
	t.Helper()
	got, _ := s.call(t, c.Key, "GET", "/v1/invoices/"+invoice+"/payments", "", "", http.StatusOK)
	return got["data"].([]any)
}

// paymentState is what a client reads from the invoice.
func (s dbServer) paymentState(t *testing.T, c admin.Created, invoice string) string {
	t.Helper()
	got, _ := s.call(t, c.Key, "GET", "/v1/invoices/"+invoice, "", "", http.StatusOK)
	return fmt.Sprintf("%v %v of %v, %v", got["status"], got["amount_paid"], got["amount_due"], got["payment_status"])
}

func (s dbServer) wantPaymentState(t *testing.T, c admin.Created, invoice, want string) {
	t.Helper()
	if got := s.paymentState(t, c, invoice); got != want {
		t.Errorf("invoice is %q, want %q", got, want)
	}
}

func (s dbServer) paidEvents(t *testing.T, invoice string) int {
	t.Helper()
	return s.count(t, `select count(*) from app.events where subject_id = $1 and type = 'invoice.paid'`, invoice)
}

// Criteria 1 and 2.
func TestPaymentsMakeAnInvoicePaid(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)
	if got := s.payments(t, c, id); len(got) != 0 {
		t.Errorf("payments before the first one = %v", got)
	}

	body := `{"amount":"100","paid_on":"2026-11-20","method":"bank_transfer","external_ref":"statement-7/3"}`
	path := "/v1/invoices/" + id + "/payments"
	first, _ := s.call(t, c.Key, "POST", path, body, "pay-1", http.StatusCreated)
	wantFields(t, first, jsonObject{
		"invoice_id": id, "amount": "100.00", "paid_on": "2026-11-20", "method": "bank_transfer", "external_ref": "statement-7/3",
	})
	s.wantPaymentState(t, c, id, "issued 100.00 of 119.00, partially_paid")
	if n := s.paidEvents(t, id); n != 0 {
		t.Errorf("%d invoice.paid events for a part of the amount", n)
	}

	// A retry after a timeout records nothing.
	again, resp := s.call(t, c.Key, "POST", path, body, "pay-1", http.StatusCreated)
	if resp.Header.Get("Idempotent-Replayed") != "true" || again["id"] != first["id"] {
		t.Errorf("repeat = %v, %v", again, resp.Header)
	}

	second := s.pay(t, c, id, paymentJSON("19.00"))
	wantFields(t, second, jsonObject{"amount": "19.00", "method": nil, "external_ref": nil})
	s.wantPaymentState(t, c, id, "issued 119.00 of 119.00, paid")
	if got := s.payments(t, c, id); !reflect.DeepEqual(got, []any{first, second}) {
		t.Errorf("payments = %v, want the first and then the second", got)
	}

	if ev := s.events(t, id); !reflect.DeepEqual(ev, []string{"invoice.issued", "invoice.paid"}) {
		t.Errorf("events = %v", ev)
	}
	var payload map[string]any
	if err := s.admin.QueryRow(t.Context(), `select payload from app.events where subject_id = $1 and type = 'invoice.paid'`, id).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	wantFields(t, payload["data"].(map[string]any), jsonObject{"id": id, "status": "issued", "amount_due": "119.00", "amount_paid": "119.00"})

	for _, p := range []jsonObject{first, second} {
		if got := s.audits(t, p["id"].(string)); got != "api_key payment.record {}" {
			t.Errorf("audit = %q", got)
		}
	}
	if strings.Contains(s.logs.String(), "statement-7/3") {
		t.Error("the log has the payment's reference")
	}
}

// Criterion 2: the event goes out like the others.
func TestPaidEventIsDelivered(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	invoice, _ := s.issueInvoice(t, sub)
	s.pay(t, sub.Created, invoice, paymentJSON("1173.19"))
	s.deliver(t)

	var types []string
	for _, r := range rcv.requests() {
		if !r.verifies(t, sub.secret) {
			t.Error("the signature is wrong")
		}
		var ev struct{ Type string }
		if err := json.Unmarshal(r.body, &ev); err != nil {
			t.Fatal(err)
		}
		types = append(types, ev.Type)
	}
	if len(types) != 2 || !strings.Contains(strings.Join(types, " "), "invoice.paid") {
		t.Errorf("received %v, want invoice.issued and invoice.paid", types)
	}
}

// Criterion 2: two payments at the same time cannot both miss that the
// invoice becomes paid, and cannot both report it.
func TestConcurrentPaymentsReportPaidOnce(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	for range 5 {
		id := s.issuedFor(t, c, cust, "")["id"].(string)
		var wg sync.WaitGroup
		for range 7 { // the sixth payment completes 119.00
			wg.Go(func() {
				if _, resp := s.payReq(t, c.Key, id, paymentJSON("20.00")); resp.StatusCode != http.StatusCreated {
					t.Errorf("payment: %d %s", resp.StatusCode, readAll(t, resp))
				}
			})
		}
		wg.Wait()
		if n := s.paidEvents(t, id); n != 1 {
			t.Errorf("%d invoice.paid events, want 1", n)
		}
		s.wantPaymentState(t, c, id, "issued 140.00 of 119.00, paid")
	}
}

// Criterion 2, without luck: the second payment starts while the first one
// has read the invoice and not yet written.
func TestPaymentWaitsForAnotherOne(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)

	var other sync.WaitGroup
	racing := s.interrupted(t, "InsertPayment", func() {
		other.Go(func() {
			if _, resp := s.payReq(t, c.Key, id, paymentJSON("60.00")); resp.StatusCode != http.StatusCreated {
				t.Errorf("second payment: %d %s", resp.StatusCode, readAll(t, resp))
			}
		})
		waitABit()
	})
	if _, resp := racing.payReq(t, c.Key, id, paymentJSON("60.00")); resp.StatusCode != http.StatusCreated {
		t.Fatalf("first payment: %d %s", resp.StatusCode, readAll(t, resp))
	}
	other.Wait()
	if n := s.paidEvents(t, id); n != 1 {
		t.Errorf("%d invoice.paid events, want 1", n)
	}
}

// Criterion 3.
func TestOverpaymentIsRecorded(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)
	s.pay(t, c, id, paymentJSON("119.01"))
	s.wantPaymentState(t, c, id, "issued 119.01 of 119.00, paid")
	s.pay(t, c, id, paymentJSON("119.00")) // the customer paid twice
	s.wantPaymentState(t, c, id, "issued 238.01 of 119.00, paid")
	if n := s.paidEvents(t, id); n != 1 {
		t.Errorf("%d invoice.paid events, want 1", n)
	}

	// The sum must stay an amount that the API can write.
	req, resp := s.payReq(t, c.Key, id, paymentJSON("9999999999999999.99"))
	wantFieldErrors(t, req, resp, map[string]string{"/amount": "out_of_range"})
	s.wantPaymentState(t, c, id, "issued 238.01 of 119.00, paid")
}

// Criterion 4.
func TestPaymentValidation(t *testing.T) {
	s := newDBServer(t)
	de, deCust := s.billable(t, "DE")
	jp, jpCust := s.billable(t, "JP")
	deID, jpID := s.issuedFor(t, de, deCust, "")["id"].(string), s.issuedFor(t, jp, jpCust, "")["id"].(string)

	// Far enough apart that one of the two is always on another day than UTC.
	for _, tz := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago"} {
		s.exec(t, `update app.tenants set timezone = $2 where id = $1`, de.TenantID, tz)
		day := today(t, tz)
		s.pay(t, de, deID, fmt.Sprintf(`{"amount":"1","paid_on":%q}`, day.Format(time.DateOnly)))
		req, resp := s.payReq(t, de.Key, deID, fmt.Sprintf(`{"amount":"1","paid_on":%q}`, day.AddDate(0, 0, 1).Format(time.DateOnly)))
		wantFieldErrors(t, req, resp, map[string]string{"/paid_on": "out_of_range"})
	}
	// Before the issue date: the money can be there before the invoice.
	s.pay(t, de, deID, `{"amount":"1","paid_on":"2026-01-02"}`)
	s.wantPaymentState(t, de, deID, "issued 3.00 of 119.00, partially_paid")

	for _, tt := range []struct {
		c      admin.Created
		id     string
		body   string
		fields map[string]string
	}{
		{de, deID, paymentJSON("0.00"), map[string]string{"/amount": "must_be_positive"}},
		{de, deID, paymentJSON("-5.00"), map[string]string{"/amount": "invalid_format"}},
		{de, deID, paymentJSON("1.001"), map[string]string{"/amount": "invalid_format"}},
		{jp, jpID, paymentJSON("10.5"), map[string]string{"/amount": "too_many_decimals"}},
		{jp, jpID, `{"amount":"0","paid_on":"2999-01-01"}`, map[string]string{"/amount": "must_be_positive", "/paid_on": "out_of_range"}},
		{de, deID, `{"amount":"1.00"}`, map[string]string{"/paid_on": "required"}},
	} {
		req, resp := s.payReq(t, tt.c.Key, tt.id, tt.body)
		wantFieldErrors(t, req, resp, tt.fields)
	}
	if got := s.payments(t, jp, jpID); len(got) != 0 {
		t.Errorf("a refused payment was recorded: %v", got)
	}
	if got := s.pay(t, jp, jpID, paymentJSON("110")); got["amount"] != "110" {
		t.Errorf("yen payment = %v", got)
	}
	s.wantPaymentState(t, jp, jpID, "issued 110 of 110, paid")
}

// Criterion 5.
func TestWhatCannotBePaid(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	other := s.tenant(t, "DE")
	refused := func(what, id string) {
		t.Helper()
		req, resp := s.payReq(t, c.Key, id, paymentJSON("1.00"))
		wantProblem(t, req, resp, http.StatusConflict, "payment_not_allowed")
		if got := s.payments(t, c, id); len(got) != 0 {
			t.Errorf("%s has payments: %v", what, got)
		}
	}
	refused("a draft", s.readyDraft(t, c, cust))

	voided := s.issuedFor(t, c, cust, "")["id"].(string)
	creditNote := s.voidOK(t, c, voided)["id"].(string)
	refused("a voided invoice", voided)
	refused("a credit note", creditNote)

	original := s.issuedFor(t, c, cust, "")["id"].(string)
	correction := s.issueOK(t, c, s.newInvoice(t, c, fmt.Sprintf(
		`{"document_type":"corrected_invoice","preceding_invoice_id":%q,"supply_date":"2026-10-30","lines":%s}`, original, deLines))["id"].(string))
	refused("a corrected invoice's original", original)
	s.pay(t, c, correction["id"].(string), paymentJSON("1173.19"))
	s.wantPaymentState(t, c, correction["id"].(string), "issued 1173.19 of 1173.19, paid")

	// Unknown, and another tenant's.
	for _, x := range []struct{ key, id string }{{c.Key, uuid.NewString()}, {other.Key, correction["id"].(string)}} {
		req, resp := s.payReq(t, x.key, x.id, paymentJSON("1.00"))
		wantProblem(t, req, resp, http.StatusNotFound, "not_found")
		req, resp = s.send(t, x.key, "GET", "/v1/invoices/"+x.id+"/payments", "", nil)
		wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	}
}

// Criterion 5: a void that commits while a payment arrives wins; the payment
// sees it and is refused.
func TestPaymentDuringAVoid(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)
	racing := s.interrupted(t, "LockInvoices", func() { s.voidOK(t, c, id) })
	req, resp := racing.payReq(t, c.Key, id, paymentJSON("1.00"))
	wantProblem(t, req, resp, http.StatusConflict, "payment_not_allowed")
}

// Criterion 6.
func TestVoidKeepsThePayments(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	for paid, status := range map[string]string{"19.00": "partially_paid", "119.00": "paid"} {
		id := s.issuedFor(t, c, cust, "")["id"].(string)
		p := s.pay(t, c, id, paymentJSON(paid))
		cn := s.voidOK(t, c, id)
		wantFields(t, cn, jsonObject{"tax_inclusive_total": "119.00", "amount_due": "119.00", "amount_paid": "0.00", "payment_status": nil})
		s.wantPaymentState(t, c, id, "voided "+paid+" of 119.00, "+status)
		if got := s.payments(t, c, id); !reflect.DeepEqual(got, []any{p}) {
			t.Errorf("payments after the void = %v, want %v", got, p)
		}
		// The event tells the client how much to give back.
		var amount string
		if err := s.admin.QueryRow(t.Context(), `select payload->'data'->>'amount_paid' from app.events
			where subject_id = $1 and type = 'invoice.voided'`, id).Scan(&amount); err != nil || amount != paid {
			t.Errorf("invoice.voided has amount_paid %q, %v; want %s", amount, err, paid)
		}
	}
}

// Criterion 6: a credit note is not a payment.
func TestCreditNoteDoesNotPay(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, "")["id"].(string)
	s.pay(t, c, id, paymentJSON("107.10"))
	s.issueOK(t, c, s.newInvoice(t, c, fmt.Sprintf(`{"document_type":"credit_note","preceding_invoice_id":%q,"supply_date":"2026-10-30",
		"lines":[{"name":"Discount","quantity":"1","unit_price":"10","tax_rate":"19"}]}`, id))["id"].(string))
	s.wantPaymentState(t, c, id, "issued 107.10 of 119.00, partially_paid")
	if n := s.paidEvents(t, id); n != 0 {
		t.Errorf("%d invoice.paid events", n)
	}
}

// Criterion 7.
func TestPrepaidAmountIsNotAPayment(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	id := s.issuedFor(t, c, cust, `,"prepaid_amount":"100.00"`)["id"].(string)
	s.wantPaymentState(t, c, id, "issued 0.00 of 19.00, unpaid")
	s.pay(t, c, id, paymentJSON("19.00"))
	s.wantPaymentState(t, c, id, "issued 19.00 of 19.00, paid")
	if n := s.paidEvents(t, id); n != 1 {
		t.Errorf("%d invoice.paid events, want 1", n)
	}
}

// Criterion 7: nothing left to pay at issue means paid at issue.
func TestInvoiceWithNothingDueIsPaidAtIssue(t *testing.T) {
	s := newDBServer(t)
	c, cust := s.billable(t, "DE")
	for prepaid, due := range map[string]string{"119.00": "0.00", "120.00": "-1.00"} {
		got := s.issuedFor(t, c, cust, fmt.Sprintf(`,"prepaid_amount":%q`, prepaid))
		id := got["id"].(string)
		wantFields(t, got, jsonObject{"amount_due": due, "amount_paid": "0.00", "payment_status": "paid"})
		if ev := s.events(t, id); !reflect.DeepEqual(ev, []string{"invoice.issued", "invoice.paid"}) {
			t.Errorf("prepaid %s: events = %v", prepaid, ev)
		}
		// Money that still arrives is recorded, and is no second event.
		s.pay(t, c, id, paymentJSON("5.00"))
		if n := s.paidEvents(t, id); n != 1 {
			t.Errorf("prepaid %s: %d invoice.paid events after a payment, want 1", prepaid, n)
		}
	}

	// A document over nothing: an invoice is paid, a credit note never is.
	free := s.issueOK(t, c, s.newInvoice(t, c, fmt.Sprintf(
		`{"customer_id":%q,"supply_date":"2026-10-30","lines":[{"name":"Sample","quantity":"1","unit_price":"0","tax_rate":"19"}]}`, cust))["id"].(string))
	if ev := s.events(t, free["id"].(string)); !reflect.DeepEqual(ev, []string{"invoice.issued", "invoice.paid"}) {
		t.Errorf("free sample: events = %v", ev)
	}
	cn := s.voidOK(t, c, free["id"].(string))
	if ev := s.events(t, cn["id"].(string)); !reflect.DeepEqual(ev, []string{"credit_note.issued"}) {
		t.Errorf("credit note over nothing: events = %v", ev)
	}
}
