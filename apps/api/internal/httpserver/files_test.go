package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/contracttest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/invoicepdf"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstoretest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/typsttest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/worker"
)

// Tests for rendering and listing PDFs (ADR 0017). "Criterion n" refers to
// the acceptance criteria listed there. They need the database, Storage, and
// Typst; each one is skipped locally, and fails in CI, when it is missing.

const testDrainToken = "test-drain-token-0123456789abcdef"

// newFileServer is newDBServer with a renderer, Storage, and the drain
// token. typst overrides the binary, to make renders fail.
func newFileServer(t *testing.T, typst string) dbServer {
	t.Helper()
	if typst == "" {
		typst = typsttest.Path(t)
	}
	r, err := invoicepdf.New(invoicepdf.Options{TypstPath: typst})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	logs := &bytes.Buffer{}
	s := dbServer{
		h: New(Config{
			Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: dbtest.APIPool(t),
			Renderer: r, Files: objstoretest.Store(t), DrainToken: testDrainToken,
		}),
		admin: dbtest.AdminPool(t),
		logs:  logs,
	}
	// Messages left by other tests and earlier runs would make drains slow
	// and their counts unpredictable.
	s.exec(t, `select pgmq.purge_queue('render_pdf')`)
	s.exec(t, `select pgmq.purge_queue('write_xrechnung')`)
	return s
}

func (s dbServer) renderMessages(t *testing.T, invoiceID string) int {
	t.Helper()
	return s.count(t, `select count(*) from pgmq.q_render_pdf where message->>'invoice_id' = $1`, invoiceID)
}

type drainReport map[string]worker.Counts

func (s dbServer) drainReq(t *testing.T, auth string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("POST", "/internal/queue/drain", strings.NewReader("{}"))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return rec.Result()
}

func (s dbServer) drain(t *testing.T) drainReport {
	t.Helper()
	resp := s.drainReq(t, "Bearer "+testDrainToken)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("drain: %d %s; log: %s", resp.StatusCode, readAll(t, resp), s.logs)
	}
	var got struct {
		Queues drainReport `json:"queues"`
	}
	decodeJSON(t, resp, &got)
	return got.Queues
}

type fileResp struct {
	Kind         string    `json:"kind"`
	ContentType  string    `json:"content_type"`
	ByteSize     int64     `json:"byte_size"`
	SHA256       string    `json:"sha256"`
	CheckedWith  []string  `json:"generator_checked_with"`
	URL          string    `json:"url"`
	URLExpiresAt time.Time `json:"url_expires_at"`
}

func (s dbServer) files(t *testing.T, key, id string) []fileResp {
	t.Helper()
	files, _ := s.filesAndStatuses(t, key, id)
	return files
}

// wantStatuses checks the statuses GET /files reports, as "kind status".
func (s dbServer) wantStatuses(t *testing.T, key, id string, want ...string) {
	t.Helper()
	if _, got := s.filesAndStatuses(t, key, id); !slices.Equal(got, want) {
		t.Errorf("statuses = %q, want %q", got, want)
	}
}

func (s dbServer) filesAndStatuses(t *testing.T, key, id string) ([]fileResp, []string) {
	t.Helper()
	req, resp := s.do(t, key, "GET", "/v1/invoices/"+id+"/files", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("files: %d %s; log: %s", resp.StatusCode, readAll(t, resp), s.logs)
	}
	contracttest.ValidateResponse(t, req, resp)
	var got struct {
		Data     []fileResp `json:"data"`
		Statuses []struct {
			Kind   string `json:"kind"`
			Status string `json:"status"`
		} `json:"statuses"`
	}
	decodeJSON(t, resp, &got)
	statuses := []string{}
	for _, x := range got.Statuses {
		statuses = append(statuses, x.Kind+" "+x.Status)
	}
	return got.Data, statuses
}

func download(t *testing.T, u string) []byte {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download: %d %s", resp.StatusCode, b)
	}
	return b
}

