package webhook

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Keyring encrypts signing secrets for the database with AES-256-GCM. It
// holds several keys, so the key can be changed while secrets made with the
// old one are still stored (ADR 0022, V2).
type Keyring struct {
	current string
	keys    map[string]cipher.AEAD
}

// ParseKeyring reads "<id>:<base64 of 32 bytes>", comma-separated. The first
// key encrypts; all of them decrypt. Errors never contain key material.
func ParseKeyring(s string) (*Keyring, error) {
	k := &Keyring{keys: map[string]cipher.AEAD{}}
	for i, entry := range strings.Split(s, ",") {
		id, encoded, _ := strings.Cut(strings.TrimSpace(entry), ":")
		if id == "" || k.keys[id] != nil {
			return nil, fmt.Errorf("key %d has no ID, or one that is already used", i+1)
		}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("key %d is not 32 bytes in base64", i+1)
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("key %d: %w", i+1, err)
		}
		// The nonce is random and stored in front of the ciphertext.
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, fmt.Errorf("key %d: %w", i+1, err)
		}
		k.keys[id] = aead
		if i == 0 {
			k.current = id
		}
	}
	return k, nil
}

// Current is the ID of the key that encrypts.
func (k *Keyring) Current() string { return k.current }

// Seal encrypts the secret of one endpoint and names the key it used. The
// endpoint is authenticated too, so the ciphertext opens for no other one.
func (k *Keyring) Seal(endpoint uuid.UUID, secret []byte) (ciphertext []byte, keyID string) {
	return k.keys[k.current].Seal(nil, nil, secret, endpoint[:]), k.current //nolint:gosec // G407: this AEAD makes its own nonce and wants none
}

// Open decrypts what Seal returned for the same endpoint.
func (k *Keyring) Open(endpoint uuid.UUID, keyID string, ciphertext []byte) ([]byte, error) {
	aead, ok := k.keys[keyID]
	if !ok {
		return nil, fmt.Errorf("no key %q", keyID)
	}
	secret, err := aead.Open(nil, nil, ciphertext, endpoint[:])
	if err != nil {
		return nil, errors.New("the secret does not open with this key for this endpoint")
	}
	return secret, nil
}
