// Package db opens the Postgres connection pool and runs tenant-scoped
// transactions (ADR 0005, ADR 0007).
package db

//go:generate go run ./schemaversion ../../../../supabase/migrations schema_version.gen.go

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maxConns is kept small because every server instance gets its own pool and
// all of them share the Supabase transaction pooler. That takes 200 clients
// on the Free plan and runs 15 transactions at once, so more connections here
// would only wait there (docs/operations/load-test.md).
const maxConns = 4

// Config parses url into the pool configuration Open uses. Queries use
// QueryExecModeExec: parameters are sent separately from the SQL text without
// named prepared statements, which the transaction pooler does not support.
func Config(url string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	return cfg, nil
}

// LocalConfig is Config for tests and for tools that write test data. It
// refuses a database on another machine, so none of them can reach production
// (ADR 0027).
func LocalConfig(url string) (*pgxpool.Config, error) {
	if url == "" {
		return nil, errors.New("TEST_DATABASE_URL is not set; start the local database first")
	}
	cfg, err := Config(url)
	if err != nil {
		return nil, errors.New("TEST_DATABASE_URL is not a valid database URL")
	}
	hosts := []string{cfg.ConnConfig.Host}
	for _, f := range cfg.ConnConfig.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); h != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, fmt.Errorf("TEST_DATABASE_URL is a database on %q; only one on this machine is allowed", h)
		}
	}
	return cfg, nil
}

// New creates a pool for url without connecting: connections open on first
// use, so the server starts, and /healthz answers, while the database is
// paused or unreachable.
func New(url string) (*pgxpool.Pool, error) {
	cfg, err := Config(url)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	return pool, nil
}

// Open connects to url and checks the connection.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := Config(url)
	if err != nil {
		return nil, err
	}
	return OpenConfig(ctx, cfg)
}

// OpenConfig connects with cfg, usually from Config, and checks the connection.
func OpenConfig(ctx context.Context, cfg *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// InTenantTx runs fn in one transaction scoped to tenantID, and commits if fn
// returns nil. The tenant is set with set_config(..., true), which lasts only
// until the transaction ends, so it is safe behind the transaction pooler; the
// RLS policies read it through app.current_tenant_id(). Every query on tenant
// data goes through here or InTenantSnapshot.
func InTenantTx(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, fn func(pgx.Tx) error) error {
	return inTenantTx(ctx, pool, tenantID, pgx.TxOptions{}, fn)
}

// InTenantSnapshot is InTenantTx for reading: every query of fn sees the
// database as it was at the first one, so a document and its lines always
// belong together (ADR 0019). The transaction refuses writes. A read-only
// one cannot fail with a serialization error, so there is nothing to retry.
func InTenantSnapshot(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, fn func(pgx.Tx) error) error {
	return inTenantTx(ctx, pool, tenantID, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func inTenantTx(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, opts, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
			return fmt.Errorf("set tenant: %w", err)
		}
		return fn(tx)
	})
}
