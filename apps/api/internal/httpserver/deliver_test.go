package httpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstoretest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/typsttest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// Tests for sending webhooks through the drain (ADR 0022). "Criterion n"
// refers to the acceptance criteria listed there.

const (
	hookURL = "https://hooks.example.com/path-t0ken"
	// A receiver can answer anything; none of it may be stored or logged.
	hookAnswer = "Erika Mustermann, private answer"
)

type hookRequest struct {
	header http.Header
	path   string
	body   []byte
}

// receiver is the tenant's server. answer decides the response; nil is 200.
type receiver struct {
	mu     sync.Mutex
	got    []hookRequest
	answer http.HandlerFunc
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.got = append(r.got, hookRequest{req.Header, req.URL.Path, body})
	answer := r.answer
	r.mu.Unlock()
	if answer != nil {
		answer(w, req)
	}
	_, _ = io.WriteString(w, hookAnswer)
}

func (r *receiver) requests() []hookRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

func (r *receiver) status(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

// newDeliveryServer is the API with a receiver behind every host name.
// change adjusts the configuration.
func newDeliveryServer(t *testing.T, change ...func(*Config)) (dbServer, *receiver) {
	t.Helper()
	rcv := &receiver{}
	srv := httptest.NewTLSServer(rcv)
	t.Cleanup(srv.Close)
	sender := webhook.NewSenderWith(&http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	})
	keys, err := webhook.ParseKeyring(testWebhookKey1)
	if err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	cfg := Config{
		Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: dbtest.APIPool(t),
		DrainToken: testDrainToken, WebhookKeys: keys, Webhooks: sender,
	}
	for _, c := range change {
		c(&cfg)
	}
	s := dbServer{h: New(cfg), admin: dbtest.AdminPool(t), logs: &logs.Buffer}
	for _, queue := range []string{"webhook_deliveries", "render_pdf", "write_xrechnung"} {
		s.exec(t, `select pgmq.purge_queue($1)`, queue)
	}
	return s, rcv
}

// syncBuffer is a log that several workers write to.
type syncBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

// subscriber is a German tenant that can issue invoices, with one endpoint.
type subscriber struct {
	admin.Created
	customer, endpoint, secret string
}

func (s dbServer) subscriber(t *testing.T, url string) subscriber {
	t.Helper()
	c := s.tenant(t, "DE")
	s.completeSeller(t, c)
	cust := s.newCustomer(t, c, fullCustomerJSON)["id"].(string)
	e := s.newEndpoint(t, c, fmt.Sprintf(`{"url":%q}`, url))
	return subscriber{c, cust, e["id"].(string), e["secret"].(string)}
}

// issueInvoice issues an invoice and returns the ID of its one delivery.
func (s dbServer) issueInvoice(t *testing.T, sub subscriber) (invoice, delivery string) {
	t.Helper()
	invoice = s.issueOK(t, sub.Created, s.readyDraft(t, sub.Created, sub.customer))["id"].(string)
	if err := s.admin.QueryRow(t.Context(), `select d.id from app.webhook_deliveries d
		join app.events v on v.id = d.event_id where v.subject_id = $1`, invoice).Scan(&delivery); err != nil {
		t.Fatal(err)
	}
	return invoice, delivery
}

// deliver runs a drain and returns what it did with the deliveries.
func (s dbServer) deliver(t *testing.T) worker.Counts {
	t.Helper()
	return s.drain(t)["webhook_deliveries"]
}

// passTime makes a delivery due, as if the wait were over.
func (s dbServer) passTime(t *testing.T, delivery string) {
	t.Helper()
	s.exec(t, `update app.webhook_deliveries set next_attempt_at = now() where id = $1 and status = 'pending'`, delivery)
	s.exec(t, `update pgmq.q_webhook_deliveries set vt = now() where message->>'delivery_id' = $1`, delivery)
}

// delivery reads one delivery the way a client does.
func (s dbServer) delivery(t *testing.T, sub subscriber, id string) jsonObject {
	t.Helper()
	list, _ := s.call(t, sub.Key, "GET", "/v1/webhook-endpoints/"+sub.endpoint+"/deliveries?limit=100", "", "", http.StatusOK)
	for _, d := range list["data"].([]any) {
		if d.(jsonObject)["id"] == id {
			return d.(jsonObject)
		}
	}
	t.Fatalf("delivery %s is not listed", id)
	return nil
}

