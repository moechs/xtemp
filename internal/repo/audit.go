package repo

import (
	"context"
	"database/sql"
	"strings"
)

// UploadStatus describes the logical state of an upload at a point in time.
func UploadStatus(u *Upload, now int64) string {
	if u.DeletedAt != nil {
		return "deleted"
	}
	if u.ExpiresAt <= now {
		return "expired"
	}
	return "active"
}

// UploadFilter controls ListUploads queries.
type UploadFilter struct {
	Since    *int64
	Until    *int64
	ShareID  string
	Filename string
	IP       string
	Search   string
	Mode     string
	Status   string
	Reason   string
	MinSize  *int64
	MaxSize  *int64
	BeforeID int64
	Limit    int
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")
	return "%" + replacer.Replace(value) + "%"
}

// ListUploads returns upload rows matching filter, newest first.
func (r *Repo) ListUploads(ctx context.Context, filter UploadFilter, now int64) ([]Upload, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	query := `SELECT ` + uploadColumns + ` FROM uploads WHERE 1=1`
	args := make([]any, 0, 16)
	add := func(condition string, values ...any) {
		query += " AND " + condition
		args = append(args, values...)
	}
	if filter.BeforeID > 0 {
		add("id < ?", filter.BeforeID)
	}
	if filter.Since != nil {
		add("uploaded_at >= ?", *filter.Since)
	}
	if filter.Until != nil {
		add("uploaded_at <= ?", *filter.Until)
	}
	if filter.ShareID != "" {
		add("share_id = ?", filter.ShareID)
	}
	if filter.Filename != "" {
		add("LOWER(original_filename) LIKE LOWER(?) ESCAPE '!'", escapeLike(filter.Filename))
	}
	if filter.IP != "" {
		add("client_ip = ?", filter.IP)
	}
	if filter.Search != "" {
		pattern := escapeLike(filter.Search)
		add("(LOWER(original_filename) LIKE LOWER(?) ESCAPE '!' OR LOWER(share_id) LIKE LOWER(?) ESCAPE '!' OR LOWER(client_ip) LIKE LOWER(?) ESCAPE '!' OR LOWER(delete_client_ip) LIKE LOWER(?) ESCAPE '!')", pattern, pattern, pattern, pattern)
	}
	if filter.Mode != "" {
		add("download_mode = ?", filter.Mode)
	}
	switch filter.Status {
	case "active":
		add("deleted_at IS NULL AND expires_at > ?", now)
	case "expired":
		add("deleted_at IS NULL AND expires_at <= ?", now)
	case "deleted":
		add("deleted_at IS NOT NULL")
	}
	if filter.Reason != "" {
		add("delete_reason = ?", filter.Reason)
	}
	if filter.MinSize != nil {
		add("size >= ?", *filter.MinSize)
	}
	if filter.MaxSize != nil {
		add("size <= ?", *filter.MaxSize)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, r.q(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Upload
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// AuditStats contains aggregate database statistics from uploads and blobs.
type AuditStats struct {
	Uploads            int64 `json:"uploads"`
	UploadBytes        int64 `json:"upload_bytes"`
	OnceCount          int64 `json:"once_count"`
	KeepCount          int64 `json:"keep_count"`
	Active             int64 `json:"active"`
	Expired            int64 `json:"expired"`
	Deleted            int64 `json:"deleted"`
	DeletedDownloaded  int64 `json:"deleted_downloaded"`
	DeletedUser        int64 `json:"deleted_user"`
	DeletedExpired     int64 `json:"deleted_expired"`
	DownloadTotal      int64 `json:"download_total"`
	FilesWithDownloads int64 `json:"files_with_downloads"`

	BlobsTotal        int64 `json:"blobs_total"`
	BlobsActive       int64 `json:"blobs_active"`
	BlobsCreating     int64 `json:"blobs_creating"`
	BlobsPurging      int64 `json:"blobs_purging"`
	BlobsPurged       int64 `json:"blobs_purged"`
	BlobActiveBytes   int64 `json:"blob_active_bytes"`
	BlobCreatingBytes int64 `json:"blob_creating_bytes"`
	BlobPurgingBytes  int64 `json:"blob_purging_bytes"`
	BlobPurgedBytes   int64 `json:"blob_purged_bytes"`
}

// AuditStats aggregates upload statistics for the given uploaded_at range and
// current blob state counts.
func (r *Repo) AuditStats(ctx context.Context, since, until *int64, now int64) (AuditStats, error) {
	var stats AuditStats
	query := `WITH u AS (
		SELECT size, download_mode, download_count, deleted_at, delete_reason, expires_at
		FROM uploads WHERE 1=1`
	args := make([]any, 0, 4)
	if since != nil {
		query += " AND uploaded_at >= ?"
		args = append(args, *since)
	}
	if until != nil {
		query += " AND uploaded_at <= ?"
		args = append(args, *until)
	}
	query += `)
	SELECT
		(SELECT COUNT(*) FROM u),
		(SELECT COALESCE(SUM(size), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN download_mode = 'once' THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN download_mode = 'keep' THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN deleted_at IS NULL AND expires_at > ? THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN deleted_at IS NULL AND expires_at <= ? THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN deleted_at IS NOT NULL THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN delete_reason = 'downloaded' THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN delete_reason = 'user' THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN delete_reason = 'expired' THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COALESCE(SUM(download_count), 0) FROM u),
		(SELECT COALESCE(SUM(CASE WHEN download_count > 0 THEN 1 ELSE 0 END), 0) FROM u),
		(SELECT COUNT(*) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'active' THEN 1 ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'creating' THEN 1 ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'purging' THEN 1 ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'purged' THEN 1 ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'active' THEN size ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'creating' THEN size ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'purging' THEN size ELSE 0 END), 0) FROM blobs),
		(SELECT COALESCE(SUM(CASE WHEN state = 'purged' THEN size ELSE 0 END), 0) FROM blobs)`
	args = append(args, now, now)
	row := r.db.QueryRowContext(ctx, r.q(query), args...)
	if err := row.Scan(
		&stats.Uploads, &stats.UploadBytes, &stats.OnceCount, &stats.KeepCount,
		&stats.Active, &stats.Expired, &stats.Deleted,
		&stats.DeletedDownloaded, &stats.DeletedUser, &stats.DeletedExpired,
		&stats.DownloadTotal, &stats.FilesWithDownloads,
		&stats.BlobsTotal, &stats.BlobsActive, &stats.BlobsCreating,
		&stats.BlobsPurging, &stats.BlobsPurged,
		&stats.BlobActiveBytes, &stats.BlobCreatingBytes,
		&stats.BlobPurgingBytes, &stats.BlobPurgedBytes,
	); err != nil {
		return stats, err
	}
	return stats, nil
}

// CleanupStats summarizes removed upload history rows by delete reason.
type CleanupStats struct {
	Total      int64 `json:"total"`
	Expired    int64 `json:"expired"`
	Downloaded int64 `json:"downloaded"`
	User       int64 `json:"user"`
}

// CleanupReclaimedUploads deletes upload history rows that are logically
// deleted and whose blob was fully purged by the cleaner. Blob rows and
// physical storage objects are intentionally left untouched.
func (r *Repo) CleanupReclaimedUploads(ctx context.Context, batchSize int) (CleanupStats, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	var stats CleanupStats
	for {
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return stats, err
		}
		rows, err := tx.QueryContext(ctx, r.q(`SELECT u.id, u.delete_reason
			FROM uploads u
			JOIN blobs b ON b.hash = u.blob_hash
			WHERE u.deleted_at IS NOT NULL
			  AND u.delete_reason IN ('downloaded', 'user', 'expired')
			  AND b.state = 'purged'
			  AND b.purged_at IS NOT NULL
			ORDER BY u.id ASC LIMIT ?`), batchSize)
		if err != nil {
			tx.Rollback()
			return stats, err
		}
		groups := make(map[string][]int64)
		for rows.Next() {
			var id int64
			var reason sql.NullString
			if err := rows.Scan(&id, &reason); err != nil {
				rows.Close()
				tx.Rollback()
				return stats, err
			}
			if reason.Valid {
				groups[reason.String] = append(groups[reason.String], id)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			tx.Rollback()
			return stats, err
		}
		rows.Close()
		if len(groups) == 0 {
			tx.Rollback()
			return stats, nil
		}
		for _, reason := range []string{ReasonExpired, ReasonDownloaded, ReasonUser} {
			ids := groups[reason]
			if len(ids) == 0 {
				continue
			}
			placeholders := make([]string, len(ids))
			args := make([]any, len(ids))
			for i, id := range ids {
				placeholders[i] = "?"
				args[i] = id
			}
			query := `DELETE FROM uploads WHERE id IN (` + strings.Join(placeholders, ",") + `)`
			res, err := tx.ExecContext(ctx, r.q(query), args...)
			if err != nil {
				tx.Rollback()
				return stats, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				tx.Rollback()
				return stats, err
			}
			switch reason {
			case ReasonExpired:
				stats.Expired += n
			case ReasonDownloaded:
				stats.Downloaded += n
			case ReasonUser:
				stats.User += n
			}
			stats.Total += n
		}
		if err := tx.Commit(); err != nil {
			return stats, err
		}
	}
}
