package httpserver

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/apikey"
)

// Tests for API key operations (ADR 0025). "Criterion n" refers to the
// acceptance criteria listed there.

func (s dbServer) newKey(t *testing.T, key, body string) jsonObject {
	t.Helper()
	got, resp := s.call(t, key, "POST", "/v1/api-keys", body, uuid.NewString(), http.StatusCreated)
	if l := resp.Header.Get("Location"); l != "" {
		t.Errorf("Location = %q, which no operation reads", l)
	}
	return got
}

func (s dbServer) createKeyReq(t *testing.T, key, body string) (*http.Request, *http.Response) {
	t.Helper()
	return s.send(t, key, "POST", "/v1/api-keys", body, map[string]string{"Idempotency-Key": uuid.NewString()})
}

func (s dbServer) revokeReq(t *testing.T, key, id string) (*http.Request, *http.Response) {
	t.Helper()
	return s.send(t, key, "POST", "/v1/api-keys/"+id+"/revoke", "", map[string]string{"Idempotency-Key": uuid.NewString(), "Content-Type": ""})
}

func (s dbServer) revoke(t *testing.T, key, id string) jsonObject {
	t.Helper()
	got, _ := s.call(t, key, "POST", "/v1/api-keys/"+id+"/revoke", "", uuid.NewString(), http.StatusOK)
	return got
}

// works reports whether a key is accepted.
func (s dbServer) works(t *testing.T, key string) bool {
	t.Helper()
	req, resp := s.do(t, key, "GET", "/v1/tenant", "")
	if resp.StatusCode == http.StatusOK {
		return true
	}
	unauthorizedShape(t, req, resp)
	return false
}

func (s dbServer) activeKeys(t *testing.T, c admin.Created) int {
	t.Helper()
	return s.count(t, `select count(*) from app.api_keys where tenant_id = $1 and revoked_at is null
		and (expires_at is null or expires_at > now())`, c.TenantID)
}

// Criterion 11.
func TestCreateAndListAPIKeys(t *testing.T) {
	s := newDBServer(t)
	c, other := s.tenant(t, "DE"), s.tenant(t, "DE")
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second).Format(time.RFC3339)

	forever := s.newKey(t, c.Key, `{"name":"billing-service"}`)
	limited := s.newKey(t, c.Key, fmt.Sprintf(`{"name":"trial","expires_at":%q}`, expires))
	wantFields(t, forever, jsonObject{"name": "billing-service", "expires_at": nil, "revoked_at": nil, "last_used_at": nil, "secret_redacted": false})
	wantFields(t, limited, jsonObject{"expires_at": expires})
	for _, k := range []jsonObject{forever, limited} {
		full := k["key"].(string)
		prefix, _, ok := apikey.Parse(full)
		if !ok || prefix != k["prefix"] {
			t.Errorf("key %s has prefix %v", full, k["prefix"])
		}
		if !s.works(t, full) {
			t.Error("a new key is refused")
		}
		if got := s.audits(t, k["id"].(string)); got != "api_key api_key.create {}" {
			t.Errorf("audit = %q", got)
		}
	}

	// Newest first, in pages, and never with a secret.
	var names []string
	path := "/v1/api-keys?limit=1"
	for page := path; page != "" && len(names) < 10; {
		got, _ := s.call(t, c.Key, "GET", page, "", "", http.StatusOK)
		for _, x := range got["data"].([]any) {
			k := x.(jsonObject)
			names = append(names, k["name"].(string))
			if _, ok := k["key"]; ok || k["last_used_at"] == nil {
				t.Errorf("listed key = %v", k)
			}
		}
		page = ""
		if next, ok := got["next_cursor"].(string); ok {
			page = path + "&cursor=" + next
		}
	}
	if got := strings.Join(names, " "); got != "trial billing-service initial" {
		t.Errorf("keys = %s", got)
	}
	req, resp := s.do(t, c.Key, "GET", "/v1/api-keys?cursor=nonsense", "")
	wantProblem(t, req, resp, http.StatusBadRequest, "bad_request")

	// The new key belongs to the tenant that made it.
	if got, _ := s.call(t, forever["key"].(string), "GET", "/v1/tenant", "", "", http.StatusOK); got["id"] != c.TenantID.String() {
		t.Errorf("the key opens tenant %v", got["id"])
	}
	if got, _ := s.call(t, other.Key, "GET", "/v1/api-keys", "", "", http.StatusOK); len(got["data"].([]any)) != 1 {
		t.Errorf("another tenant sees %v", got)
	}

	s.exec(t, `update app.api_keys set expires_at = now() where id = $1`, limited["id"])
	if s.works(t, limited["key"].(string)) {
		t.Error("an expired key works")
	}
	for body, fields := range map[string]map[string]string{
		`{"name":""}`: {"/name": "out_of_range"},
		`{"name":"x","expires_at":"2020-01-01T00:00:00Z"}`: {"/expires_at": "out_of_range"},
		// The year 10000 in UTC, which JSON cannot hold.
		`{"name":"x","expires_at":"9999-12-31T23:00:00-05:00"}`: {"/expires_at": "out_of_range"},
		`{"name":"x","expires_at":"tomorrow"}`:                  {"/expires_at": "invalid_format"},
	} {
		req, resp := s.createKeyReq(t, c.Key, body)
		wantFieldErrors(t, req, resp, fields)
	}
}

