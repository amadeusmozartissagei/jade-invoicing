// Command admin runs operator tasks against the database as postgres, which
// the API itself never connects as. It creates tenants, creates a key for a
// tenant that lost its last one, queues files that failed for good again, and
// encrypts webhook secrets with a new key:
//
//	DATABASE_URL=... go run ./cmd/admin create-tenant -name "Beispiel GmbH" -jurisdiction DE -timezone Europe/Berlin
//	DATABASE_URL=... go run ./cmd/admin create-key -tenant 5d0f1c1e-7a64-4f0b-8f6e-2b9a3c4d5e6f -name replacement
//	DATABASE_URL=... go run ./cmd/admin requeue-files -invoice 0b6c8e1d-2f3a-4b5c-9d6e-7f8a9b0c1d2e
//	DATABASE_URL=... JADE_WEBHOOK_KEYS=k2:...,k1:... go run ./cmd/admin reencrypt-webhook-secrets
//
// The database URL and the keys come from the environment only, never a flag,
// so they stay out of the list of processes. A new API key is printed once, to
// stdout, and only its hash is stored. Vercel builds cmd/api only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
	_ "time/tzdata" // validate time zones on any machine

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/admin"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/db"
	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/webhook"
)

const usage = `usage: admin create-tenant -name NAME -jurisdiction DE|JP -timezone ZONE [flags]
       admin create-key -tenant ID -name NAME [-expires-in DURATION]
       admin requeue-files -invoice ID | -all
       admin reencrypt-webhook-secrets

create-tenant creates a tenant, its empty seller profile, and its first API
key. It prints the key once, on stdout.

create-key creates one more API key for a tenant that has no working key left.
It prints the key once, on stdout. The lost keys keep working until the tenant
revokes them with the new one.

requeue-files queues files that failed for good again, of one document or of
all, after the cause is fixed. It prints each one.

reencrypt-webhook-secrets encrypts every webhook signing secret with the first
key of JADE_WEBHOOK_KEYS. The older keys must still be in the list. Afterwards
they can be removed from it.

All connect as postgres with the URL in DATABASE_URL.
`

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	var command func(context.Context, *pgxpool.Pool, io.Writer, io.Writer) int
	if len(args) == 0 {
		args = []string{""}
	}
	switch args[0] {
	case "create-tenant":
		in, err := parseCreateTenant(args[1:], stderr)
		if err != nil {
			return 2
		}
		if err := in.Validate(time.Now()); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 2
		}
		command = func(ctx context.Context, pool *pgxpool.Pool, stdout, stderr io.Writer) int {
			c, err := admin.CreateTenant(ctx, pool, in)
			return printKey(c, err, stdout, stderr)
		}
	case "create-key":
		in, err := parseCreateKey(args[1:], stderr)
		if err != nil {
			return 2
		}
		if err := in.Validate(time.Now()); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 2
		}
		command = func(ctx context.Context, pool *pgxpool.Pool, stdout, stderr io.Writer) int {
			c, err := admin.CreateKey(ctx, pool, in)
			return printKey(c, err, stdout, stderr)
		}
	case "requeue-files":
		invoiceID, err := parseRequeueFiles(args[1:], stderr)
		if err != nil {
			return 2
		}
		command = func(ctx context.Context, pool *pgxpool.Pool, stdout, stderr io.Writer) int {
			return requeueFiles(ctx, pool, invoiceID, stdout, stderr)
		}
	case "reencrypt-webhook-secrets":
		if len(args) > 1 {
			_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", args[1])
			return 2
		}
		keys, err := webhook.ParseKeyring(getenv("JADE_WEBHOOK_KEYS"))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "JADE_WEBHOOK_KEYS: %v\n", err)
			return 2
		}
		command = func(ctx context.Context, pool *pgxpool.Pool, stdout, stderr io.Writer) int {
			n, err := admin.ReencryptWebhookSecrets(ctx, pool, keys)
			if err != nil {
				_, _ = fmt.Fprintln(stderr, err)
				return 1
			}
			_, _ = fmt.Fprintf(stdout, "encrypted the secrets of %d webhook endpoints; every secret now uses the key %q\n", n, keys.Current())
			return 0
		}
	default:
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}

	url := getenv("DATABASE_URL")
	if url == "" {
		_, _ = fmt.Fprintln(stderr, "DATABASE_URL is not set; it must connect as postgres")
		return 2
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	defer pool.Close()
	return command(ctx, pool, stdout, stderr)
}

