package webhook

import (
	"bytes"
	"encoding/base64"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// "Criterion n" refers to the acceptance criteria of ADR 0022.

// Criterion 9: the Standard Webhooks schedule, spread by 10% to either side.
func TestScheduleOfTenAttempts(t *testing.T) {
	want := []time.Duration{
		5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
		10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
	}
	for i, w := range want {
		for _, random := range []float64{0, 0.5, 1} {
			got, ok := NextAttempt(i+1, 0, random)
			exact := time.Duration(float64(w) * (0.9 + 0.2*random))
			// Rounded up to a whole second, which pgmq counts in.
			if !ok || got < exact-time.Millisecond || got > exact+time.Second || got%time.Second != 0 {
				t.Errorf("after failure %d, random %v: %v, %v; want about %v", i+1, random, got, ok, exact)
			}
		}
	}
	if d, ok := NextAttempt(10, time.Hour, 0.5); ok {
		t.Errorf("an 11th attempt after %v", d)
	}
}

// Criterion 9: Retry-After lengthens a wait, never shortens it, and has a cap.
func TestRetryAfterOnlyLengthensTheWait(t *testing.T) {
	for _, tc := range []struct {
		failed      int
		asked, want time.Duration
	}{
		{1, 10 * time.Minute, 10 * time.Minute},
		{2, time.Second, 5 * time.Minute},
		{1, 48 * time.Hour, 24 * time.Hour},
	} {
		if got, ok := NextAttempt(tc.failed, tc.asked, 0.5); !ok || got != tc.want {
			t.Errorf("after failure %d, asked %v: %v, want %v", tc.failed, tc.asked, got, tc.want)
		}
	}

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	for header, want := range map[string]time.Duration{
		"":                              0,
		"120":                           2 * time.Minute,
		"-1":                            0,
		"soon":                          0,
		"99999999999999999999":          0,
		"Sat, 26 Dec 2026 12:01:00 GMT": time.Minute,
		"Sat, 26 Dec 2026 11:00:00 GMT": 0,
	} {
		if got := retryAfter(header, now); got != want {
			t.Errorf("Retry-After %q = %v, want %v", header, got, want)
		}
	}
}

const (
	testKey1 = "k1:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE="
	testKey2 = "k2:YWJjZGVmZ2hpamFiY2RlZmdoaWphYmNkZWZnaGlqYWI="
)

func keyring(t *testing.T, s string) *Keyring {
	t.Helper()
	k, err := ParseKeyring(s)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Criterion 2.
func TestSealedSecretOpensOnlyForItsEndpointAndKey(t *testing.T) {
	old := keyring(t, testKey1)
	endpoint, secret := uuid.New(), NewSecret()
	sealed, keyID := old.Seal(endpoint, secret)
	if keyID != "k1" {
		t.Errorf("key ID = %q", keyID)
	}
	if bytes.Contains(sealed, secret) {
		t.Error("the secret is stored in plain")
	}
	if again, _ := old.Seal(endpoint, secret); bytes.Equal(again, sealed) {
		t.Error("two encryptions are equal, so the nonce is reused")
	}

	// A new key in front: old secrets still open, new ones use the new key.
	both := keyring(t, testKey2+", "+testKey1)
	if got, err := both.Open(endpoint, "k1", sealed); err != nil || !bytes.Equal(got, secret) {
		t.Errorf("open with the old key = %x, %v", got, err)
	}
	if _, keyID := both.Seal(endpoint, secret); keyID != "k2" {
		t.Errorf("new secrets use key %q, want k2", keyID)
	}

	if _, err := old.Open(uuid.New(), "k1", sealed); err == nil {
		t.Error("the secret opens for another endpoint")
	}
	if _, err := both.Open(endpoint, "k2", sealed); err == nil {
		t.Error("the secret opens with another key")
	}
	if _, err := keyring(t, testKey2).Open(endpoint, "k1", sealed); err == nil {
		t.Error("the secret opens without its key")
	}
	if _, err := old.Open(endpoint, "k1", []byte("short")); err == nil {
		t.Error("a truncated ciphertext opens")
	}
}

func TestBadKeyringIsRefusedWithoutShowingIt(t *testing.T) {
	_, material, _ := strings.Cut(testKey1, ":")
	for name, s := range map[string]string{
		"empty":         "",
		"no ID":         material,
		"empty ID":      ":" + material,
		"not base64":    "k1:" + material[:43] + "!",
		"short key":     "k1:" + base64.StdEncoding.EncodeToString([]byte("too short")),
		"AES-128 key":   "k1:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef")),
		"same ID twice": testKey1 + "," + testKey1,
		"empty entry":   testKey1 + ",",
	} {
		_, err := ParseKeyring(s)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), material[:20]) {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
}

