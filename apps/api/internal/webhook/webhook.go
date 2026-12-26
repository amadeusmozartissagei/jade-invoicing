// Package webhook is what sending an event to a tenant's URL needs, without
// the database: signing secrets and their encryption, the Standard Webhooks
// signature, the retry schedule, and an HTTP client that refuses internal
// addresses (ADR 0009, ADR 0022).
//
// A tenant chooses the URL, and the receiver chooses the answer. So nothing
// that either controls is passed on: errors never contain the URL, and a
// response's body is not read.
package webhook

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"math"
	"strconv"
	"time"
)

// secretBytes is the length of a signing secret (ADR 0009, W1). The
// specification allows 24 to 64.
const secretBytes = 32

// NewSecret returns a new signing secret.
func NewSecret() []byte {
	b := make([]byte, secretBytes)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	return b
}

// FormatSecret writes a secret the way the receiver's library reads it.
func FormatSecret(secret []byte) string {
	return "whsec_" + base64.StdEncoding.EncodeToString(secret)
}

// sign returns the Standard Webhooks v1 signature of one attempt.
func sign(secret []byte, id string, at time.Time, body []byte) string {
	h := hmac.New(sha256.New, secret)
	_, _ = h.Write([]byte(id + "." + strconv.FormatInt(at.Unix(), 10) + "."))
	_, _ = h.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// MaxAttempts is how often a delivery is tried before it is dead.
const MaxAttempts = 10

// maxRetryAfter caps how long a receiver can put an attempt off.
const maxRetryAfter = 24 * time.Hour

// schedule is the wait after each failed attempt, the Standard Webhooks
// example (ADR 0009, W3). The tenth failure has none.
var schedule = [MaxAttempts - 1]time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour,
	10 * time.Hour, 14 * time.Hour, 20 * time.Hour, 24 * time.Hour,
}

// NextAttempt is how long to wait after the failed-th failed attempt,
// in whole seconds; false means there is no further attempt. random, from 0
// to 1, spreads the wait by 10% to either side. retryAfter is what the
// receiver asked for; it can only lengthen the wait.
func NextAttempt(failed int, retryAfter time.Duration, random float64) (time.Duration, bool) {
	if failed >= MaxAttempts {
		return 0, false
	}
	wait := time.Duration(float64(schedule[failed-1]) * (0.9 + 0.2*random))
	wait = max(wait, min(retryAfter, maxRetryAfter))
	return time.Duration(math.Ceil(wait.Seconds())) * time.Second, true
}
