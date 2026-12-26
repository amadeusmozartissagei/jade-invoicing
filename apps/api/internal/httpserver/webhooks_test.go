package httpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/contracttest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

// Tests for the webhook endpoints and deliveries as a client sees them
// (ADR 0022). "Criterion n" refers to the acceptance criteria listed there.
// Sending is tested in deliver_test.go.

const (
	testWebhookKey1 = "k1:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE="
	testWebhookKey2 = "k2:YWJjZGVmZ2hpamFiY2RlZmdoaWphYmNkZWZnaGlqYWI="
)

// newWebhookServer is newDBServer with keys for webhook secrets.
func newWebhookServer(t *testing.T, keys string) dbServer {
	t.Helper()
	ring, err := webhook.ParseKeyring(keys)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	return dbServer{
		h:     New(Config{Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: dbtest.APIPool(t), WebhookKeys: ring}),
		admin: dbtest.AdminPool(t),
		logs:  logs,
	}
}

type jsonObject = map[string]any

// call sends a request and returns the decoded answer, which must have the
// status and match the contract.
func (s dbServer) call(t *testing.T, key, method, path, body, idemKey string, status int) (jsonObject, *http.Response) {
	t.Helper()
	headers := map[string]string{}
	if idemKey != "" {
		headers["Idempotency-Key"] = idemKey
	}
	req, resp := s.send(t, key, method, path, body, headers)
	if resp.StatusCode != status {
		t.Fatalf("%s %s: %d, want %d; %s; log: %s", method, path, resp.StatusCode, status, readAll(t, resp), s.logs)
	}
	contracttest.ValidateResponse(t, req, resp)
	var got jsonObject
	decodeJSON(t, resp, &got)
	return got, resp
}

func (s dbServer) newEndpoint(t *testing.T, c admin.Created, body string) jsonObject {
	t.Helper()
	got, _ := s.call(t, c.Key, "POST", "/v1/webhook-endpoints", body, uuid.NewString(), http.StatusCreated)
	return got
}

// audits lists the audited actions on one subject, with their details.
func (s dbServer) audits(t *testing.T, subject string) string {
	t.Helper()
	var got *string
	if err := s.admin.QueryRow(t.Context(), `select string_agg(actor_type || ' ' || action || ' ' || details::text, '; ' order by id)
		from app.audit_log where subject_id = $1`, subject).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got == nil {
		return ""
	}
	return *got
}

// Criterion 1.
func TestWebhookEndpointIsCreatedReadAndListed(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	created, resp := s.call(t, c.Key, "POST", "/v1/webhook-endpoints", `{"url":"https://hooks.example.com/jade?token=t0ken"}`, "k", http.StatusCreated)
	id := created["id"].(string)
	if got := resp.Header.Get("Location"); got != "/v1/webhook-endpoints/"+id {
		t.Errorf("Location = %q", got)
	}
	wantFields(t, created, jsonObject{
		"url": "https://hooks.example.com/jade?token=t0ken", "event_types": []any{}, "enabled": true,
		"disabled_reason": nil, "previous_secret_expires_at": nil, "secret_redacted": false,
	})
	encoded, ok := strings.CutPrefix(created["secret"].(string), "whsec_")
	if secret, err := base64.StdEncoding.DecodeString(encoded); !ok || err != nil || len(secret) != 32 {
		t.Errorf("secret %q is not whsec_ and 32 bytes", created["secret"])
	}
	if got := s.audits(t, id); got != "api_key webhook_endpoint.create {}" {
		t.Errorf("audit = %q", got)
	}

	read, _ := s.call(t, c.Key, "GET", "/v1/webhook-endpoints/"+id, "", "", http.StatusOK)
	if _, ok := read["secret"]; ok || read["url"] != created["url"] {
		t.Errorf("read = %v", read)
	}

	second := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/2","event_types":["invoice.voided","invoice.issued"],"enabled":false}`)
	wantFields(t, second, jsonObject{"event_types": []any{"invoice.voided", "invoice.issued"}, "enabled": false, "disabled_reason": nil})
	page1, _ := s.call(t, c.Key, "GET", "/v1/webhook-endpoints?limit=1", "", "", http.StatusOK)
	page2, _ := s.call(t, c.Key, "GET", "/v1/webhook-endpoints?limit=1&cursor="+page1["next_cursor"].(string), "", "", http.StatusOK)
	if got := []any{ids(page1), ids(page2), page2["next_cursor"]}; fmt.Sprint(got) != fmt.Sprint([]any{[]string{second["id"].(string)}, []string{id}, nil}) {
		t.Errorf("pages = %v", got)
	}
	req, resp := s.do(t, c.Key, "GET", "/v1/webhook-endpoints?cursor=abc", "")
	wantProblem(t, req, resp, http.StatusBadRequest, "bad_request")

	// Another tenant sees none of it.
	other := s.tenant(t, "JP")
	if list, _ := s.call(t, other.Key, "GET", "/v1/webhook-endpoints", "", "", http.StatusOK); len(ids(list)) != 0 {
		t.Errorf("another tenant lists %v", list)
	}
	for _, r := range [][3]string{
		{"GET", "/v1/webhook-endpoints/" + id, ""},
		{"PATCH", "/v1/webhook-endpoints/" + id, `{"enabled":false}`},
		{"POST", "/v1/webhook-endpoints/" + id + "/rotate-secret", ""},
		{"GET", "/v1/webhook-endpoints/" + id + "/deliveries", ""},
	} {
		req, resp := s.send(t, other.Key, r[0], r[1], r[2], map[string]string{"Idempotency-Key": uuid.NewString()})
		wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	}
}

