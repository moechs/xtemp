package repo

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func externalID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding).EncodeToString(b)[:n]
}

func TestExternalDatabases(t *testing.T) {
	cases := []struct {
		driver string
		env    string
	}{
		{"mysql", "XTEMP_TEST_MYSQL_DSN"},
		{"postgres", "XTEMP_TEST_POSTGRES_DSN"},
	}
	require := os.Getenv("XTEMP_TEST_REQUIRE_EXTERNAL") == "1"
	for _, tc := range cases {
		dsn := os.Getenv(tc.env)
		if dsn == "" {
			if require {
				t.Fatalf("%s not set", tc.env)
			}
			t.Logf("skipping %s: %s not set", tc.driver, tc.env)
			continue
		}
		t.Run(tc.driver, func(t *testing.T) {
			ctx := context.Background()
			if tc.driver == "mysql" {
				verifyMySQLMigrationResumable(t, ctx, dsn)
			}
			r, err := Open(ctx, tc.driver, dsn)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer r.Close()
			now := time.Now().Unix()
			hash := fmt.Sprintf("%s%s", externalID(30), externalID(22))[:52]
			if err := r.InsertBlobIfAbsent(ctx, hash, 12, "local", now); err != nil {
				t.Fatal(err)
			}
			if err := r.InsertBlobIfAbsent(ctx, hash, 12, "local", now); err != nil {
				t.Fatal(err)
			}
			ok, err := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now)
			if err != nil || !ok {
				t.Fatalf("cas active: %v %v", ok, err)
			}
			shareID := externalID(16)
			u := &Upload{ShareID: shareID, BlobHash: hash, OriginalFilename: "ext.txt", Size: 12,
				StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1", UserAgent: "ua",
				UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 60}
			if err := r.CreateUpload(ctx, u); err != nil {
				t.Fatal(err)
			}
			got, err := r.GetUpload(ctx, shareID)
			if err != nil || got.OriginalFilename != "ext.txt" {
				t.Fatalf("get upload: %+v %v", got, err)
			}
			// An active upload must block atomic orphan reclamation.
			if ok, err := r.StartBlobPurging(ctx, hash, now+1, now+1); err != nil || ok {
				t.Fatalf("StartBlobPurging with active upload: %v %v", ok, err)
			}
			ok, err = r.ConsumeOnceUpload(ctx, shareID, "ext.txt", now+1, "203.0.113.9", 0)
			if err != nil || !ok {
				t.Fatalf("consume: %v %v", ok, err)
			}
			ok, err = r.ConsumeOnceUpload(ctx, shareID, "ext.txt", now+2, "203.0.113.9", 0)
			if err != nil || ok {
				t.Fatalf("second consume must fail: %v %v", ok, err)
			}
			orphans, err := r.ListOrphanBlobs(ctx, now+3, now+3, 50)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, b := range orphans {
				if b.Hash == hash {
					found = true
				}
			}
			if !found {
				t.Fatal("orphan blob not listed")
			}
			if ok, err := r.StartBlobPurging(ctx, hash, now+4, now+3); err != nil || !ok {
				t.Fatalf("start purging: %v %v", ok, err)
			}
			if ok, err := r.MarkBlobPurged(ctx, hash, now+5); err != nil || !ok {
				t.Fatalf("mark purged: %v %v", ok, err)
			}
			// keep-mode expiry path
			share2 := externalID(16)
			hash2 := fmt.Sprintf("%s%s", externalID(30), externalID(22))[:52]
			if err := r.InsertBlobIfAbsent(ctx, hash2, 1, "local", now); err != nil {
				t.Fatal(err)
			}
			if ok, _ := r.CASBlobState(ctx, hash2, BlobCreating, BlobActive, now); !ok {
				t.Fatal("activate hash2")
			}
			if err := r.CreateUpload(ctx, &Upload{ShareID: share2, BlobHash: hash2, OriginalFilename: "e.txt", Size: 1,
				StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "post",
				UploadedAt: now - 100, ExpiresAt: now - 10}); err != nil {
				t.Fatal(err)
			}
			n, err := r.ExpireUploads(ctx, now, 1000)
			if err != nil || n < 1 {
				t.Fatalf("expire uploads n=%d err=%v", n, err)
			}
			got, _ = r.GetUpload(ctx, share2)
			if got.DeleteReason == nil || *got.DeleteReason != ReasonExpired {
				t.Fatalf("expired audit: %+v", got)
			}
			if _, err := r.ListUploads(ctx, UploadFilter{Limit: 20, Status: "deleted", Search: "ext"}, now); err != nil {
				t.Fatalf("list uploads audit query: %v", err)
			}
			if _, err := r.AuditStats(ctx, nil, nil, now); err != nil {
				t.Fatalf("audit stats query: %v", err)
			}
			if _, err := r.CleanupReclaimedUploads(ctx, 20); err != nil {
				t.Fatalf("cleanup reclaimed uploads: %v", err)
			}
			share3 := externalID(16)
			hash3 := fmt.Sprintf("%s%s", externalID(30), externalID(22))[:52]
			if err := r.InsertBlobIfAbsent(ctx, hash3, 1, "local", now); err != nil {
				t.Fatal(err)
			}
			if ok, err := r.CASBlobState(ctx, hash3, BlobCreating, BlobActive, now); err != nil || !ok {
				t.Fatalf("activate concurrent blob: %v %v", ok, err)
			}
			if err := r.CreateUpload(ctx, &Upload{ShareID: share3, BlobHash: hash3, OriginalFilename: "race.txt", Size: 1,
				StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1", UploadMethod: "put",
				UploadedAt: now, ExpiresAt: now + 60}); err != nil {
				t.Fatal(err)
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			var consumeOK, deleteOK bool
			var consumeErr, deleteErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				consumeOK, consumeErr = r.ConsumeOnceUpload(ctx, share3, "race.txt", now+1, "1.1.1.1", 0)
			}()
			go func() {
				defer wg.Done()
				<-start
				deleteOK, deleteErr = r.SoftDeleteUpload(ctx, share3, "race.txt", now+1, "2.2.2.2")
			}()
			close(start)
			wg.Wait()
			if consumeErr != nil || deleteErr != nil || consumeOK == deleteOK {
				t.Fatalf("concurrent consume/delete: consume=%v/%v delete=%v/%v", consumeOK, consumeErr, deleteOK, deleteErr)
			}
			got, err = r.GetUpload(ctx, share3)
			if err != nil || got.DeletedAt == nil || got.DeleteReason == nil {
				t.Fatalf("upload after concurrent consume/delete: %+v err=%v", got, err)
			}
			wantReason := ReasonDownloaded
			if deleteOK {
				wantReason = ReasonUser
			}
			if *got.DeleteReason != wantReason {
				t.Fatalf("delete reason = %q, want %q", *got.DeleteReason, wantReason)
			}
			share4 := externalID(16)
			hash4 := fmt.Sprintf("%s%s", externalID(30), externalID(22))[:52]
			if err := r.InsertBlobIfAbsent(ctx, hash4, 1, "local", now); err != nil {
				t.Fatal(err)
			}
			if ok, err := r.CASBlobState(ctx, hash4, BlobCreating, BlobActive, now); err != nil || !ok {
				t.Fatalf("activate collation blob: %v %v", ok, err)
			}
			if err := r.CreateUpload(ctx, &Upload{ShareID: share4, BlobHash: hash4, OriginalFilename: "Case.txt", Size: 1,
				StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "put",
				UploadedAt: now, ExpiresAt: now + 60}); err != nil {
				t.Fatal(err)
			}
			matches, err := r.ListUploads(ctx, UploadFilter{Filename: "CASE", Limit: 20}, now)
			if err != nil || len(matches) != 1 || matches[0].ShareID != share4 {
				t.Fatalf("case-insensitive filename filter: %+v err=%v", matches, err)
			}
			if ok, err := r.SoftDeleteUpload(ctx, share4, "case.txt", now+1, "127.0.0.1"); err != nil || ok {
				t.Fatalf("case-insensitive delete must fail: %v %v", ok, err)
			}
			if ok, err := r.SoftDeleteUpload(ctx, share4, "Case.txt", now+1, "127.0.0.1"); err != nil || !ok {
				t.Fatalf("exact filename delete failed: %v %v", ok, err)
			}
		})
	}
}