// A private customer without an email address, so the document has no
// XRechnung and the tests of the PDF queue see one file (ADR 0020).
const privateCustomerJSON = `{"kind":"individual","name":"Max Beispiel","address_line1":"Musterstraße 1",` +
	`"city":"Berlin","post_code":"10115","country_code":"DE"}`

// issuedGerman returns a tenant and one issued German invoice with a PDF only.
func (s dbServer) issuedGerman(t *testing.T) (admin.Created, string, string) {
	t.Helper()
	c := s.tenant(t, "DE")
	s.completeSeller(t, c)
	cust := s.newCustomer(t, c, privateCustomerJSON)["id"].(string)
	id := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	return c, cust, id
}

// Criterion 1.
func TestIssuingEnqueuesOneRender(t *testing.T) {
	s := newFileServer(t, "")
	c, cust, id := s.issuedGerman(t)
	if n := s.renderMessages(t, id); n != 1 {
		t.Errorf("invoice: %d render messages, want 1", n)
	}

	credit := s.newInvoice(t, c, fmt.Sprintf(`{"document_type":"credit_note","preceding_invoice_id":%q,"supply_date":"2026-10-30",`+
		`"lines":[{"name":"Discount","quantity":"1","unit_price":"50.00","tax_rate":"19"}]}`, id))["id"].(string)
	s.issueOK(t, c, credit)
	if n := s.renderMessages(t, credit); n != 1 {
		t.Errorf("credit note: %d render messages, want 1", n)
	}

	other := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	correction := s.newInvoice(t, c, fmt.Sprintf(`{"document_type":"corrected_invoice","preceding_invoice_id":%q,"supply_date":"2026-10-30",`+
		`"lines":%s}`, other, deLines))["id"].(string)
	s.issueOK(t, c, correction)
	if n := s.renderMessages(t, correction); n != 1 {
		t.Errorf("corrected invoice: %d render messages, want 1", n)
	}

	third := s.issueOK(t, c, s.readyDraft(t, c, cust))["id"].(string)
	req, resp := s.voidReq(t, c.Key, third, "Wrong customer")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("void: %d %s", resp.StatusCode, readAll(t, resp))
	}
	contracttest.ValidateResponse(t, req, resp)
	var voided struct {
		CreditNote invoiceResp `json:"credit_note"`
	}
	decodeJSON(t, resp, &voided)
	if n := s.renderMessages(t, voided.CreditNote["id"].(string)); n != 1 {
		t.Errorf("void credit note: %d render messages, want 1", n)
	}
	if n := s.renderMessages(t, third); n != 1 {
		t.Errorf("voided invoice: %d render messages, want 1 (its own, from issue)", n)
	}

	// A failed issue enqueues nothing.
	s.exec(t, `update app.seller_profiles set legal_name = null where tenant_id = $1`, c.TenantID)
	draft := s.readyDraft(t, c, cust)
	_, resp = s.issueReq(t, c.Key, draft, uuid.NewString(), nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("issue incomplete: %d, want 409", resp.StatusCode)
	}
	if n := s.renderMessages(t, draft); n != 0 {
		t.Errorf("failed issue: %d render messages, want 0", n)
	}
}