// Criterion 12, and design criterion 10.
func TestReplayNeverContainsTheAPIKey(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	first, _ := s.call(t, c.Key, "POST", "/v1/api-keys", `{"name":"x"}`, "k", http.StatusCreated)
	again, resp := s.call(t, c.Key, "POST", "/v1/api-keys", `{"name":"x"}`, "k", http.StatusCreated)
	if resp.Header.Get("Idempotent-Replayed") != "true" || again["id"] != first["id"] {
		t.Errorf("the second response is not a replay: %v", again)
	}
	if v, ok := again["key"]; !ok || v != nil || again["secret_redacted"] != true {
		t.Errorf("replay = %v", again)
	}

	full := first["key"].(string)
	_, secret, _ := apikey.Parse(full)
	var stored string
	if err := s.admin.QueryRow(t.Context(), `select
		(select string_agg(k::text || convert_from(response_body, 'UTF8'), '') from app.idempotency_keys k where tenant_id = $1) ||
		(select string_agg(k::text, '') from app.api_keys k where tenant_id = $1) ||
		(select string_agg(a::text, '') from app.audit_log a where tenant_id = $1)`, c.TenantID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored, first["prefix"].(string)) {
		t.Fatalf("the key is not in what was read: %s", stored)
	}
	if strings.Contains(stored, secret) || strings.Contains(s.logs.String(), secret) {
		t.Error("the secret is stored or logged")
	}
}

// Criterion 13.
func TestRevokeAPIKey(t *testing.T) {
	s := newDBServer(t)
	c, other := s.tenant(t, "DE"), s.tenant(t, "DE")
	k := s.newKey(t, c.Key, `{"name":"old"}`)
	id := k["id"].(string)

	// Nobody else's key, no unknown one, and not its own.
	for _, x := range []struct{ key, id string }{{other.Key, id}, {c.Key, uuid.NewString()}} {
		req, resp := s.revokeReq(t, x.key, x.id)
		wantProblem(t, req, resp, http.StatusNotFound, "not_found")
	}
	req, resp := s.revokeReq(t, k["key"].(string), id)
	wantProblem(t, req, resp, http.StatusConflict, "cannot_revoke_current_key")
	if !s.works(t, k["key"].(string)) {
		t.Fatal("a refused revocation took effect")
	}

	revoked := s.revoke(t, c.Key, id)
	if revoked["revoked_at"] == nil {
		t.Errorf("revoked key = %v", revoked)
	}
	if s.works(t, k["key"].(string)) {
		t.Error("a revoked key works")
	}
	again := s.revoke(t, c.Key, id)
	if again["revoked_at"] != revoked["revoked_at"] {
		t.Errorf("revoked_at moved from %v to %v", revoked["revoked_at"], again["revoked_at"])
	}
	if got := s.audits(t, id); got != "api_key api_key.create {}; api_key api_key.revoke {}" {
		t.Errorf("audit = %q", got)
	}
	// So the last key that works is always the one that asks.
	req, resp = s.revokeReq(t, c.Key, c.APIKeyID.String())
	wantProblem(t, req, resp, http.StatusConflict, "cannot_revoke_current_key")
	if n := s.activeKeys(t, c); n != 1 {
		t.Errorf("%d active keys, want 1", n)
	}
}

// Criterion 14: two keys that revoke each other at the same time would leave
// the tenant without any.
func TestKeysCannotRevokeEachOther(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	b := s.newKey(t, c.Key, `{"name":"b"}`)
	// Recording the use touches the same rows, so let it be due for both.
	s.exec(t, `update app.api_keys set last_used_at = null where tenant_id = $1`, c.TenantID)

	var other sync.WaitGroup
	racing := s.interrupted(t, "RevokeAPIKey", func() {
		other.Go(func() {
			req, resp := s.revokeReq(t, b["key"].(string), c.APIKeyID.String())
			unauthorizedShape(t, req, resp)
		})
		waitABit()
	})
	if _, resp := racing.revokeReq(t, c.Key, b["id"].(string)); resp.StatusCode != http.StatusOK {
		t.Fatalf("first revocation: %d %s; log: %s", resp.StatusCode, readAll(t, resp), racing.logs)
	}
	other.Wait()
	if !s.works(t, c.Key) || s.works(t, b["key"].(string)) {
		t.Error("want the first key to work and the second one not")
	}
}

