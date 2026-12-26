package httpserver

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// A NUL character is a mistake of the client in every operation that takes
// text, never a 500 from Postgres (ADR 0026, criterion 13).
func TestNULIsAClientError(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c, customer := s.billable(t, "DE")
	draft := s.readyDraft(t, c, customer)
	issued := s.issuedFor(t, c, customer, "")["id"].(string)

	for _, op := range []struct{ method, path, body, pointer string }{
		{"PUT", "/v1/seller-profile", `{"legal_name":"\u0000"}`, "/legal_name"},
		{"POST", "/v1/api-keys", `{"name":"\u0000"}`, "/name"},
		{"POST", "/v1/customers", `{"kind":"business","name":"\u0000"}`, "/name"},
		{"PATCH", "/v1/customers/" + customer, `{"city":"\u0000"}`, "/city"},
		{"POST", "/v1/invoices", `{"customer_id":"` + customer +
			`","lines":[{"name":"\u0000","quantity":"1","unit_price":"1","tax_rate":"19"}]}`, "/lines/0/name"},
		{"PATCH", "/v1/invoices/" + draft, `{"note":"\u0000"}`, "/note"},
		{"POST", "/v1/invoices/" + issued + "/payments", `{"amount":"1","paid_on":"2026-11-20","method":"\u0000"}`, "/method"},
		{"POST", "/v1/invoices/" + issued + "/void", `{"reason":"\u0000"}`, "/reason"},
	} {
		headers := map[string]string{"If-Match": "*", "Content-Type": "application/json"}
		switch op.method {
		case "POST":
			headers = map[string]string{"Idempotency-Key": uuid.NewString()}
		case "PATCH":
			headers["Content-Type"] = "application/merge-patch+json"
		}
		req, resp := s.send(t, c.Key, op.method, op.path, op.body, headers)
		wantFieldErrors(t, req, resp, map[string]string{op.pointer: "invalid_value"})
	}
	for _, path := range []string{"/v1/customers?external_ref=%00", "/v1/customers?external_ref=%ff", "/v1/invoices?cursor=%00"} {
		req, resp := s.send(t, c.Key, "GET", path, "", nil)
		wantProblem(t, req, resp, http.StatusBadRequest, "bad_request")
	}
}