// Criteria 2 and 3.
func TestDrainRendersAndFilesListsThePDF(t *testing.T) {
	s := newFileServer(t, "")
	c, cust, id := s.issuedGerman(t)
	draft := s.readyDraft(t, c, cust)

	// Before the drain, and for a draft: an empty list.
	if got := s.files(t, c.Key, id); len(got) != 0 {
		t.Errorf("files before drain = %v", got)
	}
	if got := s.files(t, c.Key, draft); len(got) != 0 {
		t.Errorf("files of a draft = %v", got)
	}
	s.wantStatuses(t, c.Key, id, "pdf pending")
	s.wantStatuses(t, c.Key, draft)

	report := s.drain(t)
	if r := report["render_pdf"]; r.Done != 1 || r.Failed != 0 || r.GivenUp != 0 {
		t.Fatalf("drain report = %+v; log: %s", report, s.logs)
	}
	if n := s.renderMessages(t, id); n != 0 {
		t.Errorf("%d messages left after a successful render", n)
	}

	before := time.Now()
	got := s.files(t, c.Key, id)
	if len(got) != 1 {
		t.Fatalf("files = %v", got)
	}
	s.wantStatuses(t, c.Key, id, "pdf ready")
	f := got[0]
	if f.Kind != "pdf" || f.ContentType != "application/pdf" {
		t.Errorf("file = %+v", f)
	}
	body := download(t, f.URL)
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != f.SHA256 || int64(len(body)) != f.ByteSize {
		t.Errorf("downloaded %d bytes with SHA-256 %x; listed %d, %s", len(body), sum, f.ByteSize, f.SHA256)
	}
	if !bytes.HasPrefix(body, []byte("%PDF-")) {
		t.Error("download is not a PDF")
	}
	if d := f.URLExpiresAt.Sub(before); d < 4*time.Minute+50*time.Second || d > 5*time.Minute+10*time.Second {
		t.Errorf("url_expires_at is %v after the request, want 5 minutes", d)
	}
	if u, _ := url.Parse(f.URL); u.Query().Get("X-Amz-Expires") != "300" {
		t.Errorf("URL expires after %q seconds, want 300", u.Query().Get("X-Amz-Expires"))
	}

	// Another tenant cannot see the document.
	other := s.tenant(t, "DE")
	req, resp := s.do(t, other.Key, "GET", "/v1/invoices/"+id+"/files", "")
	wantProblem(t, req, resp, http.StatusNotFound, "not_found")
}

// Criterion 4.
func TestRenderIsNeverRepeated(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.drain(t)
	first := s.files(t, c.Key, id)

	// A second message for the same document, as after a crash between
	// upload and archive, renders nothing and leaves one row.
	s.exec(t, `select pgmq.send('render_pdf', jsonb_build_object('tenant_id', $1::text, 'invoice_id', $2::text))`, c.TenantID, id)
	if r := s.drain(t)["render_pdf"]; r.Done != 1 {
		t.Errorf("second drain = %+v", r)
	}
	if !strings.Contains(s.logs.String(), "file already made") {
		t.Errorf("no 'file already made' log; log: %s", s.logs)
	}
	second := s.files(t, c.Key, id)
	if len(second) != 1 || second[0].SHA256 != first[0].SHA256 {
		t.Errorf("files after a repeated message = %+v, want %+v", second, first)
	}
	if n := s.count(t, `select count(*) from app.invoice_files where invoice_id = $1`, id); n != 1 {
		t.Errorf("%d rows", n)
	}
}

// Criterion 5.
func TestFailingRenderIsGivenUpAfterFiveAttempts(t *testing.T) {
	s := newFileServer(t, filepath.Join(t.TempDir(), "no-typst"))
	c, _, id := s.issuedGerman(t)
	for i := 1; i <= 5; i++ {
		s.wantStatuses(t, c.Key, id, "pdf pending")
		if i > 1 {
			// The minute of visibility timeout passes.
			s.exec(t, `update pgmq.q_render_pdf set vt = now() where message->>'invoice_id' = $1`, id)
		}
		r := s.drain(t)["render_pdf"]
		wantGivenUp := 0
		if i == 5 {
			wantGivenUp = 1
		}
		if r.Failed != 1 || r.GivenUp != wantGivenUp || r.Done != 0 {
			t.Fatalf("drain %d = %+v; log: %s", i, r, s.logs)
		}
	}
	if n := s.renderMessages(t, id); n != 0 {
		t.Errorf("%d messages left after giving up", n)
	}
	if n := s.count(t, `select count(*) from pgmq.a_render_pdf where message->>'invoice_id' = $1`, id); n != 1 {
		t.Errorf("%d archived messages, want 1", n)
	}
	s.exec(t, `update pgmq.q_render_pdf set vt = now()`)
	if r := s.drain(t)["render_pdf"]; r != (worker.Counts{}) {
		t.Errorf("drain after giving up = %+v", r)
	}
	if got := s.files(t, c.Key, id); len(got) != 0 {
		t.Errorf("files = %v", got)
	}
	s.wantStatuses(t, c.Key, id, "pdf failed")
	// The cause is for the operator's log only.
	if _, resp := s.do(t, c.Key, "GET", "/v1/invoices/"+id+"/files", ""); bytes.Contains(readAll(t, resp), []byte("typst")) {
		t.Error("the response shows an internal error")
	}
}