// Criterion 15.
func TestActiveAPIKeysAreLimited(t *testing.T) {
	s := newDBServer(t)
	c, other := s.tenant(t, "DE"), s.tenant(t, "DE")
	var last string
	for s.activeKeys(t, c) < 20 {
		last = s.newKey(t, c.Key, `{"name":"x"}`)["id"].(string)
	}
	full := func() {
		t.Helper()
		req, resp := s.createKeyReq(t, c.Key, `{"name":"one too many"}`)
		wantProblem(t, req, resp, http.StatusConflict, "limit_reached")
	}
	full()
	s.newKey(t, other.Key, `{"name":"another tenant"}`)

	// A revoked key makes room, and so does an expired one.
	s.revoke(t, c.Key, last)
	last = s.newKey(t, c.Key, `{"name":"x"}`)["id"].(string)
	full()
	s.exec(t, `update app.api_keys set expires_at = now() where id = $1`, last)

	// One place is left, for one of two requests.
	var second sync.WaitGroup
	racing := s.interrupted(t, "InsertAPIKey", func() {
		second.Go(full)
		waitABit()
	})
	if _, resp := racing.createKeyReq(t, c.Key, `{"name":"x"}`); resp.StatusCode != http.StatusCreated {
		t.Fatalf("20th key: %d %s", resp.StatusCode, readAll(t, resp))
	}
	second.Wait()
	if n := s.activeKeys(t, c); n != 20 {
		t.Errorf("%d active keys, want 20", n)
	}
}

// Criterion 16: a request that was already running when its key is revoked
// finishes. The revocation does not wait for it.
func TestRevocationDoesNotWaitForARunningRequest(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	k := s.newKey(t, c.Key, `{"name":"x"}`)
	var took time.Duration
	racing := s.interrupted(t, "CreateCustomer", func() {
		start := time.Now()
		s.revoke(t, c.Key, k["id"].(string))
		took = time.Since(start)
	})
	if _, resp := racing.createCustomer(t, k["key"].(string), "c", customerJSON); resp.StatusCode != http.StatusCreated {
		t.Errorf("running request: %d %s; log: %s", resp.StatusCode, readAll(t, resp), racing.logs)
	}
	if took == 0 || took > 2*time.Second {
		t.Errorf("the revocation took %v", took)
	}
	if s.works(t, k["key"].(string)) {
		t.Error("a revoked key works")
	}
}

// Criterion 16: a write records the key's use, too, but only after it
// succeeded.
func TestWriteRecordsKeyUse(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	if _, resp := s.createCustomer(t, c.Key, "a", `{"kind":"business"}`); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if at := s.lastUsed(t, c); at != nil {
		t.Errorf("last_used_at = %v after a refused request", at)
	}
	if _, resp := s.createCustomer(t, c.Key, "b", customerJSON); resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if s.lastUsed(t, c) == nil {
		t.Error("last_used_at is not set after a write")
	}
}

// Criterion 16: a stolen key cannot make itself a successor, or revoke the
// key that revoked it, in a request that was already running.
func TestRevokedKeyManagesNoKeys(t *testing.T) {
	s := newDBServer(t)
	for name, attack := range map[string]func(dbServer, *testing.T, string, string) (*http.Request, *http.Response){
		"create": func(s dbServer, t *testing.T, key, _ string) (*http.Request, *http.Response) {
			return s.createKeyReq(t, key, `{"name":"successor"}`)
		},
		"revoke": func(s dbServer, t *testing.T, key, other string) (*http.Request, *http.Response) {
			return s.revokeReq(t, key, other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := s.tenant(t, "DE")
			stolen := s.newKey(t, c.Key, `{"name":"stolen"}`)
			racing := s.interrupted(t, "LockTenant", func() { s.revoke(t, c.Key, stolen["id"].(string)) })
			req, resp := attack(racing, t, stolen["key"].(string), c.APIKeyID.String())
			got := strings.TrimSpace(unauthorizedShape(t, req, resp))
			req, resp = s.do(t, stolen["key"].(string), "GET", "/v1/tenant", "")
			if want := strings.TrimSpace(unauthorizedShape(t, req, resp)); got != want {
				t.Errorf("answer = %s\nwant the one that any request with the key gets: %s", got, want)
			}
			if n := s.count(t, `select count(*) from app.api_keys where tenant_id = $1`, c.TenantID); n != 2 {
				t.Errorf("%d keys, want 2", n)
			}
			if !s.works(t, c.Key) {
				t.Error("the other key was revoked")
			}
		})
	}
}

// ADR 0026, criterion 14: what cmd/admin create-key makes is a key like any
// other, also when no key of the tenant works any more.
func TestTheOperatorCanReplaceTheLastKey(t *testing.T) {
	s := newDBServer(t)
	c := s.tenant(t, "DE")
	s.exec(t, `update app.api_keys set expires_at = now() - interval '1 minute' where id = $1`, c.APIKeyID)
	if s.works(t, c.Key) {
		t.Fatal("the expired key still works")
	}
	replacement, err := admin.CreateKey(t.Context(), s.admin, admin.KeyInput{TenantID: c.TenantID, Name: "replacement"})
	if err != nil {
		t.Fatal(err)
	}
	if !s.works(t, replacement.Key) || s.works(t, c.Key) {
		t.Error("want the new key to work and the old one not to")
	}
}