func printKey(c admin.Created, err error, stdout, stderr io.Writer) int {
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_, _ = fmt.Fprintf(stderr, "tenant   %s\napi key  %s\n\nThe key below is shown only now; only its hash is stored.\n", c.TenantID, c.APIKeyID)
	if _, err := fmt.Fprintln(stdout, c.Key); err != nil {
		// The key exists but nobody has it. Say which one to revoke.
		_, _ = fmt.Fprintf(stderr, "writing the key failed (%v); create another one with create-key, then revoke api key %s\n", err, c.APIKeyID)
		return 1
	}
	return 0
}

func requeueFiles(ctx context.Context, pool *pgxpool.Pool, invoiceID *uuid.UUID, stdout, stderr io.Writer) int {
	files, err := admin.RequeueFiles(ctx, pool, invoiceID)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	for _, f := range files {
		_, _ = fmt.Fprintf(stdout, "%s %s\n", f.InvoiceID, f.Kind)
	}
	if len(files) == 0 {
		_, _ = fmt.Fprintln(stderr, "no failed file to queue")
		if invoiceID != nil {
			return 1
		}
	}
	return 0
}

// parseRequeueFiles returns the document to requeue, or nil for all.
func parseRequeueFiles(args []string, stderr io.Writer) (*uuid.UUID, error) {
	fs := flag.NewFlagSet("requeue-files", flag.ContinueOnError)
	fs.SetOutput(stderr)
	invoice := fs.String("invoice", "", "ID of the document whose failed files to queue again")
	all := fs.Bool("all", false, "queue every failed file of every tenant again")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 || (*invoice != "") == *all {
		err := errors.New("give either -invoice ID or -all, and nothing else")
		_, _ = fmt.Fprintln(stderr, err)
		return nil, err
	}
	if *all {
		return nil, nil
	}
	id, err := uuid.Parse(*invoice)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "-invoice %q is not a UUID\n", *invoice)
		return nil, err
	}
	return &id, nil
}

func parseCreateKey(args []string, stderr io.Writer) (admin.KeyInput, error) {
	var in admin.KeyInput
	fs := flag.NewFlagSet("create-key", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tenant := fs.String("tenant", "", "ID of the tenant (required)")
	fs.StringVar(&in.Name, "name", "", "label of the key (required)")
	expiresIn := fs.Duration("expires-in", 0, "lifetime of the key, e.g. 720h; 0 means no expiry")
	if err := fs.Parse(args); err != nil {
		return in, err
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return in, fmt.Errorf("unexpected argument")
	}
	id, err := uuid.Parse(*tenant)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "-tenant %q is not a UUID\n", *tenant)
		return in, err
	}
	in.TenantID = id
	if *expiresIn != 0 {
		t := time.Now().Add(*expiresIn)
		in.ExpiresAt = &t
	}
	return in, nil
}

func parseCreateTenant(args []string, stderr io.Writer) (admin.TenantInput, error) {
	var in admin.TenantInput
	var expiresIn time.Duration
	fs := flag.NewFlagSet("create-tenant", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&in.Name, "name", "", "display name (required)")
	fs.StringVar(&in.Jurisdiction, "jurisdiction", "", "DE or JP (required)")
	fs.StringVar(&in.Timezone, "timezone", "", "IANA time zone, e.g. Europe/Berlin or Asia/Tokyo (required)")
	fs.StringVar(&in.JPTaxRounding, "jp-tax-rounding", "", "JP only: down, up, or half_up (required for JP)")
	fs.IntVar(&in.FiscalYearEndMonth, "fiscal-year-end-month", 12, "month the fiscal year ends, 1 to 12")
	fs.StringVar(&in.KeyName, "key-name", "initial", "label of the first API key")
	fs.DurationVar(&expiresIn, "key-expires-in", 0, "lifetime of the first key, e.g. 720h; 0 means no expiry")
	if err := fs.Parse(args); err != nil {
		return in, err
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected argument %q\n", fs.Arg(0))
		return in, fmt.Errorf("unexpected argument")
	}
	if expiresIn != 0 {
		t := time.Now().Add(expiresIn)
		in.KeyExpiresAt = &t
	}
	return in, nil
}
