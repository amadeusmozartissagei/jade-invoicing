package webhook

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"golang.org/x/net/dns/dnsmessage"
)

const token = "path-token-123"

// receiver runs a handler as https://hooks.example.com and returns a Sender
// that reaches it.
func receiver(t *testing.T, h http.HandlerFunc) (*Sender, string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	tr := guardedTransport(nil)
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	tr.TLSClientConfig = &tls.Config{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	return NewSenderWith(tr), "https://hooks.example.com/" + token
}

// Criterion 7: the reference library accepts what we sign.
func TestSignatureWithReferenceLibrary(t *testing.T) {
	current, previous, other := NewSecret(), NewSecret(), NewSecret()
	body := []byte(`{"type": "invoice.issued"}`)
	var got http.Header
	var gotBody []byte
	s, u := receiver(t, func(_ http.ResponseWriter, r *http.Request) {
		got = r.Header
		gotBody, _ = io.ReadAll(r.Body)
	})
	for name, tc := range map[string]struct {
		secrets, accept, reject [][]byte
	}{
		"one secret":      {[][]byte{current}, [][]byte{current}, [][]byte{previous, other}},
		"during rotation": {[][]byte{current, previous}, [][]byte{current, previous}, [][]byte{other}},
	} {
		if r := s.Send(t.Context(), Message{URL: u, ID: "evt-1", Body: body, Secrets: tc.secrets}); r != (Result{Status: 200}) {
			t.Fatalf("%s: %+v", name, r)
		}
		if string(gotBody) != string(body) || got.Get("webhook-id") != "evt-1" || got.Get("Content-Type") != "application/json" {
			t.Errorf("%s: got %q with %v", name, gotBody, got)
		}
		verify := func(secret []byte) error {
			wh, err := standardwebhooks.NewWebhook(FormatSecret(secret))
			if err != nil {
				t.Fatal(err)
			}
			return wh.Verify(gotBody, got)
		}
		for i, secret := range tc.accept {
			if err := verify(secret); err != nil {
				t.Errorf("%s: secret %d: %v", name, i, err)
			}
		}
		for i, secret := range tc.reject {
			if verify(secret) == nil {
				t.Errorf("%s: wrong secret %d verifies", name, i)
			}
		}
	}
}

// Criterion 8: what is a success, and what each failure is called. No text
// contains the URL.
func TestOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    Result
	}{
		"200": {func(http.ResponseWriter, *http.Request) {}, Result{Status: 200}},
		"204": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }, Result{Status: 204}},
		"404": {http.NotFound, Result{Status: 404, Error: "response status 404"}},
		"410": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(410) }, Result{Status: 410, Error: "response status 410"}},
		"503 with a wish": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(503)
		}, Result{Status: 503, RetryAfter: 10 * time.Minute, Error: "response status 503"}},
		"endless body": {func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				if _, err := fmt.Fprintln(w, "still here"); err != nil {
					return
				}
			}
		}, Result{Status: 200}},
		"huge header": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Large", strings.Repeat("x", 1<<20))
		}, Result{Error: "connection failed"}},
		"dropped connection": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, Result{Error: "connection failed"}},
	} {
		s, u := receiver(t, tc.handler)
		start := time.Now()
		if got := s.Send(t.Context(), Message{URL: u}); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s: took %v", name, took)
		}
	}
}

// Criterion 8: a redirect fails and is not followed.
func TestRedirectIsNotFollowed(t *testing.T) {
	var calls atomic.Int32
	for _, status := range []int{301, 302, 307, 308} {
		calls.Store(0)
		s, u := receiver(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(status)
		})
		r := s.Send(t.Context(), Message{URL: u})
		if r.Status != status || r.Error == "" || calls.Load() != 1 {
			t.Errorf("%d: %+v after %d calls", status, r, calls.Load())
		}
	}
}