// Criterion 5: one bad message does not hold up the others.
func TestFailingMessageDoesNotBlockOthers(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	// A message for a tenant that does not exist fails at every attempt;
	// it is sent first, so it is read before the good one.
	s.exec(t, `select pgmq.purge_queue('render_pdf')`)
	s.exec(t, `select pgmq.send('render_pdf', jsonb_build_object('tenant_id', 'not-a-uuid', 'invoice_id', $1::text))`, id)
	s.exec(t, `select pgmq.send('render_pdf', jsonb_build_object('tenant_id', $1::text, 'invoice_id', $2::text))`, c.TenantID, id)
	r := s.drain(t)["render_pdf"]
	if r.Done != 1 || r.Failed != 1 {
		t.Fatalf("drain = %+v; log: %s", r, s.logs)
	}
	if got := s.files(t, c.Key, id); len(got) != 1 {
		t.Errorf("files = %v", got)
	}
}

// Criterion 6.
func TestDrainNeedsTheToken(t *testing.T) {
	s := newFileServer(t, "")
	for name, auth := range map[string]string{
		"none":         "",
		"wrong":        "Bearer " + strings.Repeat("x", len(testDrainToken)),
		"prefix":       "Bearer " + testDrainToken[:10],
		"basic scheme": "Basic " + testDrainToken,
	} {
		resp := s.drainReq(t, auth)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, resp.StatusCode)
		}
		var p map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&p)
		if p["code"] != "unauthorized" {
			t.Errorf("%s: problem = %v", name, p)
		}
	}

	// Without a configured token nothing gets in, not even an empty bearer.
	logs := &bytes.Buffer{}
	unset := dbServer{h: New(Config{Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: dbtest.APIPool(t)})}
	for _, auth := range []string{"", "Bearer ", "Bearer " + testDrainToken} {
		if resp := unset.drainReq(t, auth); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("token unset, %q: status %d, want 401", auth, resp.StatusCode)
		}
	}
}

// Criterion 4: a crash after the upload but before the row. The insert is
// made to fail; the retry stores the same object and inserts the row once.
func TestRetryAfterUploadWithoutRow(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.exec(t, `revoke insert on app.invoice_files from jade_api`)
	// t.Context is canceled by the time cleanups run.
	t.Cleanup(func() { _, _ = s.admin.Exec(context.Background(), `grant insert on app.invoice_files to jade_api`) })
	if r := s.drain(t)["render_pdf"]; r.Failed != 1 {
		t.Fatalf("drain with the insert failing = %+v", r)
	}
	s.exec(t, `grant insert on app.invoice_files to jade_api`)
	s.exec(t, `update pgmq.q_render_pdf set vt = now() where message->>'invoice_id' = $1`, id)
	if r := s.drain(t)["render_pdf"]; r.Done != 1 {
		t.Fatalf("retry = %+v; log: %s", r, s.logs)
	}
	got := s.files(t, c.Key, id)
	if len(got) != 1 {
		t.Fatalf("files = %v", got)
	}
	sum := sha256.Sum256(download(t, got[0].URL))
	if hex.EncodeToString(sum[:]) != got[0].SHA256 {
		t.Error("stored object does not match the row")
	}
}