func (s dbServer) deliveryMessages(t *testing.T, delivery string) int {
	t.Helper()
	return s.count(t, `select count(*) from pgmq.q_webhook_deliveries where message->>'delivery_id' = $1`, delivery)
}

// verifies reports whether the reference library accepts a request.
func (r hookRequest) verifies(t *testing.T, secret string) bool {
	t.Helper()
	wh, err := standardwebhooks.NewWebhook(secret)
	if err != nil {
		t.Fatal(err)
	}
	return wh.Verify(r.body, r.header) == nil
}

// Criteria 7, 8, and 17: from issuing an invoice to a verified request.
func TestIssuedInvoiceReachesTheReceiver(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	invoice, id := s.issueInvoice(t, sub)
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 0.0, "last_attempt_at": nil})
	if got := s.deliver(t); got != (worker.Counts{Done: 1}) {
		t.Fatalf("drain = %+v; log: %s", got, s.logs)
	}

	reqs := rcv.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	r := reqs[0]
	var event, payload string
	if err := s.admin.QueryRow(t.Context(), `select id, payload::text from app.events where subject_id = $1`, invoice).Scan(&event, &payload); err != nil {
		t.Fatal(err)
	}
	if string(r.body) != payload || r.header.Get("webhook-id") != event || r.path != "/path-t0ken" {
		t.Errorf("request = %s %v %s, want event %s with %s", r.path, r.header, r.body, event, payload)
	}
	if !r.verifies(t, sub.secret) {
		t.Error("the reference library refuses the signature")
	}
	d := s.delivery(t, sub, id)
	wantFields(t, d, jsonObject{
		"status": "succeeded", "attempt_count": 1.0, "last_response_status": 200.0, "last_error": nil, "next_attempt_at": nil, "event_id": event,
	})
	if d["succeeded_at"] == nil || d["last_attempt_at"] == nil {
		t.Errorf("delivery = %v", d)
	}
	if n := s.count(t, `select count(*) from app.webhook_attempts where delivery_id = $1 and attempt_no = 1
		and response_status = 200 and error is null and duration_ms >= 0 and started_at > now() - interval '1 minute'`, id); n != 1 {
		t.Error("the attempt is not logged")
	}
	if n := s.deliveryMessages(t, id); n != 0 {
		t.Errorf("%d messages left", n)
	}
	if got := s.deliver(t); got != (worker.Counts{}) || len(rcv.requests()) != 1 {
		t.Errorf("second drain = %+v", got)
	}
}

// Criterion 17: neither the log nor the records of a delivery hold the URL,
// the secret, the payload, or the receiver's answer, whatever happens.
func TestDeliveryLeaksNothing(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	for _, answer := range []http.HandlerFunc{
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) },
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", hookURL)
			w.WriteHeader(302)
		},
		func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		nil,
	} {
		rcv.mu.Lock()
		rcv.answer = answer
		rcv.mu.Unlock()
		s.passTime(t, id)
		s.deliver(t)
	}
	if n := len(rcv.requests()); n != 4 {
		t.Fatalf("%d requests, want 4", n)
	}
	var records string
	if err := s.admin.QueryRow(t.Context(), `select d::text || (select string_agg(a::text, ' ') from app.webhook_attempts a where a.delivery_id = d.id)
		from app.webhook_deliveries d where d.id = $1`, id).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(records, "response status 500") || !strings.Contains(records, "connection failed") {
		t.Errorf("records = %s", records)
	}
	for _, private := range append(secretForms(t, sub.secret), "hooks.example.com", "path-t0ken", "private answer", "tax_inclusive_total") {
		if strings.Contains(s.logs.String(), private) {
			t.Errorf("the log contains %q", private)
		}
		if strings.Contains(records, private) {
			t.Errorf("the records contain %q", private)
		}
	}
	if !strings.Contains(s.logs.String(), id) {
		t.Error("the log does not name the delivery")
	}
}

