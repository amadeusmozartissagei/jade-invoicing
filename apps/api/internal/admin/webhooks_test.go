package admin_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/dbtest"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

func keyring(t *testing.T, s string) *webhook.Keyring {
	t.Helper()
	k, err := webhook.ParseKeyring(s)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// ADR 0027, criterion 6.
func TestReencryptWebhookSecrets(t *testing.T) {
	const (
		oldKey = "old:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE="
		newKey = "new:YWJjZGVmZ2hpamFiY2RlZmdoaWphYmNkZWZnaGlqYWI="
	)
	pool := dbtest.AdminPool(t)
	ctx := t.Context()
	c, err := admin.CreateTenant(ctx, pool, admin.TenantInput{Name: "Test " + t.Name(), Jurisdiction: "DE", Timezone: "Europe/Berlin"})
	if err != nil {
		t.Fatal(err)
	}
	before, both, after := keyring(t, oldKey), keyring(t, newKey+","+oldKey), keyring(t, newKey)

	dbtest.RolledBack(t, pool, func(tx pgx.Tx) error {
		// The endpoints of other tests have secrets that are none.
		if _, err := tx.Exec(ctx, `update app.webhook_endpoints set secret_key_id = 'new',
			previous_secret_ciphertext = null, previous_secret_key_id = null, previous_secret_expires_at = null`); err != nil {
			return err
		}
		insert := func(ring, previous *webhook.Keyring, previousLasts string) (uuid.UUID, error) {
			id := uuid.New()
			secret, keyID := ring.Seal(id, []byte("current"))
			_, err := tx.Exec(ctx, `insert into app.webhook_endpoints (id, tenant_id, url, secret_ciphertext, secret_key_id)
				values ($1, $2, 'https://hooks.example.com/jade', $3, $4)`, id, c.TenantID, secret, keyID)
			if err == nil && previous != nil {
				secret, keyID := previous.Seal(id, []byte("previous"))
				_, err = tx.Exec(ctx, `update app.webhook_endpoints set previous_secret_ciphertext = $2, previous_secret_key_id = $3,
					previous_secret_expires_at = now() + $4::text::interval where id = $1`, id, secret, keyID, previousLasts)
			}
			return id, err
		}

		// A secret whose key is missing, the current one or the previous one.
		for i, rings := range [][2]*webhook.Keyring{{before, nil}, {both, before}} {
			missing, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			id, err := insert(rings[0], rings[1], "1 hour")
			if err != nil {
				return err
			}
			if _, err := admin.ReencryptWebhookSecrets(ctx, missing, after); err == nil ||
				!strings.Contains(err.Error(), id.String()) || !strings.Contains(err.Error(), `no key "old"`) {
				t.Errorf("without the old key, case %d: err = %v", i, err)
			}
			if err := missing.Rollback(ctx); err != nil {
				return err
			}
		}

		type endpoint struct {
			id       uuid.UUID
			previous bool // whether a previous secret is left
		}
		var endpoints []endpoint
		for _, e := range []struct {
			ring, previous *webhook.Keyring
			lasts          string
			left           bool
		}{
			{before, nil, "", false},
			{before, before, "1 hour", true},
			{both, before, "1 hour", true},     // rotated after the new key was set
			{before, before, "-1 hour", false}, // expired: nobody needs it
			{both, before, "-1 hour", false},   // so there is nothing to encrypt
			{both, both, "1 hour", true},       // nothing to do
		} {
			id, err := insert(e.ring, e.previous, e.lasts)
			if err != nil {
				return err
			}
			endpoints = append(endpoints, endpoint{id, e.left})
		}

		n, err := admin.ReencryptWebhookSecrets(ctx, tx, both)
		if err != nil {
			return err
		}
		if n != 4 {
			t.Errorf("encrypted the secrets of %d endpoints, want 4", n)
		}
		if n, err := admin.ReencryptWebhookSecrets(ctx, tx, both); err != nil || n != 0 {
			t.Errorf("the second time: %d endpoints, err %v; want 0", n, err)
		}

		for i, e := range endpoints {
			var current, previous []byte
			var keyID string
			var previousID *string
			if err := tx.QueryRow(ctx, `select secret_ciphertext, secret_key_id, previous_secret_ciphertext, previous_secret_key_id
				from app.webhook_endpoints where id = $1`, e.id).Scan(&current, &keyID, &previous, &previousID); err != nil {
				return err
			}
			if got, err := after.Open(e.id, keyID, current); err != nil || !bytes.Equal(got, []byte("current")) {
				t.Errorf("endpoint %d: current secret %q, %v", i, got, err)
			}
			if (previousID != nil) != e.previous {
				t.Errorf("endpoint %d: previous secret left = %v, want %v", i, previousID != nil, e.previous)
			} else if e.previous {
				if got, err := after.Open(e.id, *previousID, previous); err != nil || !bytes.Equal(got, []byte("previous")) {
					t.Errorf("endpoint %d: previous secret %q, %v", i, got, err)
				}
			}
		}
		var audited int
		err = tx.QueryRow(ctx, `select count(*) from app.audit_log where tenant_id = $1 and actor_type = 'system'
			and action = 'webhook_endpoint.reencrypt' and details = '{"key_id": "new"}'`, c.TenantID).Scan(&audited)
		if audited != 4 {
			t.Errorf("%d audit entries, want 4", audited)
		}
		return err
	})
}