func ids(list jsonObject) []string {
	out := []string{}
	for _, d := range list["data"].([]any) {
		out = append(out, d.(jsonObject)["id"].(string))
	}
	return out
}

// Criterion 2: the row holds the secret encrypted, and names the key.
func TestWebhookSecretIsStoredEncrypted(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	e := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/"}`)
	id := uuid.MustParse(e["id"].(string))
	var row, keyID string
	var sealed []byte
	if err := s.admin.QueryRow(t.Context(), `select e::text, secret_ciphertext, secret_key_id from app.webhook_endpoints e where id = $1`, id).
		Scan(&row, &sealed, &keyID); err != nil {
		t.Fatal(err)
	}
	for _, form := range secretForms(t, e["secret"].(string)) {
		if strings.Contains(row, form) {
			t.Errorf("the row contains the secret: %s", row)
		}
	}
	ring, _ := webhook.ParseKeyring(testWebhookKey1)
	if got, err := ring.Open(id, keyID, sealed); err != nil || webhook.FormatSecret(got) != e["secret"] {
		t.Errorf("the stored secret opens to %x, %v", got, err)
	}
}

// secretForms is how a secret could show up in a row or a log.
func secretForms(t *testing.T, secret string) []string {
	t.Helper()
	encoded := strings.TrimPrefix(secret, "whsec_")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		t.Fatalf("secret %q", secret)
	}
	return []string{encoded, hex.EncodeToString(raw), hex.EncodeToString([]byte(encoded))}
}