// Criterion 7: both secrets sign during a rotation, also when they were
// encrypted with different keys, and only the new one afterwards.
func TestDeliveryDuringARotation(t *testing.T) {
	both, err := webhook.ParseKeyring(testWebhookKey2 + "," + testWebhookKey1)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := newDeliveryServer(t)
	s, rcv := newDeliveryServer(t, func(c *Config) { c.WebhookKeys = both })
	sub := old.subscriber(t, hookURL)
	rotated, _ := s.call(t, sub.Key, "POST", "/v1/webhook-endpoints/"+sub.endpoint+"/rotate-secret", "", "r", http.StatusOK)
	newSecret := rotated["secret"].(string)

	s.issueInvoice(t, sub)
	s.deliver(t)
	s.exec(t, `update app.webhook_endpoints set previous_secret_expires_at = now() where id = $1`, sub.endpoint)
	s.issueInvoice(t, sub)
	s.deliver(t)
	reqs := rcv.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2; log: %s", len(reqs), s.logs)
	}
	for i, want := range [][2]bool{{true, true}, {false, true}} {
		if got := [2]bool{reqs[i].verifies(t, sub.secret), reqs[i].verifies(t, newSecret)}; got != want {
			t.Errorf("request %d verifies with the old and the new secret: %v, want %v", i+1, got, want)
		}
	}
}

// Criteria 9 and 15: ten attempts on the schedule, then dead; redelivering
// starts over and the log of attempts goes on.
func TestRetriesUntilDeadAndRedelivery(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	rcv.status(500)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	waits := []time.Duration{
		5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
		10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
	}
	for i, wait := range waits {
		if got := s.deliver(t); got != (worker.Counts{Failed: 1}) {
			t.Fatalf("attempt %d: drain = %+v; log: %s", i+1, got, s.logs)
		}
		wantFields(t, s.delivery(t, sub, id), jsonObject{
			"status": "pending", "attempt_count": float64(i + 1), "last_response_status": 500.0, "last_error": "response status 500", "succeeded_at": nil,
		})
		// The message is back when the delivery is due, not before.
		if n := s.count(t, `select count(*) from app.webhook_deliveries d join pgmq.q_webhook_deliveries q on q.message->>'delivery_id' = d.id::text
			where d.id = $1 and q.vt >= d.next_attempt_at and q.vt < d.next_attempt_at + interval '3 seconds'
			and d.next_attempt_at - d.last_attempt_at between make_interval(secs => $2) and make_interval(secs => $3)`,
			id, wait.Seconds()*0.9, wait.Seconds()*1.1+3); n != 1 {
			t.Errorf("attempt %d: the next one is not %v away", i+1, wait)
		}
		s.passTime(t, id)
	}
	if got := s.deliver(t); got != (worker.Counts{Done: 1}) {
		t.Fatalf("last attempt: drain = %+v", got)
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{
		"status": "dead", "attempt_count": 10.0, "next_attempt_at": nil, "last_error": "response status 500",
	})
	if n := s.deliveryMessages(t, id); n != 0 {
		t.Errorf("%d messages for a dead delivery", n)
	}

	rcv.status(200)
	s.call(t, sub.Key, "POST", "/v1/webhook-deliveries/"+id+"/redeliver", "", "again", http.StatusOK)
	s.deliver(t)
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "succeeded", "attempt_count": 1.0, "last_error": nil})
	if n := s.count(t, `select count(*) from app.webhook_attempts where delivery_id = $1 and attempt_no between 1 and 11`, id); n != 11 {
		t.Errorf("%d logged attempts, want 11", n)
	}
	reqs := rcv.requests()
	for _, r := range reqs {
		if r.header.Get("webhook-id") != reqs[0].header.Get("webhook-id") || !r.verifies(t, sub.secret) {
			t.Error("an attempt has another ID or a bad signature")
		}
	}
	if len(reqs) != 11 {
		t.Errorf("%d requests, want 11", len(reqs))
	}
}

// Criterion 9.
func TestRetryAfterIsHonoured(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	rcv.answer = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(503)
	}
	_, id := s.issueInvoice(t, s.subscriber(t, hookURL))
	s.deliver(t)
	if n := s.count(t, `select count(*) from app.webhook_deliveries where id = $1
		and next_attempt_at between now() + interval '59 minutes' and now() + interval '61 minutes'`, id); n != 1 {
		t.Error("the next attempt is not in an hour")
	}
}