// Criterion 5: a message read more often than allowed, because an attempt
// died before it was counted, is given up without another render.
func TestOverReadMessageIsGivenUpUnhandled(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.exec(t, `update pgmq.q_render_pdf set read_ct = 5 where message->>'invoice_id' = $1`, id)
	if r := s.drain(t)["render_pdf"]; r.GivenUp != 1 || r.Done != 0 {
		t.Fatalf("drain = %+v", r)
	}
	if got := s.files(t, c.Key, id); len(got) != 0 {
		t.Errorf("rendered on the 6th read: %v", got)
	}
	s.wantStatuses(t, c.Key, id, "pdf failed")
}

// D10: without Storage the render queue is not read, so its messages keep
// all their attempts until Storage is configured.
func TestMessagesWaitWithoutStorage(t *testing.T) {
	s := newFileServer(t, "")
	_, _, id := s.issuedGerman(t)
	logs := &bytes.Buffer{}
	r, err := invoicepdf.New(invoicepdf.Options{TypstPath: typsttest.Path(t)})
	if err != nil {
		t.Fatal(err)
	}
	bare := dbServer{h: New(Config{
		Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: dbtest.APIPool(t), DrainToken: testDrainToken, Renderer: r,
	}), admin: s.admin, logs: logs}
	if r, ok := bare.drain(t)["render_pdf"]; ok {
		t.Errorf("render queue read without Storage: %+v", r)
	}
	if n := s.count(t, `select count(*) from pgmq.q_render_pdf where message->>'invoice_id' = $1 and read_ct = 0`, id); n != 1 {
		t.Errorf("%d unread messages, want 1", n)
	}
}

