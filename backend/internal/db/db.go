// Package db wraps database/sql with tenant-scoped transactions. Every
// request runs inside a transaction that sets app.tenant_id, so Postgres RLS
// guarantees one restaurant group can never read another's payroll even if a
// query forgets a WHERE clause.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"sort"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

type DB struct{ *sql.DB }

// Open expects a registered driver named "pgx" (see cmd/api/driver.go).
func Open(dsn string) (*DB, error) {
	d, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(20)
	return &DB{d}, d.Ping()
}

// Migrate applies embedded migrations in filename order, once each.
func (d *DB) Migrate(ctx context.Context) error {
	if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		var exists bool
		if err := d.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, e.Name()).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		body, _ := migrationsFS.ReadFile("migrations/" + e.Name())
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", e.Name(), err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(name) VALUES ($1)`, e.Name()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Tenant runs fn in a transaction scoped to tenantID via RLS.
func (d *DB) Tenant(ctx context.Context, tenantID string, fn func(*sql.Tx) error) error {
	return d.scoped(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID, fn)
}

// Platform runs fn with RLS bypass — only for provisioning, key lookup and
// webhook routing. Never expose to tenant-authenticated handlers.
func (d *DB) Platform(ctx context.Context, fn func(*sql.Tx) error) error {
	return d.scoped(ctx, `SELECT set_config('app.bypass_rls', $1, true)`, "on", fn)
}

func (d *DB) scoped(ctx context.Context, set, val string, fn func(*sql.Tx) error) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, set, val); err != nil {
		tx.Rollback()
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