// Criterion 10.
func TestGoneDisablesTheEndpoint(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	rcv.status(410)
	sub := s.subscriber(t, hookURL)
	_, first := s.issueInvoice(t, sub)
	_, second := s.issueInvoice(t, sub)
	_, third := s.issueInvoice(t, sub)
	s.exec(t, `update pgmq.q_webhook_deliveries set vt = now() + interval '1 hour' where message->>'delivery_id' = any($1)`, []string{second, third})
	if got := s.deliver(t); got != (worker.Counts{Done: 1}) {
		t.Fatalf("drain = %+v; log: %s", got, s.logs)
	}
	wantFields(t, s.delivery(t, sub, first), jsonObject{
		"status": "dead", "attempt_count": 1.0, "last_response_status": 410.0, "last_error": "response status 410", "next_attempt_at": nil,
	})
	endpoint := "/v1/webhook-endpoints/" + sub.endpoint
	e, _ := s.call(t, sub.Key, "GET", endpoint, "", "", http.StatusOK)
	wantFields(t, e, jsonObject{"enabled": false, "disabled_reason": "the receiver answered 410 Gone"})
	if got := s.audits(t, sub.endpoint); !strings.HasSuffix(got, "; system webhook_endpoint.disable {}") {
		t.Errorf("audit = %q", got)
	}

	// One that falls due now is not sent.
	s.passTime(t, second)
	if got := s.deliver(t); got != (worker.Counts{Done: 1}) {
		t.Errorf("drain = %+v", got)
	}
	wantFields(t, s.delivery(t, sub, second), jsonObject{
		"status": "dead", "attempt_count": 0.0, "last_error": "the endpoint is disabled", "last_attempt_at": nil,
	})
	if n := len(rcv.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}

	// One that falls due after the endpoint is enabled again is sent.
	rcv.status(200)
	s.call(t, sub.Key, "PATCH", endpoint, `{"enabled":true}`, "", http.StatusOK)
	s.passTime(t, third)
	s.deliver(t)
	wantFields(t, s.delivery(t, sub, third), jsonObject{"status": "succeeded"})
}

// Criterion 10: a 410 from a URL that the client has just replaced says
// nothing about the new one.
func TestGoneFromAReplacedURL(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	rcv.answer = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = s.admin.Exec(context.Background(), `update app.webhook_endpoints set url = 'https://hooks.example.com/new' where id = $1`, sub.endpoint)
		w.WriteHeader(410)
	}
	s.issueInvoice(t, sub)
	s.deliver(t)
	e, _ := s.call(t, sub.Key, "GET", "/v1/webhook-endpoints/"+sub.endpoint, "", "", http.StatusOK)
	wantFields(t, e, jsonObject{"url": "https://hooks.example.com/new", "enabled": true, "disabled_reason": nil})
	if got := s.audits(t, sub.endpoint); strings.Contains(got, "disable") {
		t.Errorf("audit = %q", got)
	}
}

// Criterion 12: the delivery decides, not the message. A second message, one
// for a finished delivery, and one that comes back early send nothing.
func TestSurplusMessagesSendNothing(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	again := func(id string) {
		t.Helper()
		s.exec(t, `select pgmq.send('webhook_deliveries', jsonb_build_object('delivery_id', $1::text, 'tenant_id', $2::text))`, id, sub.TenantID)
	}
	again(id)
	again(id)
	s.deliver(t) // three messages at once
	if n := len(rcv.requests()); n != 1 {
		t.Errorf("%d requests for three messages, want 1", n)
	}
	s.exec(t, `update pgmq.q_webhook_deliveries set vt = now()`)
	s.deliver(t)
	if n := s.deliveryMessages(t, id); n != 0 || len(rcv.requests()) != 1 {
		t.Errorf("%d messages for a finished delivery, %d requests", n, len(rcv.requests()))
	}
	again(uuid.NewString())
	if got := s.deliver(t); got != (worker.Counts{Done: 1}) {
		t.Errorf("a message for no delivery: %+v", got)
	}

	// An attempt that died after it was claimed: the lease is still running.
	_, id = s.issueInvoice(t, sub)
	s.exec(t, `update app.webhook_deliveries set next_attempt_at = now() + interval '30 seconds' where id = $1`, id)
	s.deliver(t)
	if n := s.count(t, `select count(*) from pgmq.q_webhook_deliveries where message->>'delivery_id' = $1
		and vt between now() + interval '25 seconds' and now() + interval '32 seconds'`, id); n != 1 || len(rcv.requests()) != 1 {
		t.Errorf("%d messages wait for the lease, %d requests", n, len(rcv.requests()))
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 0.0})
}