// D5: the scheduled function calls the drain endpoint only when Vault holds
// its URL and token and a message is visible, in whatever queue (ADR 0022,
// criterion 14).
func TestScheduledDrainRequest(t *testing.T) {
	s := newFileServer(t, "")
	call := func() bool {
		var id *int64
		if err := s.admin.QueryRow(t.Context(), `select app.request_queue_drain()`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id != nil
	}
	deleteSecrets := func() {
		_, _ = s.admin.Exec(context.Background(), `delete from vault.secrets where name in ('drain_url', 'drain_token')`)
	}
	deleteSecrets()
	t.Cleanup(deleteSecrets)

	s.exec(t, `select pgmq.purge_queue('webhook_deliveries')`)
	_, _, _ = s.issuedGerman(t)
	if call() {
		t.Error("called without Vault secrets")
	}
	s.exec(t, `select vault.create_secret('http://127.0.0.1:9/internal/queue/drain', 'drain_url')`)
	s.exec(t, `select vault.create_secret('test-token', 'drain_token')`)
	if !call() {
		t.Error("no call with secrets and a waiting message")
	}
	s.exec(t, `select pgmq.purge_queue('render_pdf')`)
	if call() {
		t.Error("called with empty queues")
	}
	s.exec(t, `select pgmq.send('write_xrechnung', '{}')`)
	if !call() {
		t.Error("no call with an XRechnung waiting")
	}
	s.exec(t, `select pgmq.purge_queue('write_xrechnung')`)
	s.exec(t, `select pgmq.send('webhook_deliveries', '{}', 60)`)
	if call() {
		t.Error("called for a message that is not due")
	}
	s.exec(t, `update pgmq.q_webhook_deliveries set vt = now()`)
	if !call() {
		t.Error("no call for a waiting webhook")
	}
	s.exec(t, `select pgmq.purge_queue('webhook_deliveries')`)
}

// Tests for ADR 0019. "Criterion n" below refers to the list there.

// Criterion 1: reading a message counts as an attempt, so a drain reads only
// what it starts. Under slow renders the other messages keep all attempts.
func TestDrainCountsOnlyWhatItStarts(t *testing.T) {
	s := newFileServer(t, "")
	for range 3 {
		s.exec(t, `select pgmq.send('render_pdf', '{}')`)
	}
	d := worker.Drainer{
		Pool: s.admin, Log: slog.New(slog.DiscardHandler), Budget: 100 * time.Millisecond, MessageTimeout: time.Second,
		Queues: []worker.Queue{{
			Name: worker.RenderQueue, MaxAttempts: 5, Visibility: time.Minute,
			Handle: func(context.Context, worker.Message) error {
				time.Sleep(150 * time.Millisecond) // one message uses up the budget
				return nil
			},
		}},
	}
	report, err := d.Drain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r := report["render_pdf"]; r.Done != 1 {
		t.Errorf("report = %+v, want 1 done", r)
	}
	if n := s.count(t, `select count(*) from pgmq.q_render_pdf where read_ct = 0`); n != 2 {
		t.Errorf("%d messages never read, want 2", n)
	}
	s.exec(t, `select pgmq.purge_queue('render_pdf')`)
}

// failedRender issues a German invoice whose PDF is given up.
func (s dbServer) failedRender(t *testing.T) (c admin.Created, id string) {
	t.Helper()
	c, _, id = s.issuedGerman(t)
	s.exec(t, `update pgmq.q_render_pdf set read_ct = 5 where message->>'invoice_id' = $1`, id)
	if r := s.drain(t)["render_pdf"]; r.GivenUp != 1 {
		t.Fatalf("drain = %+v; log: %s", r, s.logs)
	}
	s.wantStatuses(t, c.Key, id, "pdf failed")
	return c, id
}

// Criterion 10: an operator queues a failed file again and gets exactly one
// file, whatever is repeated.
func TestRequeueFailedFile(t *testing.T) {
	s := newFileServer(t, "")
	c, id := s.failedRender(t)
	other, otherID := s.failedRender(t)
	invoice := uuid.MustParse(id)

	got, err := admin.RequeueFiles(t.Context(), s.admin, &invoice)
	if err != nil {
		t.Fatal(err)
	}
	if want := []admin.RequeuedFile{{TenantID: c.TenantID, InvoiceID: invoice, Kind: "pdf"}}; !slices.Equal(got, want) {
		t.Errorf("requeued %v, want %v", got, want)
	}
	s.wantStatuses(t, c.Key, id, "pdf pending")
	s.wantStatuses(t, other.Key, otherID, "pdf failed")
	if n := s.count(t, `select count(*) from app.audit_log where subject_id = $1 and action = 'invoice_file.requeue'
		and actor_type = 'system' and details = '{"kind": "pdf"}'`, id); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}

	// While it waits, asking again changes nothing.
	again := func(state string) {
		t.Helper()
		if got, err := admin.RequeueFiles(t.Context(), s.admin, &invoice); err != nil || len(got) != 0 {
			t.Errorf("requeue of a %s file = %v, %v; want nothing", state, got, err)
		}
	}
	again("pending")
	if n := s.renderMessages(t, id); n != 1 {
		t.Errorf("%d messages, want 1", n)
	}
	if r := s.drain(t)["render_pdf"]; r.Done != 1 {
		t.Fatalf("drain = %+v; log: %s", r, s.logs)
	}
	s.wantStatuses(t, c.Key, id, "pdf ready")
	again("ready")
	if n := s.renderMessages(t, id); n != 0 {
		t.Errorf("%d messages for a file that exists", n)
	}
	if n := s.count(t, `select count(*) from app.invoice_files where invoice_id = $1`, id); n != 1 {
		t.Errorf("%d files, want 1", n)
	}
	if n := s.count(t, `select count(*) from app.invoice_file_jobs where invoice_id = $1`, id); n != 0 {
		t.Errorf("%d jobs left for a finished file", n)
	}
}

// Criterion 10: after an outage every failed file goes back in one call.
func TestRequeueEveryFailedFile(t *testing.T) {
	s := newFileServer(t, "")
	_, first := s.failedRender(t)
	_, second := s.failedRender(t)
	got, err := admin.RequeueFiles(t.Context(), s.admin, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, second} {
		if !slices.ContainsFunc(got, func(f admin.RequeuedFile) bool { return f.InvoiceID.String() == id }) {
			t.Errorf("%s was not requeued: %v", id, got)
		}
		if n := s.renderMessages(t, id); n != 1 {
			t.Errorf("%s: %d messages, want 1", id, n)
		}
	}
}