func TestSecretFormat(t *testing.T) {
	encoded, ok := strings.CutPrefix(FormatSecret(NewSecret()), "whsec_")
	b, err := base64.StdEncoding.DecodeString(encoded)
	if !ok || err != nil || len(b) != 32 {
		t.Errorf("secret %q is not whsec_ and 32 bytes", encoded)
	}
	if bytes.Equal(NewSecret(), NewSecret()) {
		t.Error("two secrets are equal")
	}
}

// Criterion 11: the first and last address of each refused block, and the
// public neighbours of some.
func TestOnlyPublicAddressesAreAllowed(t *testing.T) {
	refused := []string{
		"0.0.0.0", "0.255.255.255", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.127.255.255",
		"127.0.0.1", "127.255.255.255", "169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.1", "192.0.2.1",
		"192.88.99.1", "192.168.1.1", "198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1",
		"224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1",
		"64:ff9b::7f00:1", "64:ff9b:1::1", "100::1", "2001::1", "2001:db8::1", "2002:7f00:1::1", "3fff::1",
		"4000::1", "5f00::1", "fc00::1", "fd00:ec2::254", "fe80::1", "fec0::1", "ff02::1", "2606:4700::1111%eth0",
	}
	for _, s := range refused {
		if checkAddress(netip.MustParseAddr(s)) == nil {
			t.Errorf("%s is allowed", s)
		}
	}
	if checkAddress(netip.Addr{}) == nil {
		t.Error("no address is allowed")
	}
	for _, s := range []string{
		"1.1.1.1", "9.255.255.255", "11.0.0.0", "100.63.255.255", "100.128.0.0", "172.15.255.255", "172.32.0.0",
		"223.255.255.255", "::ffff:1.1.1.1", "2001:200::1", "2606:4700:4700::1111", "2a00:1450:4001:80b::200e",
	} {
		if checkAddress(netip.MustParseAddr(s)) != nil {
			t.Errorf("%s is refused", s)
		}
	}
}

// Criterion 4.
func TestCheckURL(t *testing.T) {
	for _, s := range []string{
		"https://hooks.example.com/jade", "https://hooks.example.com:443/", "https://hooks.example.com?token=x",
		"https://1.1.1.1/", "https://[2606:4700:4700::1111]/",
	} {
		if problem := CheckURL(s); problem != "" {
			t.Errorf("%s: %s", s, problem)
		}
	}
	for _, s := range []string{
		"http://hooks.example.com/", "ftp://hooks.example.com/", "hooks.example.com", "https:///path", "https://:443/", "",
		"https://hooks.example.com:8443/", "https://hooks.example.com:80/", "https://user:secret@hooks.example.com/",
		"https://user@hooks.example.com/", "https://127.0.0.1/", "https://[::1]/", "https://[::ffff:10.0.0.1]:443/",
		"https://169.254.169.254/latest/meta-data", "https://hooks.example.com/%zz",
	} {
		if CheckURL(s) == "" {
			t.Errorf("%s is accepted", s)
		}
	}
}