// Criterion 12: while a request runs, the delivery is claimed, and the next
// attempt is behind it.
func TestDeliveryIsClaimedWhileItIsSent(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	_, id := s.issueInvoice(t, s.subscriber(t, hookURL))
	claimed := 0
	rcv.answer = func(http.ResponseWriter, *http.Request) {
		_ = s.admin.QueryRow(context.Background(), `select count(*) from app.webhook_deliveries where id = $1
			and next_attempt_at between now() + interval '20 seconds' and now() + interval '30 seconds'`, id).Scan(&claimed)
	}
	s.deliver(t)
	if claimed != 1 {
		t.Error("the delivery is not claimed during the request")
	}
}

// Criterion 12: an attempt that could not be recorded is made again with the
// same ID, and does not count.
func TestUnrecordedAttemptIsRepeated(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	s.exec(t, `revoke insert on app.webhook_attempts from jade_api`)
	restore := `grant insert on app.webhook_attempts to jade_api`
	t.Cleanup(func() { _, _ = s.admin.Exec(context.Background(), restore) })
	if got := s.deliver(t); got != (worker.Counts{Failed: 1}) {
		t.Errorf("drain = %+v", got)
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 0.0})
	s.exec(t, restore)
	s.passTime(t, id)
	s.deliver(t)
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "succeeded", "attempt_count": 1.0})
	reqs := rcv.requests()
	if len(reqs) != 2 || reqs[0].header.Get("webhook-id") != reqs[1].header.Get("webhook-id") {
		t.Errorf("requests = %v", reqs)
	}
}

// Criterion 12: a drain that is cut off while the receiver works says nothing
// about the receiver, so the attempt does not count.
func TestCutOffDrainDoesNotCount(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	ctx, cancel := context.WithCancel(t.Context())
	rcv.answer = func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}
	req := httptest.NewRequestWithContext(ctx, "POST", "/internal/queue/drain", nil)
	req.Header.Set("Authorization", "Bearer "+testDrainToken)
	s.h.ServeHTTP(httptest.NewRecorder(), req)
	if n := len(rcv.requests()); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 0.0, "last_error": nil})
	if n := s.deliveryMessages(t, id); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}
}

// Criterion 12: when another message recorded the attempt meanwhile, because
// this one took longer than its lease, it is not recorded twice.
func TestAttemptIsRecordedOnce(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	rcv.answer = func(http.ResponseWriter, *http.Request) {
		_, _ = s.admin.Exec(context.Background(), `update app.webhook_deliveries set attempt_count = 1, last_error = 'response status 500' where id = $1`, id)
	}
	if got := s.deliver(t); got != (worker.Counts{Failed: 1}) {
		t.Errorf("drain = %+v", got)
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 1.0, "last_error": "response status 500"})
	if n := s.count(t, `select count(*) from app.webhook_attempts where delivery_id = $1`, id); n != 0 {
		t.Errorf("%d attempts logged", n)
	}
}

// Criterion 12: a delivery that is interrupted every time ends as dead.
func TestInterruptedDeliveryIsGivenUp(t *testing.T) {
	s, rcv := newDeliveryServer(t)
	sub := s.subscriber(t, hookURL)
	_, id := s.issueInvoice(t, sub)
	s.exec(t, `update pgmq.q_webhook_deliveries set read_ct = 25`)
	s.exec(t, `select pgmq.send('webhook_deliveries', '{"tenant_id": "not-a-uuid"}')`)
	s.exec(t, `update pgmq.q_webhook_deliveries set read_ct = 25 where message->>'tenant_id' = 'not-a-uuid'`)
	if got := s.deliver(t); got != (worker.Counts{GivenUp: 2}) {
		t.Errorf("drain = %+v", got)
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "dead", "last_error": "the delivery was interrupted too often", "next_attempt_at": nil})
	if n := len(rcv.requests()); n != 0 {
		t.Errorf("%d requests", n)
	}
	// It can be sent again: the new message has all its reads.
	s.call(t, sub.Key, "POST", "/v1/webhook-deliveries/"+id+"/redeliver", "", "again", http.StatusOK)
	s.deliver(t)
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "succeeded"})

	// A delivery that succeeded stays so, even if its message lingers.
	s.exec(t, `select pgmq.send('webhook_deliveries', jsonb_build_object('delivery_id', $1::text, 'tenant_id', $2::text))`, id, sub.TenantID)
	s.exec(t, `update pgmq.q_webhook_deliveries set read_ct = 25`)
	if got := s.deliver(t); got != (worker.Counts{GivenUp: 1}) {
		t.Errorf("drain = %+v", got)
	}
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "succeeded"})
}