// Criterion 9: a file that exists is never reported as failed, even when its
// message comes back too often because archiving it failed.
func TestExistingFileIsNeverFailed(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.drain(t)
	s.exec(t, `select pgmq.send('render_pdf', jsonb_build_object('tenant_id', $1::text, 'invoice_id', $2::text))`, c.TenantID, id)
	s.exec(t, `update pgmq.q_render_pdf set read_ct = 5`)
	if r := s.drain(t)["render_pdf"]; r.GivenUp != 1 {
		t.Fatalf("drain = %+v", r)
	}
	s.wantStatuses(t, c.Key, id, "pdf ready")
	if n := s.count(t, `select count(*) from app.invoice_file_jobs where invoice_id = $1`, id); n != 0 {
		t.Errorf("%d jobs for a file that exists", n)
	}
	// The previous version of the API makes files without ending their jobs.
	s.exec(t, `insert into app.invoice_file_jobs (tenant_id, invoice_id, kind) values ($1, $2, 'pdf')`, c.TenantID, id)
	s.wantStatuses(t, c.Key, id, "pdf ready")
}

// A document issued by the previous version, between the migration and the
// deployment, has a message but no job. Its failure must still show.
func TestFailureWithoutAJobIsRecorded(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.exec(t, `delete from app.invoice_file_jobs where invoice_id = $1`, id)
	s.exec(t, `update pgmq.q_render_pdf set read_ct = 5 where message->>'invoice_id' = $1`, id)
	s.drain(t)
	s.wantStatuses(t, c.Key, id, "pdf failed")
}

// Criterion 9: the failure is recorded before the message leaves the queue,
// so a file never stays pending with nothing working on it. A message that
// names no document has nothing to record and is archived.
func TestGivingUpRecordsTheFailureFirst(t *testing.T) {
	s := newFileServer(t, "")
	c, _, id := s.issuedGerman(t)
	s.exec(t, `update pgmq.q_render_pdf set read_ct = 5`)
	s.exec(t, `revoke insert, update on app.invoice_file_jobs from jade_api`)
	restore := `grant insert, update (status) on app.invoice_file_jobs to jade_api`
	t.Cleanup(func() { _, _ = s.admin.Exec(context.Background(), restore) })
	if resp := s.drainReq(t, "Bearer "+testDrainToken); resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("drain that cannot record the failure: %d, want 500", resp.StatusCode)
	}
	if n := s.renderMessages(t, id); n != 1 {
		t.Fatalf("%d messages, want 1: the failure is not recorded yet", n)
	}
	s.exec(t, restore)
	s.exec(t, `update pgmq.q_render_pdf set vt = now()`)
	s.exec(t, `select pgmq.send('render_pdf', '{"tenant_id": "not-a-uuid"}')`)
	s.exec(t, `update pgmq.q_render_pdf set read_ct = 5 where message->>'tenant_id' = 'not-a-uuid'`)
	if r := s.drain(t)["render_pdf"]; r.GivenUp != 2 {
		t.Fatalf("drain = %+v; log: %s", r, s.logs)
	}
	s.wantStatuses(t, c.Key, id, "pdf failed")
	if n := s.count(t, `select count(*) from pgmq.q_render_pdf`); n != 0 {
		t.Errorf("%d messages left", n)
	}
}

// withFiles is s with another store.
func (s dbServer) withFiles(t *testing.T, files *objstore.Store) dbServer {
	t.Helper()
	logs := &bytes.Buffer{}
	return dbServer{
		h:     New(Config{Logger: slog.New(slog.NewTextHandler(logs, nil)), DB: dbtest.APIPool(t), Files: files}),
		admin: s.admin, logs: logs,
	}
}
