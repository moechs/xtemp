// Package repo persists blob lifecycle state and upload audit records. It
// supports SQLite, MySQL and PostgreSQL through a thin dialect adapter.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("not found")
)

// Blob states.
const (
	BlobCreating = "creating"
	BlobActive   = "active"
	BlobPurging  = "purging"
	BlobPurged   = "purged"
)

// Download modes and delete reasons.
const (
	ModeOnce         = "once"
	ModeKeep         = "keep"
	ReasonDownloaded = "downloaded"
	ReasonUser       = "user"
	ReasonExpired    = "expired"
)

type Blob struct {
	Hash           string
	Size           int64
	StorageBackend string
	State          string
	UpdatedAt      int64
	PurgedAt       *int64
}

type Upload struct {
	ID               int64
	ShareID          string
	BlobHash         string
	OriginalFilename string
	Size             int64
	StorageBackend   string
	DownloadMode     string
	ClientIP         string
	UserAgent        string
	UploadMethod     string
	UploadedAt       int64
	ExpiresAt        int64
	LastDownloadAt   *int64
	PresignExpiresAt *int64
	DownloadCount    int64
	DeletedAt        *int64
	DeleteReason     *string
	DeleteClientIP   *string
}

type Repo struct {
	db      *sql.DB
	dialect string
}

// OpenOptions controls database opening behavior.
type OpenOptions struct {
	SkipMigrations bool
	ReadOnly       bool
}

// Open connects to the database, applies migrations and returns a Repo.
func Open(ctx context.Context, driver, dsn string) (*Repo, error) {
	return OpenWithOptions(ctx, driver, dsn, OpenOptions{})
}

// OpenWithOptions connects to the database with optional migration skipping.
func OpenWithOptions(ctx context.Context, driver, dsn string, opts OpenOptions) (*Repo, error) {
	var driverName string
	switch driver {
	case "sqlite", "mysql", "postgres":
		driverName = driver
	default:
		return nil, fmt.Errorf("unsupported database driver %q", driver)
	}
	if driver == "postgres" {
		driverName = "pgx"
	}
	if driver == "sqlite" {
		if path := sqliteFilePath(dsn); path != "" && path != ":memory:" {
			if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
				return nil, fmt.Errorf("create sqlite directory: %w", err)
			}
		}
	}
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", driver, err)
	}
	if driver == "sqlite" {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(10)
		db.SetMaxIdleConns(5)
		db.SetConnMaxLifetime(5 * time.Minute)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping %s database: %w", driver, err)
	}
	r := &Repo{db: db, dialect: driver}
	if !opts.SkipMigrations {
		if err := r.migrate(ctx); err != nil {
			db.Close()
			return nil, err
		}
	}
	if driver == "sqlite" && !opts.ReadOnly {
		if path := sqliteFilePath(dsn); path != "" && path != ":memory:" {
			if err := os.Chmod(path, 0o600); err != nil {
				db.Close()
				return nil, fmt.Errorf("set sqlite file permissions: %w", err)
			}
		}
	}
	return r, nil
}

func (r *Repo) Close() error { return r.db.Close() }

func (r *Repo) Ping(ctx context.Context) error { return r.db.PingContext(ctx) }

