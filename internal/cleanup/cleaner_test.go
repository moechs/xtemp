package cleanup

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
	"github.com/moechs/xtemp/internal/xtemp"
)

func TestRunOnceExpiresPurgesAndPreservesUnknownFiles(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	cfg, err := config.LoadFrom(func(k string) string {
		switch k {
		case "XTEMP_STORAGE_PATH":
			return base
		case "XTEMP_DB_PATH":
			return filepath.Join(base, "xtemp.db")
		case "XTEMP_RETENTION_SECONDS":
			return "100"
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Open(ctx, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	st, err := store.NewLocalStore(cfg.StoragePath, cfg.TmpPath)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_000_000, 0)
	mkBlob := func(content string, state string, backend string) string {
		h := xtemp.EncodeHash(func() []byte { s := [32]byte{}; copy(s[:], []byte(content)); return s[:] }())
		if err := st.Put(ctx, h, strings.NewReader(content), int64(len(content))); err != nil {
			t.Fatal(err)
		}
		if err := r.InsertBlobIfAbsent(ctx, h, int64(len(content)), backend, now.Unix()-200); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.CASBlobState(ctx, h, repo.BlobCreating, state, now.Unix()-200); err != nil || !ok {
			t.Fatalf("state transition failed: %v %v", ok, err)
		}
		return h
	}
	activeHash := mkBlob("active-content", repo.BlobActive, "local")
	orphanHash := mkBlob("orphan-content", repo.BlobActive, "local")
	expiredHash := mkBlob("expired-content", repo.BlobActive, "local")
	mismatchHash := mkBlob("mismatch-content", repo.BlobActive, "s3")

	// Active upload keeps activeHash alive.
	if err := r.CreateUpload(ctx, &repo.Upload{ShareID: "aaaaaaaaaaaaaaaa", BlobHash: activeHash, OriginalFilename: "a.txt",
		Size: 1, StorageBackend: "local", DownloadMode: repo.ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "put",
		UploadedAt: now.Unix() - 50, ExpiresAt: now.Unix() + 500}); err != nil {
		t.Fatal(err)
	}
	// Expired upload gets logically deleted and its blob becomes orphan.
	if err := r.CreateUpload(ctx, &repo.Upload{ShareID: "bbbbbbbbbbbbbbbb", BlobHash: expiredHash, OriginalFilename: "b.txt",
		Size: 1, StorageBackend: "local", DownloadMode: repo.ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "put",
		UploadedAt: now.Unix() - 500, ExpiresAt: now.Unix() - 10}); err != nil {
		t.Fatal(err)
	}
	// Orphan blob has no upload record at all.

	// Unknown file in storage root must never be removed.
	unknown := filepath.Join(cfg.StoragePath, "user-file.txt")
	if err := os.WriteFile(unknown, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Stale app temp file vs fresh app temp file vs unrelated stale entry.
	staleTmp := filepath.Join(cfg.TmpPath, "upload-stale.part")
	staleBlobTmp := filepath.Join(cfg.TmpPath, "blob-stale.part")
	freshTmp := filepath.Join(cfg.TmpPath, "upload-fresh.part")
	unrelatedTmp := filepath.Join(cfg.TmpPath, "stale.part")
	for _, path := range []string{staleTmp, staleBlobTmp, freshTmp, unrelatedTmp} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stagingDir := filepath.Join(cfg.StoragePath, "blobs", ".staging")
	staleStaging := filepath.Join(stagingDir, "blob-publish-stale")
	freshStaging := filepath.Join(stagingDir, "blob-publish-fresh")
	for _, path := range []string{staleStaging, freshStaging} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := now.Add(-2 * time.Hour)
	_ = os.Chtimes(staleTmp, old, old)
	_ = os.Chtimes(staleBlobTmp, old, old)
	_ = os.Chtimes(unrelatedTmp, old, old)
	_ = os.Chtimes(staleStaging, old, old)
	staleLink := filepath.Join(cfg.TmpPath, "upload-stale-link")
	if err := os.Symlink(unrelatedTmp, staleLink); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	staleDir := filepath.Join(cfg.TmpPath, "upload-stale-dir")
	if err := os.MkdirAll(staleDir, 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(staleDir, old, old)

	cleaner := New(r, st, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	cleaner.Now = func() time.Time { return now }
	stats, err := cleaner.RunOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Expired != 1 || stats.Purged != 2 || stats.DeleteErrors != 0 || stats.TempRemoved != 2 || stats.StagingRemoved != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	// Active upload and blob survive.
	up, err := r.GetUpload(ctx, "aaaaaaaaaaaaaaaa")
	if err != nil || up.DeletedAt != nil {
		t.Fatalf("active upload was modified: %+v %v", up, err)
	}
	if _, err := st.Open(ctx, activeHash, 0, -1); err != nil {
		t.Fatalf("active blob removed: %v", err)
	}
	// Expired upload is soft deleted with reason, audit retained.
	up, err = r.GetUpload(ctx, "bbbbbbbbbbbbbbbb")
	if err != nil || up.DeletedAt == nil || up.DeleteReason == nil || *up.DeleteReason != repo.ReasonExpired {
		t.Fatalf("expired audit: %+v %v", up, err)
	}
	// Orphan and expired blobs are purged.
	if _, err := st.Open(ctx, orphanHash, 0, -1); err == nil {
		t.Fatal("orphan blob should be purged")
	}
	if _, err := st.Open(ctx, expiredHash, 0, -1); err == nil {
		t.Fatal("expired blob should be purged")
	}
	blob, _ := r.GetBlob(ctx, orphanHash)
	if blob.State != repo.BlobPurged || blob.PurgedAt == nil {
		t.Fatalf("orphan blob row: %+v", blob)
	}
	mismatch, _ := r.GetBlob(ctx, mismatchHash)
	if mismatch.State != repo.BlobActive || mismatch.PurgedAt != nil {
		t.Fatalf("mismatched backend blob must not be reclaimed: %+v", mismatch)
	}
	if _, err := st.Open(ctx, mismatchHash, 0, -1); err != nil {
		t.Fatalf("mismatched backend physical file must remain: %v", err)
	}
	if _, err := os.Stat(unknown); err != nil {
		t.Fatalf("unknown file was removed: %v", err)
	}
	if _, err := os.Stat(staleTmp); !os.IsNotExist(err) {
		t.Fatal("stale temp was not removed")
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Fatal("fresh temp should remain")
	}
	if _, err := os.Stat(unrelatedTmp); err != nil {
		t.Fatalf("unrelated stale temp entry was removed: %v", err)
	}
	if _, err := os.Stat(staleDir); err != nil {
		t.Fatalf("matching stale directory was removed: %v", err)
	}
	if _, err := os.Lstat(staleLink); err != nil {
		t.Fatalf("matching stale symlink was removed: %v", err)
	}
	if _, err := os.Stat(staleStaging); !os.IsNotExist(err) {
		t.Fatal("stale staging file was not removed")
	}
	if _, err := os.Stat(freshStaging); err != nil {
		t.Fatalf("fresh staging file should remain: %v", err)
	}
}

func TestRunRepeatsAndStopsOnCancel(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	cfg, err := config.LoadFrom(func(k string) string {
		switch k {
		case "XTEMP_STORAGE_PATH":
			return base
		case "XTEMP_DB_PATH":
			return filepath.Join(base, "xtemp.db")
		default:
			return ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := repo.Open(ctx, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	st, err := store.NewLocalStore(cfg.StoragePath, cfg.TmpPath)
	if err != nil {
		t.Fatal(err)
	}
	interval := int64(1)
	if _, err := cfg.Runtime().ApplyPatch(config.SettingsPatch{CleanupIntervalSeconds: &interval}); err != nil {
		t.Fatal(err)
	}
	cleaner := New(r, st, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	createExpired := func(shareID string) {
		t.Helper()
		content := "run-loop-" + shareID
		h := xtemp.EncodeHash(func() []byte {
			s := [32]byte{}
			copy(s[:], []byte(content))
			return s[:]
		}())
		now := time.Now().Unix()
		if err := st.Put(ctx, h, strings.NewReader(content), int64(len(content))); err != nil {
			t.Fatal(err)
		}
		if err := r.InsertBlobIfAbsent(ctx, h, int64(len(content)), "local", now); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.CASBlobState(ctx, h, repo.BlobCreating, repo.BlobActive, now); err != nil || !ok {
			t.Fatalf("activate blob: %v %v", ok, err)
		}
		if err := r.CreateUpload(ctx, &repo.Upload{
			ShareID: shareID, BlobHash: h, OriginalFilename: "x.txt", Size: int64(len(content)),
			StorageBackend: "local", DownloadMode: repo.ModeKeep, ClientIP: "127.0.0.1",
			UploadMethod: "put", UploadedAt: now - 10, ExpiresAt: now - 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	waitDeleted := func(shareID string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			up, err := r.GetUpload(ctx, shareID)
			if err == nil && up.DeletedAt != nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("upload %s was not expired", shareID)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	createExpired("runloopfirst0001")
	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		cleaner.Run(runCtx)
		close(done)
	}()
	waitDeleted("runloopfirst0001")
	createExpired("runloopsecond001")
	waitDeleted("runloopsecond001")
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleaner did not stop after context cancellation")
	}
}