// Criterion 13: a receiver that does not answer delays neither another
// tenant's delivery nor a PDF. It answers here only once both are done.
func TestSlowReceiverDelaysNobody(t *testing.T) {
	renderer, err := invoicepdf.New(invoicepdf.Options{TypstPath: typsttest.Path(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = renderer.Close() })
	s, rcv := newDeliveryServer(t, func(c *Config) { c.Renderer, c.Files = renderer, objstoretest.Store(t) })
	slow, fast := s.subscriber(t, "https://slow.example.com/slow"), s.subscriber(t, "https://fast.example.com/fast")
	var slowIDs []string
	for range 3 {
		_, id := s.issueInvoice(t, slow)
		slowIDs = append(slowIDs, id)
	}
	invoice, fastID := s.issueInvoice(t, fast)
	rcv.answer = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/slow" {
			return
		}
		for range 100 {
			n := 0
			_ = s.admin.QueryRow(context.Background(), `select (select count(*) from app.invoice_files where invoice_id = $1 and kind = 'pdf')
				+ (select count(*) from app.webhook_deliveries where id = $2 and status = 'succeeded')`, invoice, fastID).Scan(&n)
			if n == 2 {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		w.WriteHeader(500)
	}
	if got := s.deliver(t); got != (worker.Counts{Done: 4}) {
		t.Errorf("drain = %+v", got)
	}
	for _, id := range slowIDs {
		wantFields(t, s.delivery(t, slow, id), jsonObject{"status": "succeeded"})
	}
}

// Criterion 13: the settings fit into pg_net's 25 seconds and into the time
// a message stays hidden.
func TestDrainEndsInTime(t *testing.T) {
	end := drainBudget + drainPerMessage
	if end > 23*time.Second {
		t.Errorf("a drain can take %v", end)
	}
	if deliveryPerMessage <= webhook.Timeout || deliveryPerMessage > end-5*time.Second {
		t.Errorf("a delivery may take %v of %v", deliveryPerMessage, end)
	}
	if drainVisibility < 2*end {
		t.Errorf("a message is hidden for %v only", drainVisibility)
	}
}

// Criterion 11: the Sender the API uses by default refuses this machine.
func TestDefaultSenderRefusesInternalAddresses(t *testing.T) {
	s, _ := newDeliveryServer(t, func(c *Config) { c.Webhooks = nil })
	sub := s.subscriber(t, "https://localhost/")
	_, id := s.issueInvoice(t, sub)
	s.deliver(t)
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 1.0, "last_error": "address not allowed", "last_response_status": nil})
}

// Criterion 2: a secret whose key is gone costs an attempt, not a request,
// and the log says which key is missing.
func TestMissingKeyIsReported(t *testing.T) {
	with, _ := newDeliveryServer(t)
	sub := with.subscriber(t, hookURL)
	other, err := webhook.ParseKeyring(testWebhookKey2)
	if err != nil {
		t.Fatal(err)
	}
	s, rcv := newDeliveryServer(t, func(c *Config) { c.WebhookKeys = other })
	_, id := s.issueInvoice(t, sub)
	s.deliver(t)
	wantFields(t, s.delivery(t, sub, id), jsonObject{"status": "pending", "attempt_count": 1.0, "last_error": "the signing secret cannot be read"})
	if n := len(rcv.requests()); n != 0 || !strings.Contains(s.logs.String(), `no key \"k1\"`) {
		t.Errorf("%d requests; log: %s", n, s.logs)
	}
}

// Criterion 5: without any key the queue is not read.
func TestDeliveriesWaitWithoutAKey(t *testing.T) {
	with, _ := newDeliveryServer(t)
	sub := with.subscriber(t, hookURL)
	s, _ := newDeliveryServer(t, func(c *Config) { c.WebhookKeys = nil })
	_, id := s.issueInvoice(t, sub)
	if report := s.drain(t); len(report) != 0 {
		t.Errorf("report = %v", report)
	}
	if n := s.count(t, `select count(*) from pgmq.q_webhook_deliveries where message->>'delivery_id' = $1 and read_ct = 0`, id); n != 1 {
		t.Error("the message was read")
	}
}
