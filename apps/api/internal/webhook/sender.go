package webhook

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Timeout is how long a receiver has to answer, from the DNS lookup to the
// response's headers (ADR 0009, W3).
const Timeout = 15 * time.Second

// maxResponseHeaders bounds what a receiver can make us read. Its body is
// not read at all.
const maxResponseHeaders = 16 << 10

// Sender sends signed events. It is safe for concurrent use.
type Sender struct {
	client *http.Client
}

// NewSender returns a Sender that connects to public addresses only.
func NewSender() *Sender { return NewSenderWith(guardedTransport(nil)) }

// NewSenderWith returns a Sender on another transport, for tests whose
// receiver runs on this machine.
func NewSenderWith(rt http.RoundTripper) *Sender {
	return &Sender{client: &http.Client{
		Transport: rt,
		Timeout:   Timeout,
		// A redirect is an answer that is not 2xx, so a failure.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// guardedTransport checks the address of every connection after DNS, just
// before connecting, so a name that changes its address cannot get past it.
// Connections are not kept, so no attempt skips the check, and no proxy is
// taken from the environment, because then the check would see the proxy's
// address. A nil resolver is the system's.
func guardedTransport(resolver *net.Resolver) *http.Transport {
	d := &net.Dialer{
		Resolver: resolver,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return errAddress
			}
			return checkAddress(ap.Addr())
		},
	}
	return &http.Transport{
		DialContext:            d.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: maxResponseHeaders,
	}
}

// Message is one attempt to deliver an event.
type Message struct {
	URL  string
	ID   string // the event's ID, the same on every attempt
	Body []byte
	// Secrets sign the message, one signature each: the current one, and the
	// previous one during a rotation.
	Secrets [][]byte
}

// Result is the outcome of one attempt.
type Result struct {
	Status     int           // the response's status; 0 without a response
	RetryAfter time.Duration // what the receiver asked for; 0 if nothing
	Error      string        // empty on success; never contains the URL
}

// Send makes one attempt. The error text is one of a few fixed ones, because
// Go's own errors contain the URL, and a URL can contain a token.
func (s *Sender) Send(ctx context.Context, m Message) Result {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.URL, bytes.NewReader(m.Body))
	if err != nil {
		return Result{Error: "the URL is not valid"}
	}
	now := time.Now()
	signatures := make([]string, 0, len(m.Secrets))
	for _, secret := range m.Secrets {
		signatures = append(signatures, sign(secret, m.ID, now, m.Body))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "jade-invoicing-webhooks/1")
	req.Header.Set("Webhook-Id", m.ID)
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("Webhook-Signature", strings.Join(signatures, " "))

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Error: describe(err)}
	}
	_ = resp.Body.Close()
	r := Result{Status: resp.StatusCode}
	switch {
	case r.Status >= 200 && r.Status < 300:
		return r
	case r.Status >= 300 && r.Status < 400:
		r.Error = fmt.Sprintf("response status %d; redirects are not followed", r.Status)
	default:
		r.Error = fmt.Sprintf("response status %d", r.Status)
	}
	r.RetryAfter = retryAfter(resp.Header.Get("Retry-After"), now)
	return r
}

// describe names the cause of a request without a response.
func describe(err error) string {
	var (
		timeout interface{ Timeout() bool }
		dns     *net.DNSError
		unknown x509.UnknownAuthorityError
		host    x509.HostnameError
		invalid x509.CertificateInvalidError
		record  tls.RecordHeaderError
		alert   tls.AlertError
	)
	switch {
	case errors.Is(err, errAddress):
		return errAddress.Error()
	case errors.As(err, &timeout) && timeout.Timeout():
		return fmt.Sprintf("no answer within %d seconds", int(Timeout.Seconds()))
	case errors.As(err, &dns):
		return "host name not found"
	case errors.As(err, &unknown), errors.As(err, &host), errors.As(err, &invalid):
		return "TLS certificate not valid"
	case errors.As(err, &record), errors.As(err, &alert):
		return "TLS handshake failed"
	default:
		return "connection failed"
	}
}

// retryAfter reads a Retry-After header, in seconds or as a date (RFC 9110
// §10.2.3). Anything else, and a date in the past, is no wish.
func retryAfter(v string, now time.Time) time.Duration {
	if s, err := strconv.ParseUint(v, 10, 31); err == nil {
		return time.Duration(s) * time.Second //nolint:gosec // G115: at most 31 bits
	}
	if at, err := http.ParseTime(v); err == nil {
		return max(0, at.Sub(now))
	}
	return 0
}
