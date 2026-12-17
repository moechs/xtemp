package repo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuditQueriesAndCleanup(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()

	addBlob := func(hash string, size int64, purged bool, purgedAt *int64) {
		t.Helper()
		if err := r.InsertBlobIfAbsent(ctx, hash, size, "local", now-1000); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now-999); err != nil || !ok {
			t.Fatalf("activate blob: %v %v", ok, err)
		}
		if purged {
			if ok, err := r.CASBlobState(ctx, hash, BlobActive, BlobPurging, now-500); err != nil || !ok {
				t.Fatalf("purging blob: %v %v", ok, err)
			}
			if purgedAt != nil {
				if ok, err := r.MarkBlobPurged(ctx, hash, *purgedAt); err != nil || !ok {
					t.Fatalf("mark purged: %v %v", ok, err)
				}
			} else if _, err := r.db.ExecContext(ctx, r.q(`UPDATE blobs SET state = 'purged', updated_at = ? WHERE hash = ?`), now-500, hash); err != nil {
				t.Fatal(err)
			}
		}
	}
	uploadID := func(shareID string) int64 {
		t.Helper()
		u, err := r.GetUpload(context.Background(), shareID)
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	addUpload := func(shareID, hash, filename string, size int64, mode string, uploadedAt, expiresAt int64, ip string) int64 {
		t.Helper()
		u := &Upload{
			ShareID: shareID, BlobHash: hash, OriginalFilename: filename, Size: size,
			StorageBackend: "local", DownloadMode: mode, ClientIP: ip, UserAgent: "ua-" + shareID,
			UploadMethod: "put", UploadedAt: uploadedAt, ExpiresAt: expiresAt,
		}
		if err := r.CreateUpload(ctx, u); err != nil {
			t.Fatal(err)
		}
		return uploadID(shareID)
	}
	markDeleted := func(shareID, reason string, deletedAt int64, ip string) {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, r.q(`UPDATE uploads SET deleted_at = ?, delete_reason = ?, delete_client_ip = ? WHERE share_id = ?`), deletedAt, reason, ip, shareID); err != nil {
			t.Fatal(err)
		}
	}

	hActive := strings.Repeat("a", 52)
	hExpired := strings.Repeat("b", 52)
	hRecovered := strings.Repeat("c", 52)
	hDownloaded := strings.Repeat("d", 52)
	hUser := strings.Repeat("e", 52)
	purgedAt := now - 300
	addBlob(hActive, 300, false, nil)
	addBlob(hExpired, 1000, true, &purgedAt)
	addBlob(hRecovered, 50, true, nil)
	addBlob(hDownloaded, 20, true, &purgedAt)
	addBlob(hUser, 30, true, &purgedAt)

	activeID := addUpload("active0000000001", hActive, "active.txt", 100, ModeKeep, now-50, now+3600, "10.0.0.1")
	expiredLiveID := addUpload("expired000000001", hActive, "expired-live.txt", 200, ModeKeep, now-500, now-5, "10.0.0.2")
	expiredID := addUpload("expired000000002", hExpired, "backup.tar.gz", 1000, ModeKeep, now-600, now-100, "10.0.0.3")
	markDeleted("expired000000002", ReasonExpired, now-100, "10.0.0.3")
	downloadedID := addUpload("downloaded000001", hDownloaded, "once%_file.txt", 20, ModeOnce, now-700, now-50, "10.0.0.4")
	markDeleted("downloaded000001", ReasonDownloaded, now-50, "10.0.0.9")
	userID := addUpload("user000000000001", hUser, "user.txt", 30, ModeOnce, now-800, now-60, "10.0.0.5")
	markDeleted("user000000000001", ReasonUser, now-60, "10.0.0.8")
	recoveredID := addUpload("unpurged0000001", hRecovered, "recovered.txt", 50, ModeKeep, now-900, now-200, "10.0.0.6")
	markDeleted("unpurged0000001", ReasonExpired, now-200, "10.0.0.6")
	if _, err := r.db.ExecContext(ctx, r.q(`UPDATE uploads SET download_count = 2, last_download_at = ? WHERE share_id = ?`), now-10, "active0000000001"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, r.q(`UPDATE uploads SET download_count = 3, last_download_at = ? WHERE share_id = ?`), now-11, "expired000000001"); err != nil {
		t.Fatal(err)
	}

	// List and filters.
	all, err := r.ListUploads(ctx, UploadFilter{Limit: 50}, now)
	if err != nil || len(all) != 6 {
		t.Fatalf("all uploads len=%d err=%v", len(all), err)
	}
	if all[0].ID <= all[len(all)-1].ID {
		t.Fatalf("uploads not ordered newest first: %+v", all)
	}
	assertOne := func(name string, f UploadFilter, wantID int64) {
		t.Helper()
		got, err := r.ListUploads(ctx, f, now)
		if err != nil || len(got) != 1 || got[0].ID != wantID {
			t.Fatalf("%s: got %+v err=%v want id=%d", name, got, err, wantID)
		}
	}
	assertOne("active", UploadFilter{Status: "active"}, activeID)
	assertOne("expired", UploadFilter{Status: "expired"}, expiredLiveID)
	deleted, err := r.ListUploads(ctx, UploadFilter{Status: "deleted"}, now)
	if err != nil || len(deleted) != 4 {
		t.Fatalf("deleted len=%d err=%v", len(deleted), err)
	}
	reasonExpired, err := r.ListUploads(ctx, UploadFilter{Reason: ReasonExpired, Limit: 50}, now)
	if err != nil || len(reasonExpired) != 2 || reasonExpired[0].ID != recoveredID || reasonExpired[1].ID != expiredID {
		t.Fatalf("reason expired=%+v err=%v", reasonExpired, err)
	}
	assertOne("reason downloaded", UploadFilter{Reason: ReasonDownloaded}, downloadedID)
	assertOne("filename case-insensitive", UploadFilter{Filename: "BACKUP"}, expiredID)
	assertOne("filename escaped wildcard", UploadFilter{Filename: "%"}, downloadedID)
	assertOne("ip", UploadFilter{IP: "10.0.0.3"}, expiredID)
	assertOne("search delete ip", UploadFilter{Search: "10.0.0.9"}, downloadedID)
	sizeFiltered, err := r.ListUploads(ctx, UploadFilter{MinSize: int64Ptr(100), MaxSize: int64Ptr(500), Limit: 50}, now)
	if err != nil || len(sizeFiltered) != 2 {
		t.Fatalf("size filter len=%d err=%v", len(sizeFiltered), err)
	}
	page1, err := r.ListUploads(ctx, UploadFilter{Limit: 2}, now)
	if err != nil || len(page1) != 2 {
		t.Fatalf("page1 len=%d err=%v", len(page1), err)
	}
	page2, err := r.ListUploads(ctx, UploadFilter{Limit: 2, BeforeID: page1[len(page1)-1].ID}, now)
	if err != nil || len(page2) != 2 || page2[0].ID >= page1[len(page1)-1].ID {
		t.Fatalf("page2=%+v err=%v", page2, err)
	}

	// Stats and time range.
	stats, err := r.AuditStats(ctx, nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Uploads != 6 || stats.UploadBytes != 1400 || stats.OnceCount != 2 || stats.KeepCount != 4 ||
		stats.Active != 1 || stats.Expired != 1 || stats.Deleted != 4 ||
		stats.DeletedDownloaded != 1 || stats.DeletedUser != 1 || stats.DeletedExpired != 2 ||
		stats.DownloadTotal != 5 || stats.FilesWithDownloads != 2 ||
		stats.BlobsTotal != 5 || stats.BlobsActive != 1 || stats.BlobsPurged != 4 ||
		stats.BlobActiveBytes != 300 || stats.BlobPurgedBytes != 1100 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	since := now - 650
	ranged, err := r.AuditStats(ctx, &since, nil, now)
	if err != nil || ranged.Uploads != 3 || ranged.DownloadTotal != 5 {
		t.Fatalf("ranged stats=%+v err=%v", ranged, err)
	}
	until := now - 700
	ranged, err = r.AuditStats(ctx, nil, &until, now)
	if err != nil || ranged.Uploads != 3 {
		t.Fatalf("until stats=%+v err=%v", ranged, err)
	}

	// Cleanup removes only deleted uploads whose blobs have purged_at set.
	cleanupStats, err := r.CleanupReclaimedUploads(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if cleanupStats.Total != 3 || cleanupStats.Expired != 1 || cleanupStats.Downloaded != 1 || cleanupStats.User != 1 {
		t.Fatalf("cleanup stats=%+v", cleanupStats)
	}
	for _, id := range []int64{activeID, expiredLiveID, recoveredID} {
		if _, err := getUploadByID(ctx, r, id); err != nil {
			t.Fatalf("remaining upload %d missing: %v", id, err)
		}
	}
	for _, id := range []int64{expiredID, downloadedID, userID} {
		if _, err := getUploadByID(ctx, r, id); err == nil {
			t.Fatalf("upload %d should be deleted", id)
		}
	}
	var blobCount int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM blobs`).Scan(&blobCount); err != nil || blobCount != 5 {
		t.Fatalf("blobs must not be deleted: count=%d err=%v", blobCount, err)
	}
	again, err := r.CleanupReclaimedUploads(ctx, 2)
	if err != nil || again.Total != 0 {
		t.Fatalf("second cleanup=%+v err=%v", again, err)
	}
}

func getUploadByID(ctx context.Context, r *Repo, id int64) (int64, error) {
	var got int64
	err := r.db.QueryRowContext(ctx, r.q(`SELECT id FROM uploads WHERE id = ?`), id).Scan(&got)
	return got, err
}

func int64Ptr(v int64) *int64 { return &v }

func TestSQLiteFilePathExport(t *testing.T) {
	if got := SQLiteFilePath("file:./db/xtemp.db?_pragma=busy_timeout(5000)"); got != "./db/xtemp.db" {
		t.Fatalf("SQLiteFilePath = %q", got)
	}
	if got := SQLiteFilePath("postgres://example"); got != "postgres://example" {
		t.Fatalf("non-sqlite SQLiteFilePath = %q", got)
	}
}

func TestSQLiteFilePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "perm.db")
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	r, err := Open(context.Background(), "sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("sqlite file mode = %o, want 600", perm)
	}
}