// q rebinds question-mark placeholders for PostgreSQL.
func (r *Repo) q(query string) string {
	if r.dialect != "postgres" {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	inQuote := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			inQuote = !inQuote
			b.WriteByte(ch)
			continue
		}
		if ch == '?' && !inQuote {
			n++
			fmt.Fprintf(&b, "$%d", n)
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func nullableInt64(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func nullableString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func scanBlob(row interface{ Scan(dest ...any) error }) (*Blob, error) {
	var b Blob
	var purged sql.NullInt64
	err := row.Scan(&b.Hash, &b.Size, &b.StorageBackend, &b.State, &b.UpdatedAt, &purged)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.PurgedAt = nullableInt64(purged)
	return &b, nil
}

func (r *Repo) GetBlob(ctx context.Context, hash string) (*Blob, error) {
	row := r.db.QueryRowContext(ctx, r.q(`SELECT hash, size, storage_backend, state, updated_at, purged_at FROM blobs WHERE hash = ?`), hash)
	return scanBlob(row)
}

// InsertBlobIfAbsent inserts a blob in the creating state if it does not exist.
func (r *Repo) InsertBlobIfAbsent(ctx context.Context, hash string, size int64, backend string, now int64) error {
	var query string
	if r.dialect == "mysql" {
		query = `INSERT IGNORE INTO blobs (hash, size, storage_backend, state, updated_at) VALUES (?, ?, ?, 'creating', ?)`
	} else {
		query = `INSERT INTO blobs (hash, size, storage_backend, state, updated_at) VALUES (?, ?, ?, 'creating', ?) ON CONFLICT(hash) DO NOTHING`
	}
	_, err := r.db.ExecContext(ctx, r.q(query), hash, size, backend, now)
	return err
}

// CASBlobState atomically transitions a blob between states. Transitions into
// purged record purged_at; transitions out of purged clear it.
func (r *Repo) CASBlobState(ctx context.Context, hash, from, to string, now int64) (bool, error) {
	query := `UPDATE blobs SET state = ?, updated_at = ? WHERE hash = ? AND state = ?`
	args := []any{to, now, hash, from}
	switch {
	case to == BlobPurged:
		query = `UPDATE blobs SET state = ?, updated_at = ?, purged_at = ? WHERE hash = ? AND state = ?`
		args = []any{to, now, now, hash, from}
	case from == BlobPurged:
		query = `UPDATE blobs SET state = ?, updated_at = ?, purged_at = NULL WHERE hash = ? AND state = ?`
		args = []any{to, now, hash, from}
	}
	res, err := r.db.ExecContext(ctx, r.q(query), args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// MarkBlobPurged transitions a purging blob to purged and records purged_at.
func (r *Repo) MarkBlobPurged(ctx context.Context, hash string, now int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, r.q(`UPDATE blobs SET state = 'purged', updated_at = ?, purged_at = ? WHERE hash = ? AND state = 'purging'`), now, now, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RecoverStaleBlobs clears blobs left in transient states by a crashed
// process. Creating blobs never had a published share and become purged;
// stale purging blobs may already be missing physically, so they also become
// purged and are republished on the next upload of the same content.
func (r *Repo) RecoverStaleBlobs(ctx context.Context, now, cutoff int64) (creating, purging int64, err error) {
	res, err := r.db.ExecContext(ctx, r.q(`UPDATE blobs SET state = 'purged', updated_at = ?, purged_at = ? WHERE state = 'creating' AND updated_at <= ?`), now, now, cutoff)
	if err != nil {
		return 0, 0, err
	}
	creating, err = res.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	// A purging blob may already have had its physical object deleted before a
	// crash; recovering it as purged forces future uploads to republish content
	// instead of resurrecting an active record that may point to a missing blob.
	res, err = r.db.ExecContext(ctx, r.q(`UPDATE blobs SET state = 'purged', updated_at = ?, purged_at = ? WHERE state = 'purging' AND updated_at <= ?`), now, now, cutoff)
	if err != nil {
		return creating, 0, err
	}
	purging, err = res.RowsAffected()
	if err != nil {
		return creating, 0, err
	}
	return creating, purging, nil
}

// ListOrphanBlobs returns active blobs that have no active upload references,
// no recorded presigned URL that is still valid at now, and were not consumed
// by a one-time download after downloadedCutoff. The cutoff lets callers delay
// physical reclamation of once-consumed blobs so in-flight streams stay valid.
// The same reference guard is repeated atomically by StartBlobPurging.
func (r *Repo) ListOrphanBlobs(ctx context.Context, now, downloadedCutoff int64, limit int) ([]Blob, error) {
	rows, err := r.db.QueryContext(ctx, r.q(`SELECT b.hash, b.size, b.storage_backend, b.state, b.updated_at, b.purged_at
		FROM blobs b
		WHERE b.state = 'active'
		  AND NOT EXISTS (
		    SELECT 1 FROM uploads u
		    WHERE u.blob_hash = b.hash AND u.deleted_at IS NULL AND u.expires_at > ?
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM uploads u
		    WHERE u.blob_hash = b.hash AND u.delete_reason = 'downloaded' AND u.deleted_at > ?
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM uploads u
		    WHERE u.blob_hash = b.hash AND u.presign_expires_at IS NOT NULL AND u.presign_expires_at > ?
		  )
		ORDER BY b.updated_at ASC LIMIT ?`), now, downloadedCutoff, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Blob
	for rows.Next() {
		var b Blob
		var purged sql.NullInt64
		if err := rows.Scan(&b.Hash, &b.Size, &b.StorageBackend, &b.State, &b.UpdatedAt, &purged); err != nil {
			return nil, err
		}
		b.PurgedAt = nullableInt64(purged)
		out = append(out, b)
	}
	return out, rows.Err()
}

// CreateUpload inserts an upload audit/share record.
func (r *Repo) CreateUpload(ctx context.Context, u *Upload) error {
	_, err := r.db.ExecContext(ctx, r.q(`INSERT INTO uploads
		(share_id, blob_hash, original_filename, size, storage_backend, download_mode, client_ip, user_agent, upload_method, uploaded_at, expires_at, download_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`),
		u.ShareID, u.BlobHash, u.OriginalFilename, u.Size, u.StorageBackend, u.DownloadMode,
		u.ClientIP, u.UserAgent, u.UploadMethod, u.UploadedAt, u.ExpiresAt)
	return err
}

const uploadColumns = `id, share_id, blob_hash, original_filename, size, storage_backend, download_mode, client_ip, user_agent, upload_method, uploaded_at, expires_at, last_download_at, presign_expires_at, download_count, deleted_at, delete_reason, delete_client_ip`

func scanUpload(row interface{ Scan(dest ...any) error }) (*Upload, error) {
	var u Upload
	var lastDownload, presignExpires, deleted sql.NullInt64
	var reason, deleteIP sql.NullString
	err := row.Scan(&u.ID, &u.ShareID, &u.BlobHash, &u.OriginalFilename, &u.Size, &u.StorageBackend,
		&u.DownloadMode, &u.ClientIP, &u.UserAgent, &u.UploadMethod, &u.UploadedAt, &u.ExpiresAt,
		&lastDownload, &presignExpires, &u.DownloadCount, &deleted, &reason, &deleteIP)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.LastDownloadAt = nullableInt64(lastDownload)
	u.PresignExpiresAt = nullableInt64(presignExpires)
	u.DeletedAt = nullableInt64(deleted)
	u.DeleteReason = nullableString(reason)
	u.DeleteClientIP = nullableString(deleteIP)
	return &u, nil
}

func (r *Repo) GetUpload(ctx context.Context, shareID string) (*Upload, error) {
	row := r.db.QueryRowContext(ctx, r.q(`SELECT `+uploadColumns+` FROM uploads WHERE share_id = ?`), shareID)
	return scanUpload(row)
}

// ConsumeOnceUpload atomically marks a one-time upload as downloaded. The
// caller must serve the content only when consumed is true.
func (r *Repo) ConsumeOnceUpload(ctx context.Context, shareID, filename string, now int64, clientIP string, presignExpiresAt int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, r.q(`UPDATE uploads
		SET deleted_at = ?, delete_reason = 'downloaded', delete_client_ip = ?, download_count = download_count + 1, last_download_at = ?,
		    presign_expires_at = CASE WHEN ? > 0 THEN ? ELSE presign_expires_at END
		WHERE share_id = ? AND original_filename = ? AND download_mode = 'once' AND deleted_at IS NULL AND expires_at > ?`),
		now, clientIP, now, presignExpiresAt, presignExpiresAt, shareID, filename, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RecordDownload increments download audit counters for a keep upload.
func (r *Repo) RecordDownload(ctx context.Context, shareID string, now int64, presignExpiresAt int64) error {
	_, err := r.db.ExecContext(ctx, r.q(`UPDATE uploads SET download_count = download_count + 1, last_download_at = ?,
		presign_expires_at = CASE
			WHEN ? > 0 AND (presign_expires_at IS NULL OR presign_expires_at < ?) THEN ?
			ELSE presign_expires_at END
		WHERE share_id = ? AND deleted_at IS NULL AND expires_at > ?`), now, presignExpiresAt, presignExpiresAt, presignExpiresAt, shareID, now)
	return err
}

// DeleteUploadByShareID removes a newly created upload record that was never
// returned to a client. Rows with recorded downloads are left untouched.
func (r *Repo) DeleteUploadByShareID(ctx context.Context, shareID string) (bool, error) {
	res, err := r.db.ExecContext(ctx, r.q(`DELETE FROM uploads WHERE share_id = ? AND download_count = 0`), shareID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SoftDeleteUpload logically deletes an active upload owned by the caller.
func (r *Repo) SoftDeleteUpload(ctx context.Context, shareID, filename string, now int64, clientIP string) (bool, error) {
	res, err := r.db.ExecContext(ctx, r.q(`UPDATE uploads
		SET deleted_at = ?, delete_reason = 'user', delete_client_ip = ?
		WHERE share_id = ? AND original_filename = ? AND deleted_at IS NULL AND expires_at > ?`),
		now, clientIP, shareID, filename, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ExpireUploads logically deletes up to limit expired uploads.
func (r *Repo) ExpireUploads(ctx context.Context, now int64, limit int) (int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, r.q(`SELECT id FROM uploads WHERE deleted_at IS NULL AND expires_at <= ? ORDER BY expires_at ASC LIMIT ?`), now, limit)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(ids)+1)
	args = append(args, now)
	placeholders := make([]string, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	query := `UPDATE uploads SET deleted_at = ?, delete_reason = 'expired' WHERE deleted_at IS NULL AND id IN (` + strings.Join(placeholders, ",") + `)`
	res, err := tx.ExecContext(ctx, r.q(query), args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(n), nil
}

// StartBlobCreatingFromPurged atomically moves a purged blob back to creating
// for the given storage backend.
func (r *Repo) StartBlobCreatingFromPurged(ctx context.Context, hash, backend string, now int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, r.q(`UPDATE blobs SET state = 'creating', storage_backend = ?, updated_at = ?, purged_at = NULL WHERE hash = ? AND state = 'purged'`), backend, now, hash)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UpdateCreatingBlobBackend records the configured backend on a blob that is
// still being created.
func (r *Repo) UpdateCreatingBlobBackend(ctx context.Context, hash, backend string, now int64) error {
	_, err := r.db.ExecContext(ctx, r.q(`UPDATE blobs SET storage_backend = ?, updated_at = ? WHERE hash = ? AND state = 'creating'`), backend, now, hash)
	return err
}

// StartBlobPurging atomically transitions an active blob to purging only when
// no active upload, no recorded presigned URL valid at now, and no one-time
// download inside the grace window reference it at the moment of the update.
// This closes the race between orphan selection and a concurrent upload
// inserting (and possibly consuming) a reference; downloadedCutoff mirrors
// ListOrphanBlobs so in-flight streams stay valid during the grace period.
func (r *Repo) StartBlobPurging(ctx context.Context, hash string, now, downloadedCutoff int64) (bool, error) {
	res, err := r.db.ExecContext(ctx, r.q(`UPDATE blobs SET state = 'purging', updated_at = ?
		WHERE hash = ?
		  AND state = 'active'
		  AND NOT EXISTS (
		    SELECT 1 FROM uploads u
		    WHERE u.blob_hash = blobs.hash AND u.deleted_at IS NULL AND u.expires_at > ?
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM uploads u
		    WHERE u.blob_hash = blobs.hash AND u.delete_reason = 'downloaded' AND u.deleted_at > ?
		  )
		  AND NOT EXISTS (
		    SELECT 1 FROM uploads u
		    WHERE u.blob_hash = blobs.hash AND u.presign_expires_at IS NOT NULL AND u.presign_expires_at > ?
		  )`), now, hash, now, downloadedCutoff, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SQLiteFilePath extracts the filesystem path from a SQLite DSN. It returns
// ":memory:" for in-memory databases.
func SQLiteFilePath(dsn string) string { return sqliteFilePath(dsn) }

func sqliteFilePath(dsn string) string {
	raw := strings.TrimPrefix(dsn, "file:")
	pathPart, queryPart, _ := strings.Cut(raw, "?")
	if queryPart != "" {
		if values, err := url.ParseQuery(queryPart); err == nil && strings.EqualFold(values.Get("mode"), "memory") {
			return ":memory:"
		}
	}
	if i := strings.IndexAny(pathPart, "#"); i >= 0 {
		pathPart = pathPart[:i]
	}
	if pathPart == "" {
		return ":memory:"
	}
	return pathPart
}
