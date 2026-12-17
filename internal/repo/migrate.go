package repo

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*/*.sql
var migrationFS embed.FS

func (r *Repo) migrate(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version VARCHAR(128) NOT NULL PRIMARY KEY, applied_at BIGINT NOT NULL)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	release, err := r.lockMigrations(ctx)
	if err != nil {
		return err
	}
	defer release()

	entries, err := fs.ReadDir(migrationFS, "migrations/"+r.dialect)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		version := strings.TrimSuffix(name, ".sql")
		var exists int
		err := r.db.QueryRowContext(ctx, r.q(`SELECT COUNT(1) FROM schema_migrations WHERE version = ?`), version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if exists > 0 {
			continue
		}
		raw, err := migrationFS.ReadFile("migrations/" + r.dialect + "/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}
		if err := r.applyMigration(ctx, version, string(raw)); err != nil {
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
	}
	return nil
}

// applyMigration executes each statement in a migration file. MySQL DDL is
// not transactional, so MySQL migrations must use idempotent DDL (for example
// CREATE TABLE IF NOT EXISTS and inline index definitions) to remain resumable
// after a partial failure. PostgreSQL and SQLite apply migrations inside a
// transaction.
func (r *Repo) applyMigration(ctx context.Context, version, sqlText string) error {
	stmts := splitStatements(sqlText)
	if r.dialect == "mysql" {
		for _, stmt := range stmts {
			if _, err := r.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		_, err := r.db.ExecContext(ctx, r.q(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`), version, time.Now().Unix())
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, r.q(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`), version, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repo) lockMigrations(ctx context.Context) (func(), error) {
	if r.dialect == "sqlite" {
		return func() {}, nil
	}
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	switch r.dialect {
	case "mysql":
		var got sql.NullInt64
		if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?, 10)`, "xtemp_migrations").Scan(&got); err != nil {
			conn.Close()
			return nil, fmt.Errorf("acquire mysql migration lock: %w", err)
		}
		if !got.Valid || got.Int64 != 1 {
			conn.Close()
			return nil, fmt.Errorf("could not acquire mysql migration lock")
		}
		return func() {
			_, _ = conn.ExecContext(context.Background(), `SELECT RELEASE_LOCK(?)`, "xtemp_migrations")
			conn.Close()
		}, nil
	case "postgres":
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, int64(782340123)); err != nil {
			conn.Close()
			return nil, fmt.Errorf("acquire postgres migration lock: %w", err)
		}
		return func() {
			_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, int64(782340123))
			conn.Close()
		}, nil
	}
	conn.Close()
	return func() {}, nil
}

func splitStatements(sqlText string) []string {
	var out []string
	var b strings.Builder
	for _, line := range strings.Split(sqlText, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for _, part := range strings.Split(b.String(), ";") {
		stmt := strings.TrimSpace(part)
		if stmt != "" {
			out = append(out, stmt)
		}
	}
	return out
}