// Criterion 8: a receiver that never answers costs the timeout, no more.
func TestTimeout(t *testing.T) {
	s, u := receiver(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if s.client.Timeout != 15*time.Second {
		t.Errorf("timeout = %v, want 15s", s.client.Timeout)
	}
	s.client.Timeout = 50 * time.Millisecond
	if r := s.Send(t.Context(), Message{URL: u}); r != (Result{Error: "no answer within 15 seconds"}) {
		t.Errorf("result = %+v", r)
	}
}

// An unknown certificate authority, a name that does not exist, and a
// receiver that does not speak TLS.
func TestConnectionErrorsHaveFixedTexts(t *testing.T) {
	s, u := receiver(t, func(http.ResponseWriter, *http.Request) {})
	tr := s.client.Transport.(*http.Transport)
	tr.TLSClientConfig = &tls.Config{}
	if r := s.Send(t.Context(), Message{URL: u}); r.Error != "TLS certificate not valid" {
		t.Errorf("unknown authority: %+v", r)
	}
	tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.DNSError{Err: "no such host", Name: token, IsNotFound: true}
	}
	if r := s.Send(t.Context(), Message{URL: u}); r.Error != "host name not found" {
		t.Errorf("unknown host: %+v", r)
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, plain.Listener.Addr().String())
	}
	if r := s.Send(t.Context(), Message{URL: u}); r.Error == "" || strings.Contains(r.Error, token) {
		t.Errorf("plain HTTP: %+v", r)
	}
	if r := s.Send(t.Context(), Message{URL: "https://hooks.example.com/%zz" + token}); r.Error != "the URL is not valid" {
		t.Errorf("broken URL: %+v", r)
	}
}

// listen counts the connections that reach this machine.
func listen(t *testing.T, network, address string) (port string, connections *atomic.Int32) {
	t.Helper()
	l, err := net.Listen(network, address)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", address, err)
	}
	t.Cleanup(func() { _ = l.Close() })
	connections = &atomic.Int32{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ = net.SplitHostPort(l.Addr().String())
	return port, connections
}

// Criterion 11: the production Sender never opens a connection to this
// machine, however the address is written.
func TestInternalAddressIsNeverContacted(t *testing.T) {
	port, connections := listen(t, "tcp4", "127.0.0.1:0")
	s := NewSender()
	for _, host := range []string{"127.0.0.1", "localhost", "[::ffff:127.0.0.1]", "[::ffff:7f00:1]", "[::1]", "0.0.0.0"} {
		r := s.Send(t.Context(), Message{URL: "https://" + net.JoinHostPort(strings.Trim(host, "[]"), port) + "/"})
		if r.Error != "address not allowed" {
			t.Errorf("%s: %+v", host, r)
		}
	}
	if n := connections.Load(); n != 0 {
		t.Errorf("%d connections", n)
	}
	// The listener works, so zero connections mean something.
	c, err := net.Dial("tcp4", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

// Criterion 11: a name that answers with a public address when it is looked
// up first, and with a private one when the connection is made.
func TestNameThatChangesItsAddress(t *testing.T) {
	port, connections := listen(t, "tcp4", "127.0.0.1:0")
	resolver := fakeDNS(t, "1.1.1.1", "127.0.0.1")
	first, err := resolver.LookupNetIP(t.Context(), "ip4", "rebind.example.com.")
	if err != nil || len(first) != 1 || checkAddress(first[0]) != nil {
		t.Fatalf("first lookup = %v, %v; want a public address", first, err)
	}
	u := (&url.URL{Scheme: "https", Host: net.JoinHostPort("rebind.example.com.", port)}).String()
	if r := NewSenderWith(guardedTransport(resolver)).Send(t.Context(), Message{URL: u}); r.Error != "address not allowed" {
		t.Errorf("result = %+v", r)
	}
	if n := connections.Load(); n != 0 {
		t.Errorf("%d connections", n)
	}
}

// fakeDNS answers each A query with the next address, and keeps the last.
func fakeDNS(t *testing.T, answers ...string) *net.Resolver {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			m.Response, m.Additionals = true, nil
			if q := m.Questions[0]; q.Type == dnsmessage.TypeA {
				m.Answers = []dnsmessage.Resource{{
					Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class},
					Body:   &dnsmessage.AResource{A: netip.MustParseAddr(answers[0]).As4()},
				}}
				if len(answers) > 1 {
					answers = answers[1:]
				}
			}
			if out, err := m.Pack(); err == nil {
				_, _ = conn.WriteTo(out, from)
			}
		}
	}()
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "udp4", conn.LocalAddr().String())
	}}
}

// Criterion 11: nothing gets around the check. With a proxy from the
// environment it would see the proxy's address, and an attempt on a kept
// connection would not be checked at all.
func TestTransportHasNoWayAroundTheCheck(t *testing.T) {
	tr := guardedTransport(nil)
	if tr.Proxy != nil {
		t.Error("the transport asks for a proxy")
	}
	if !tr.DisableKeepAlives {
		t.Error("the transport keeps connections")
	}
}
