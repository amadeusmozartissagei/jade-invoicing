package httpserver

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/api"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/problem"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

// handlers implements the generated strict interface, one method for each
// operation of the contract. Each one needs a route in registerV1, too
// (TestEveryOperationIsRouted).
type handlers struct {
	log         *slog.Logger
	files       *objstore.Store  // nil when Storage is not configured
	webhookKeys *webhook.Keyring // nil when JADE_WEBHOOK_KEYS is not set
}

// registerV1 routes the /v1 operations. Each one runs
//
//	authenticate → [idempotent, for POST | requireIfMatch, for draft PATCH and DELETE]
//	  → validateRequests → generated wrapper → handler
//
// so the handler gets a decoded, contract-valid request and the tenant's
// transaction in its context.
func registerV1(mux *http.ServeMux, cfg Config) {
	log, pool := cfg.Logger, cfg.DB
	h := &handlers{log: log, files: cfg.Files, webhookKeys: cfg.WebhookKeys}
	strict := api.NewStrictHandlerWithOptions(h, nil, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  bodyError,
		ResponseErrorHandlerFunc: responseError(log),
	})
	wrapper := &api.ServerInterfaceWrapper{Handler: strict, ErrorHandlerFunc: requestError}

	auth := authenticate(log, pool)
	validate := validateRequests(log)
	idem := idempotent(log)
	route := func(pattern string, h http.HandlerFunc) {
		if strings.HasPrefix(pattern, http.MethodPost+" ") {
			// Every POST needs an Idempotency-Key (ADR 0008, A3).
			mux.Handle(pattern, auth(idem(validate(h))))
			return
		}
		mux.Handle(pattern, auth(validate(h)))
	}
	// Drafts are edited and deleted with If-Match (ADR 0008, A4); a missing
	// one is a 428, answered before validation would call it a 400.
	routeIfMatch := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, auth(requireIfMatch(validate(h))))
	}

	warmContract()
	route("GET /v1/tenant", wrapper.GetTenant)
	route("GET /v1/seller-profile", wrapper.GetSellerProfile)
	route("PUT /v1/seller-profile", wrapper.PutSellerProfile)
	route("GET /v1/api-keys", wrapper.ListApiKeys)
	route("POST /v1/api-keys", wrapper.CreateApiKey)
	route("POST /v1/api-keys/{id}/revoke", wrapper.RevokeApiKey)
	route("GET /v1/number-series", wrapper.ListNumberSeries)
	route("POST /v1/number-series", wrapper.CreateNumberSeries)
	route("GET /v1/customers", wrapper.ListCustomers)
	route("POST /v1/customers", wrapper.CreateCustomer)
	route("GET /v1/customers/{id}", wrapper.GetCustomer)
	route("PATCH /v1/customers/{id}", wrapper.PatchCustomer)
	route("POST /v1/customers/{id}/erase", wrapper.EraseCustomer)
	route("GET /v1/customers/{id}/export", wrapper.ExportCustomer)
	route("GET /v1/invoices", wrapper.ListInvoices)
	route("POST /v1/invoices", wrapper.CreateInvoice)
	route("GET /v1/invoices/{id}", wrapper.GetInvoice)
	routeIfMatch("PATCH /v1/invoices/{id}", wrapper.PatchInvoice)
	routeIfMatch("DELETE /v1/invoices/{id}", wrapper.DeleteInvoice)
	route("POST /v1/invoices/{id}/issue", wrapper.IssueInvoice)
	route("POST /v1/invoices/{id}/void", wrapper.VoidInvoice)
	route("POST /v1/invoices/{id}/erase", wrapper.EraseInvoice)
	route("GET /v1/invoices/{id}/files", wrapper.ListInvoiceFiles)
	route("GET /v1/invoices/{id}/payments", wrapper.ListPayments)
	route("POST /v1/invoices/{id}/payments", wrapper.RecordPayment)
	route("GET /v1/webhook-endpoints", wrapper.ListWebhookEndpoints)
	route("POST /v1/webhook-endpoints", wrapper.CreateWebhookEndpoint)
	route("GET /v1/webhook-endpoints/{id}", wrapper.GetWebhookEndpoint)
	route("PATCH /v1/webhook-endpoints/{id}", wrapper.PatchWebhookEndpoint)
	route("POST /v1/webhook-endpoints/{id}/rotate-secret", wrapper.RotateWebhookSecret)
	route("GET /v1/webhook-endpoints/{id}/deliveries", wrapper.ListWebhookDeliveries)
	route("POST /v1/webhook-deliveries/{id}/redeliver", wrapper.RedeliverWebhook)
}

// requestError and bodyError answer a parameter or body that passed
// validation but not the generated decoding, which should not happen. The
// decoders' errors name Go types, so they are not passed on.
func requestError(w http.ResponseWriter, r *http.Request, _ error) {
	problem.Write(w, problem.New(problem.BadRequest, RequestID(r.Context()), "A path or query parameter could not be read."))
}

func bodyError(w http.ResponseWriter, r *http.Request, _ error) {
	problem.Write(w, problem.New(problem.BadRequest, RequestID(r.Context()), "The request body could not be decoded."))
}

// responseError answers a handler that returned an error: a 500 with no
// details for the client, and the cause in the log under the request ID.
func responseError(log *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		id := RequestID(r.Context())
		log.Error("handler", "request_id", id, "error", err)
		problem.Write(w, problem.New(problem.Internal, id, ""))
	}
}