func verifyMySQLMigrationResumable(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Simulate a first migration run that stopped after creating blobs.
	stmts := []string{
		"DROP TABLE IF EXISTS uploads",
		"DROP TABLE IF EXISTS blobs",
		"DROP TABLE IF EXISTS schema_migrations",
		`CREATE TABLE blobs (
			hash VARCHAR(52) NOT NULL PRIMARY KEY,
			size BIGINT NOT NULL,
			storage_backend VARCHAR(16) NOT NULL,
			state VARCHAR(16) NOT NULL,
			updated_at BIGINT NOT NULL,
			purged_at BIGINT,
			KEY ix_blobs_state_updated (state, updated_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("prepare partial migration: %v", err)
		}
	}
	r, err := Open(ctx, "mysql", dsn)
	if err != nil {
		t.Fatalf("open after partial migration: %v", err)
	}
	r.Close()
	var applied int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(1) FROM schema_migrations WHERE version = '0001_init'").Scan(&applied); err != nil {
		t.Fatalf("check migration version: %v", err)
	}
	if applied != 1 {
		t.Fatalf("migration version rows = %d, want 1", applied)
	}
	var uploadIndexes int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT index_name) FROM information_schema.statistics WHERE table_schema = DATABASE() AND table_name = 'uploads' AND index_name IN ('ux_uploads_share_id', 'ix_uploads_expires', 'ix_uploads_blob_active')").Scan(&uploadIndexes); err != nil {
		t.Fatalf("check uploads indexes: %v", err)
	}
	if uploadIndexes != 3 {
		t.Fatalf("uploads indexes = %d, want 3", uploadIndexes)
	}
	// Simulate a crash between the last DDL statement and writing the version row.
	if _, err := db.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version = '0001_init'"); err != nil {
		t.Fatalf("reset migration version: %v", err)
	}
	r2, err := Open(ctx, "mysql", dsn)
	if err != nil {
		t.Fatalf("re-run migration against existing schema: %v", err)
	}
	r2.Close()
}