// Criterion 3, and design criterion 10: a replay has everything but the
// secret, and no stored response has it.
func TestReplayNeverContainsTheSecret(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	var secrets []string
	repeat := func(path, body, idemKey string, status int) jsonObject {
		t.Helper()
		first, _ := s.call(t, c.Key, "POST", path, body, idemKey, status)
		if first["secret_redacted"] != false {
			t.Errorf("first response: %v", first)
		}
		secrets = append(secrets, first["secret"].(string))
		second, resp := s.call(t, c.Key, "POST", path, body, idemKey, status)
		if resp.Header.Get("Idempotent-Replayed") != "true" {
			t.Error("the second response is not a replay")
		}
		if v, ok := second["secret"]; !ok || v != nil || second["secret_redacted"] != true {
			t.Errorf("replay = %v", second)
		}
		for k, v := range first {
			if k != "secret" && k != "secret_redacted" && fmt.Sprint(second[k]) != fmt.Sprint(v) {
				t.Errorf("replay: %s = %v, want %v", k, second[k], v)
			}
		}
		return first
	}
	e := repeat("/v1/webhook-endpoints", `{"url":"https://hooks.example.com/"}`, "create", http.StatusCreated)
	rotated := repeat("/v1/webhook-endpoints/"+e["id"].(string)+"/rotate-secret", "", "rotate", http.StatusOK)
	if rotated["secret"] == e["secret"] {
		t.Error("rotating returned the same secret")
	}
	if n := s.count(t, `select count(*) from app.webhook_endpoints where tenant_id = $1`, c.TenantID); n != 1 {
		t.Errorf("%d endpoints, want 1", n)
	}

	var stored string
	if err := s.admin.QueryRow(t.Context(), `select string_agg(k::text || convert_from(response_body, 'UTF8'), '') from app.idempotency_keys k
		where tenant_id = $1`, c.TenantID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if s.keys(t, c) != 2 || !strings.Contains(stored, e["id"].(string)) {
		t.Fatalf("the stored responses are not there: %s", stored)
	}
	for _, secret := range secrets {
		for _, form := range secretForms(t, secret) {
			if strings.Contains(stored, form) || strings.Contains(s.logs.String(), form) {
				t.Errorf("a secret is stored or logged as %s", form)
			}
		}
	}
}

// Criterion 3: only a response that says it can be redacted is, and one that
// cannot be is not stored.
func TestRedactSecret(t *testing.T) {
	for _, body := range []string{`{"name":"\"secret_redacted\"","secret":"s"}`, `[]`, `{"data":[{"secret_redacted":false}]}`, ``} {
		if got, err := redactSecret([]byte(body)); err != nil || string(got) != body {
			t.Errorf("redact %s = %s, %v; want no change", body, got, err)
		}
	}
	for _, name := range []string{"secret", "key"} {
		got, err := redactSecret([]byte(`{"id":1.50,"` + name + `":"s","secret_redacted":false}`))
		var body map[string]any
		if err != nil || json.Unmarshal(got, &body) != nil || !strings.Contains(string(got), `"id":1.50`) ||
			len(body) != 3 || body[name] != nil || body["secret_redacted"] != true {
			t.Errorf("redact %s = %s, %v", name, got, err)
		}
	}
	if got, err := redactSecret([]byte(`{"token":"s","secret_redacted":false}`)); err == nil {
		t.Errorf("a secret under another name passed: %s", got)
	}
}

// Criterion 4.
func TestWebhookURLRules(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	e := s.newEndpoint(t, c, `{"url":"https://hooks.example.com:443/"}`)
	for u, code := range map[string]string{
		"http://hooks.example.com/":            "invalid_format",
		"https://hooks.example.com:8443/":      "url_not_allowed",
		"https://user:pass@hooks.example.com/": "url_not_allowed",
		"https://127.0.0.1/":                   "url_not_allowed",
		"https://[::ffff:169.254.169.254]/":    "url_not_allowed",
	} {
		body := fmt.Sprintf(`{"url":%q}`, u)
		req, resp := s.send(t, c.Key, "POST", "/v1/webhook-endpoints", body, map[string]string{"Idempotency-Key": uuid.NewString()})
		wantFieldErrors(t, req, resp, map[string]string{"/url": code})
		req, resp = s.send(t, c.Key, "PATCH", "/v1/webhook-endpoints/"+e["id"].(string), body, nil)
		wantFieldErrors(t, req, resp, map[string]string{"/url": code})
	}
	if n := s.count(t, `select count(*) from app.webhook_endpoints where tenant_id = $1 and url = 'https://hooks.example.com:443/'`, c.TenantID); n != 1 {
		t.Error("a refused URL changed something")
	}
}

// Criterion 5: without a key the API runs, and only what needs one fails.
func TestWebhooksWithoutAKey(t *testing.T) {
	with := newWebhookServer(t, testWebhookKey1)
	c := with.tenant(t, "DE")
	path := "/v1/webhook-endpoints/" + with.newEndpoint(t, c, `{"url":"https://hooks.example.com/"}`)["id"].(string)

	s := newDBServer(t)
	for _, r := range [][2]string{{"/v1/webhook-endpoints", `{"url":"https://hooks.example.com/2"}`}, {path + "/rotate-secret", ""}} {
		req, resp := s.send(t, c.Key, "POST", r[0], r[1], map[string]string{"Idempotency-Key": uuid.NewString()})
		wantProblem(t, req, resp, http.StatusServiceUnavailable, "webhooks_unavailable")
	}
	if !strings.Contains(s.logs.String(), "JADE_WEBHOOK_KEYS") {
		t.Errorf("the log does not name the variable: %s", s.logs)
	}
	got, _ := s.call(t, c.Key, "PATCH", path, `{"enabled":false}`, "", http.StatusOK)
	wantFields(t, got, jsonObject{"enabled": false, "previous_secret_expires_at": nil})
	if list, _ := s.call(t, c.Key, "GET", "/v1/webhook-endpoints", "", "", http.StatusOK); len(ids(list)) != 1 {
		t.Errorf("endpoints = %v", list)
	}
}

// Criterion 6.
func TestPatchWebhookEndpoint(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	id := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/","event_types":["invoice.issued"]}`)["id"].(string)
	path := "/v1/webhook-endpoints/" + id
	patch := func(body string, want jsonObject) jsonObject {
		t.Helper()
		got, _ := s.call(t, c.Key, "PATCH", path, body, "", http.StatusOK)
		wantFields(t, got, want)
		return got
	}
	first := patch(`{}`, jsonObject{"url": "https://hooks.example.com/", "enabled": true})
	same := patch(`{"url":"https://hooks.example.com/","event_types":["invoice.issued"],"enabled":true}`, jsonObject{"updated_at": first["updated_at"]})
	if same["updated_at"] != first["created_at"] {
		t.Error("a patch that changes nothing wrote something")
	}
	patch(`{"url":"https://hooks.example.com/new"}`, jsonObject{"url": "https://hooks.example.com/new", "event_types": []any{"invoice.issued"}, "enabled": true})
	patch(`{"event_types":[]}`, jsonObject{"event_types": []any{}})
	patch(`{"enabled":false}`, jsonObject{"enabled": false, "disabled_reason": nil})

	s.exec(t, `update app.webhook_endpoints set disabled_reason = 'the receiver answered 410 Gone' where id = $1`, id)
	patch(`{"url":"https://hooks.example.com/"}`, jsonObject{"enabled": false, "disabled_reason": "the receiver answered 410 Gone"})
	patch(`{"enabled":true}`, jsonObject{"enabled": true, "disabled_reason": nil})
	want := `api_key webhook_endpoint.create {}; ` +
		`api_key webhook_endpoint.update {"fields": ["url"]}; ` +
		`api_key webhook_endpoint.update {"fields": ["event_types"]}; ` +
		`api_key webhook_endpoint.update {"fields": ["enabled"]}; ` +
		`api_key webhook_endpoint.update {"fields": ["url"]}; ` +
		`api_key webhook_endpoint.update {"fields": ["enabled"]}`
	if got := s.audits(t, id); got != want {
		t.Errorf("audit = %s\nwant    %s", got, want)
	}

	req, resp := s.send(t, c.Key, "PATCH", path, `{"url":null}`, nil)
	wantFieldErrors(t, req, resp, map[string]string{"/url": "not_allowed"})
	req, resp = s.send(t, c.Key, "PATCH", path, `{"secret":"whsec_x"}`, nil)
	wantFieldErrors(t, req, resp, map[string]string{"/secret": "unknown_field"})
}

// Criterion 2 and 7: the old secret stays for 24 hours, encrypted with
// whatever key it was made with, and is then no longer shown as valid.
func TestRotateWebhookSecret(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	e := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/"}`)
	id := e["id"].(string)

	// The operator puts a new key first in between.
	s2 := newWebhookServer(t, testWebhookKey2+","+testWebhookKey1)
	rotated, _ := s2.call(t, c.Key, "POST", "/v1/webhook-endpoints/"+id+"/rotate-secret", "", "r1", http.StatusOK)
	if rotated["secret"] == e["secret"] || rotated["secret_redacted"] != false {
		t.Errorf("rotated = %v", rotated)
	}
	if n := s.count(t, `select count(*) from app.webhook_endpoints where id = $1 and secret_key_id = 'k2' and previous_secret_key_id = 'k1'
		and previous_secret_expires_at between now() + interval '23 hours 59 minutes' and now() + interval '24 hours'`, id); n != 1 {
		t.Error("the row does not hold both secrets for 24 hours")
	}
	read, _ := s.call(t, c.Key, "GET", "/v1/webhook-endpoints/"+id, "", "", http.StatusOK)
	if read["previous_secret_expires_at"] == nil || read["previous_secret_expires_at"] != rotated["previous_secret_expires_at"] {
		t.Errorf("read = %v, rotated = %v", read, rotated)
	}
	s.exec(t, `update app.webhook_endpoints set previous_secret_expires_at = now() where id = $1`, id)
	read, _ = s.call(t, c.Key, "GET", "/v1/webhook-endpoints/"+id, "", "", http.StatusOK)
	wantFields(t, read, jsonObject{"previous_secret_expires_at": nil})
	if got := s.audits(t, id); got != "api_key webhook_endpoint.create {}; api_key webhook_endpoint.rotate_secret {}" {
		t.Errorf("audit = %q", got)
	}
}

// deliveries inserts deliveries with these statuses, oldest first, for
// events of one invoice.
func (s dbServer) deliveries(t *testing.T, c admin.Created, endpoint string, statuses ...string) []string {
	t.Helper()
	var out []string
	for i, status := range statuses {
		var id string
		if err := s.admin.QueryRow(t.Context(), `
			with v as (
			  insert into app.events (tenant_id, type, subject_type, subject_id, payload)
			  values ($1, 'invoice.issued', 'invoice', gen_random_uuid(), '{}') returning id
			)
			insert into app.webhook_deliveries (tenant_id, event_id, endpoint_id, status, attempt_count, succeeded_at, created_at)
			select $1, v.id, $2, $3::text, 3, case when $3::text = 'succeeded' then now() end, now() + make_interval(secs => $4)
			from v returning id`, c.TenantID, endpoint, status, i).Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// Criterion 16.
func TestListWebhookDeliveries(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	id := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/"}`)["id"].(string)
	otherID := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/2"}`)["id"].(string)
	d := s.deliveries(t, c, id, "dead", "succeeded", "dead", "pending")
	s.deliveries(t, c, otherID, "dead")
	path := "/v1/webhook-endpoints/" + id + "/deliveries"
	list := func(query string) jsonObject {
		t.Helper()
		got, _ := s.call(t, c.Key, "GET", path+query, "", "", http.StatusOK)
		return got
	}
	if got := ids(list("")); fmt.Sprint(got) != fmt.Sprint([]string{d[3], d[2], d[1], d[0]}) {
		t.Errorf("deliveries = %v, want %v reversed", got, d)
	}
	wantFields(t, list("?status=succeeded")["data"].([]any)[0].(jsonObject), jsonObject{
		"id": d[1], "event_type": "invoice.issued", "endpoint_id": id, "status": "succeeded", "attempt_count": 3.0, "last_error": nil,
	})
	page1 := list("?status=dead&limit=1")
	cursor := url.QueryEscape(page1["next_cursor"].(string))
	page2 := list("?status=dead&limit=1&cursor=" + cursor)
	if fmt.Sprint(ids(page1), ids(page2), page2["next_cursor"]) != fmt.Sprint([]string{d[2]}, []string{d[0]}, nil) {
		t.Errorf("dead pages = %v, %v", page1, page2)
	}
	for _, wrong := range []string{path + "?cursor=" + cursor, "/v1/webhook-endpoints/" + otherID + "/deliveries?status=dead&cursor=" + cursor, path + "?status=gone"} {
		req, resp := s.do(t, c.Key, "GET", wrong, "")
		wantProblem(t, req, resp, http.StatusBadRequest, "bad_request")
	}
}

// Criterion 15.
func TestRedeliver(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	endpoint := s.newEndpoint(t, c, `{"url":"https://hooks.example.com/"}`)["id"].(string)
	d := s.deliveries(t, c, endpoint, "dead", "succeeded", "pending")
	messages := func(id string) int {
		return s.count(t, `select count(*) from pgmq.q_webhook_deliveries
			where message = jsonb_build_object('delivery_id', $1::text, 'tenant_id', $2::text)`, id, c.TenantID.String())
	}
	redeliver := func(key, id string) (*http.Request, *http.Response) {
		return s.send(t, key, "POST", "/v1/webhook-deliveries/"+id+"/redeliver", "", map[string]string{"Idempotency-Key": uuid.NewString()})
	}
	for _, id := range d[1:] {
		req, resp := redeliver(c.Key, id)
		wantProblem(t, req, resp, http.StatusConflict, "delivery_not_dead")
	}
	s.exec(t, `update app.webhook_endpoints set enabled = false where id = $1`, endpoint)
	req, resp := redeliver(c.Key, d[0])
	wantProblem(t, req, resp, http.StatusConflict, "endpoint_disabled")
	req, resp = redeliver(s.tenant(t, "DE").Key, d[0])
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	for _, id := range d {
		if n := messages(id); n != 0 {
			t.Errorf("%d messages after a refusal", n)
		}
	}

	s.exec(t, `update app.webhook_endpoints set enabled = true where id = $1`, endpoint)
	got, _ := s.call(t, c.Key, "POST", "/v1/webhook-deliveries/"+d[0]+"/redeliver", "", "again", http.StatusOK)
	wantFields(t, got, jsonObject{"id": d[0], "status": "pending", "attempt_count": 0.0, "event_type": "invoice.issued"})
	if got["next_attempt_at"] == nil || messages(d[0]) != 1 {
		t.Errorf("delivery = %v with %d messages, want one that is due", got, messages(d[0]))
	}
	if got := s.audits(t, d[0]); got != "api_key webhook_delivery.redeliver {}" {
		t.Errorf("audit = %q", got)
	}
}

// ADR 0023, criterion 12: a tenant has at most five endpoints, disabled ones
// included, also when it creates them all at once.
func TestWebhookEndpointsPerTenantAreLimited(t *testing.T) {
	s := newWebhookServer(t, testWebhookKey1)
	c := s.tenant(t, "DE")
	const attempts = maxWebhookEndpoints + 3
	statuses := make([]int, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			_, resp := s.send(t, c.Key, "POST", "/v1/webhook-endpoints", `{"url":"https://hooks.example.com/","enabled":false}`,
				map[string]string{"Idempotency-Key": uuid.NewString()})
			statuses[i] = resp.StatusCode
		})
	}
	wg.Wait()
	created := 0
	for _, status := range statuses {
		if status == http.StatusCreated {
			created++
		}
	}
	if created != maxWebhookEndpoints {
		t.Errorf("created %d endpoints, want %d; statuses %v", created, maxWebhookEndpoints, statuses)
	}

	req, resp := s.send(t, c.Key, "POST", "/v1/webhook-endpoints", `{"url":"https://hooks.example.com/"}`, map[string]string{"Idempotency-Key": "one more"})
	wantProblem(t, req, resp, http.StatusConflict, "limit_reached")

	// One that is there can be pointed elsewhere, and another tenant has its own five.
	list, _ := s.call(t, c.Key, "GET", "/v1/webhook-endpoints", "", "", http.StatusOK)
	s.call(t, c.Key, "PATCH", "/v1/webhook-endpoints/"+ids(list)[0], `{"url":"https://hooks.example.com/new","enabled":true}`, "", http.StatusOK)
	s.newEndpoint(t, s.tenant(t, "JP"), `{"url":"https://hooks.example.com/"}`)
}
