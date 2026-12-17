package repo

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openTestRepo(t *testing.T) *Repo {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "test.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	r, err := Open(context.Background(), "sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestBlobAndUploadLifecycle(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := r.InsertBlobIfAbsent(ctx, hash, 10, "local", now); err != nil {
		t.Fatal(err)
	}
	if err := r.InsertBlobIfAbsent(ctx, hash, 10, "local", now); err != nil {
		t.Fatalf("idempotent insert failed: %v", err)
	}
	b, err := r.GetBlob(ctx, hash)
	if err != nil || b.State != BlobCreating {
		t.Fatalf("blob = %+v, err=%v", b, err)
	}
	ok, err := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now)
	if err != nil || !ok {
		t.Fatalf("cas active failed: %v %v", ok, err)
	}
	if ok, _ := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now); ok {
		t.Fatal("double cas should fail")
	}

	u := &Upload{
		ShareID: "abcdefghijklmnop", BlobHash: hash, OriginalFilename: "a.txt", Size: 10,
		StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1",
		UserAgent: "test", UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 60,
	}
	if err := r.CreateUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetUpload(ctx, u.ShareID)
	if err != nil || got.OriginalFilename != "a.txt" || got.DownloadCount != 0 || got.DeletedAt != nil {
		t.Fatalf("upload = %+v, err=%v", got, err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, u.ShareID, "wrong.txt", now, "1.2.3.4", 0); err != nil || ok {
		t.Fatalf("consume with wrong filename should fail: %v %v", ok, err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, u.ShareID, "a.txt", now+1, "1.2.3.4", 0); err != nil || !ok {
		t.Fatalf("consume failed: %v %v", ok, err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, u.ShareID, "a.txt", now+2, "1.2.3.4", 0); err != nil || ok {
		t.Fatalf("second consume should fail: %v %v", ok, err)
	}
	got, _ = r.GetUpload(ctx, u.ShareID)
	if got.DeleteReason == nil || *got.DeleteReason != ReasonDownloaded || got.DownloadCount != 1 || got.LastDownloadAt == nil {
		t.Fatalf("audit fields after consume: %+v", got)
	}

	// Orphan listing should now return the blob because its only upload is deleted.
	orphans, err := r.ListOrphanBlobs(ctx, now+3, now+3, 10)
	if err != nil || len(orphans) != 1 || orphans[0].Hash != hash {
		t.Fatalf("orphans = %+v, err=%v", orphans, err)
	}
	ok, err = r.CASBlobState(ctx, hash, BlobActive, BlobPurging, now+4)
	if err != nil || !ok {
		t.Fatalf("cas purging failed: %v %v", ok, err)
	}
	if ok, err := r.MarkBlobPurged(ctx, hash, now+5); err != nil || !ok {
		t.Fatalf("mark purged failed: %v %v", ok, err)
	}
	b, _ = r.GetBlob(ctx, hash)
	if b.State != BlobPurged || b.PurgedAt == nil {
		t.Fatalf("blob after purge = %+v", b)
	}
}

func TestKeepUploadDeleteAndExpiry(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := r.InsertBlobIfAbsent(ctx, hash, 5, "local", now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now); !ok {
		t.Fatal("activate failed")
	}
	u := &Upload{ShareID: "keepkeepkeepkeep", BlobHash: hash, OriginalFilename: "k.txt", Size: 5,
		StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "post",
		UploadedAt: now, ExpiresAt: now + 10}
	if err := r.CreateUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordDownload(ctx, u.ShareID, now+1, 0); err != nil {
		t.Fatal(err)
	}
	// Active share keeps blob out of orphan list.
	orphans, err := r.ListOrphanBlobs(ctx, now+2, now+2, 10)
	if err != nil || len(orphans) != 0 {
		t.Fatalf("unexpected orphans: %+v %v", orphans, err)
	}
	if ok, err := r.SoftDeleteUpload(ctx, u.ShareID, "k.txt", now+3, "9.9.9.9"); err != nil || !ok {
		t.Fatalf("soft delete failed: %v %v", ok, err)
	}
	if ok, _ := r.SoftDeleteUpload(ctx, u.ShareID, "k.txt", now+3, "9.9.9.9"); ok {
		t.Fatal("second soft delete should return false")
	}
	got, _ := r.GetUpload(ctx, u.ShareID)
	if got.DeleteReason == nil || *got.DeleteReason != ReasonUser || got.DeleteClientIP == nil || *got.DeleteClientIP != "9.9.9.9" {
		t.Fatalf("delete audit: %+v", got)
	}

	// Expiry sweep.
	for i := 0; i < 3; i++ {
		sh := fmt.Sprintf("expireexpire%04d", i)
		if err := r.CreateUpload(ctx, &Upload{ShareID: sh, BlobHash: hash, OriginalFilename: "e.txt", Size: 5,
			StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "put",
			UploadedAt: now - 100, ExpiresAt: now - 50 + int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := r.ExpireUploads(ctx, now, 2)
	if err != nil || n != 2 {
		t.Fatalf("expire batch = %d, err=%v", n, err)
	}
	n, err = r.ExpireUploads(ctx, now, 10)
	if err != nil || n != 1 {
		t.Fatalf("expire remainder = %d, err=%v", n, err)
	}
	got, _ = r.GetUpload(ctx, "expireexpire0000")
	if got.DeleteReason == nil || *got.DeleteReason != ReasonExpired || got.DeleteClientIP != nil {
		t.Fatalf("expired audit: %+v", got)
	}
}

func TestStaleBlobRecoveryAndRebind(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	h1 := "cccccccccccccccccccccccccccccccccccccccccccccccccccc"
	h2 := "dddddddddddddddddddddddddddddddddddddddddddddddddddd"
	if err := r.InsertBlobIfAbsent(ctx, h1, 1, "local", now-100); err != nil {
		t.Fatal(err)
	}
	if err := r.InsertBlobIfAbsent(ctx, h2, 1, "local", now-100); err != nil {
		t.Fatal(err)
	}
	if ok, _ := r.CASBlobState(ctx, h2, BlobCreating, BlobActive, now-100); !ok {
		t.Fatal("activate h2")
	}
	if ok, _ := r.CASBlobState(ctx, h2, BlobActive, BlobPurging, now-100); !ok {
		t.Fatal("purging h2")
	}
	c, p, err := r.RecoverStaleBlobs(ctx, now, now-10)
	if err != nil || c != 1 || p != 1 {
		t.Fatalf("recovered c=%d p=%d err=%v", c, p, err)
	}
	b1, _ := r.GetBlob(ctx, h1)
	b2, _ := r.GetBlob(ctx, h2)
	if b1.State != BlobPurged || b2.State != BlobPurged {
		t.Fatalf("states after recovery: %s %s (both must be purged)", b1.State, b2.State)
	}
	if b1.PurgedAt == nil || b2.PurgedAt == nil {
		t.Fatalf("recovered blobs must record purged_at: b1=%+v b2=%+v", b1, b2)
	}
	if ok, err := r.StartBlobCreatingFromPurged(ctx, h2, "local", now); err != nil || !ok {
		t.Fatalf("republish purged blob: %v %v", ok, err)
	}
	b2, _ = r.GetBlob(ctx, h2)
	if b2.State != BlobCreating || b2.PurgedAt != nil {
		t.Fatalf("republished blob must clear purged_at: %+v", b2)
	}
	if ok, err := r.CASBlobState(ctx, h2, BlobCreating, BlobPurged, now); err != nil || !ok {
		t.Fatalf("cas creating to purged: %v %v", ok, err)
	}
	b2, _ = r.GetBlob(ctx, h2)
	if b2.PurgedAt == nil {
		t.Fatalf("cas into purged must record purged_at: %+v", b2)
	}
	if _, err := r.GetBlob(ctx, "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"); err != ErrNotFound {
		t.Fatalf("missing blob err = %v", err)
	}
	pg := &Repo{dialect: "postgres"}
	if got := pg.q("SELECT 1 FROM t WHERE a = ? AND b = ?"); got != "SELECT 1 FROM t WHERE a = $1 AND b = $2" {
		t.Fatalf("rebind = %q", got)
	}
}

func TestStartBlobPurgingRespectsActiveUploads(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	freeHash := "ffffffffffffffffffffffffffffffffffffffffffffffffffff"
	usedHash := "gggggggggggggggggggggggggggggggggggggggggggggggggggg"
	for _, h := range []string{freeHash, usedHash} {
		if err := r.InsertBlobIfAbsent(ctx, h, 1, "local", now); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.CASBlobState(ctx, h, BlobCreating, BlobActive, now); err != nil || !ok {
			t.Fatalf("activate %s: %v %v", h, ok, err)
		}
	}
	// An active upload references usedHash; it must block purging even if a
	// stale orphan list included the blob earlier.
	if err := r.CreateUpload(ctx, &Upload{ShareID: "activeactiveacti", BlobHash: usedHash, OriginalFilename: "u.txt",
		Size: 1, StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1", UploadMethod: "put",
		UploadedAt: now, ExpiresAt: now + 100}); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.StartBlobPurging(ctx, usedHash, now, now); err != nil || ok {
		t.Fatalf("StartBlobPurging with active upload = %v, err=%v; want false", ok, err)
	}
	b, _ := r.GetBlob(ctx, usedHash)
	if b.State != BlobActive {
		t.Fatalf("used blob state = %s, want active", b.State)
	}
	if ok, err := r.StartBlobPurging(ctx, freeHash, now, now); err != nil || !ok {
		t.Fatalf("StartBlobPurging unreferenced = %v, err=%v; want true", ok, err)
	}
	b, _ = r.GetBlob(ctx, freeHash)
	if b.State != BlobPurging {
		t.Fatalf("free blob state = %s, want purging", b.State)
	}
}

func TestOpenCreatesSQLiteParentDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "xtemp.db")
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	r, err := Open(context.Background(), "sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestListOrphanBlobsDownloadedGrace(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "hhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhh"
	if err := r.InsertBlobIfAbsent(ctx, hash, 1, "local", now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now); !ok {
		t.Fatal("activate")
	}
	shareID := "onceonceonceonce"
	if err := r.CreateUpload(ctx, &Upload{ShareID: shareID, BlobHash: hash, OriginalFilename: "o.txt", Size: 1,
		StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1", UploadMethod: "put",
		UploadedAt: now, ExpiresAt: now + 1000}); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, shareID, "o.txt", now+1, "127.0.0.1", 0); err != nil || !ok {
		t.Fatalf("consume: %v %v", ok, err)
	}
	// A cutoff before deleted_at keeps the blob out of the orphan list so
	// short-lived presigned URLs and in-flight streams remain valid.
	orphans, err := r.ListOrphanBlobs(ctx, now+10, now, 10)
	if err != nil || len(orphans) != 0 {
		t.Fatalf("protected orphans = %+v err=%v", orphans, err)
	}
	orphans, err = r.ListOrphanBlobs(ctx, now+10, now+2, 10)
	if err != nil || len(orphans) != 1 || orphans[0].Hash != hash {
		t.Fatalf("reclaimable orphans = %+v err=%v", orphans, err)
	}
}

func TestStartBlobPurgingRespectsDownloadedGrace(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "iiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiii"
	if err := r.InsertBlobIfAbsent(ctx, hash, 1, "local", now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now); !ok {
		t.Fatal("activate")
	}
	shareID := "onceonceonceonce"
	if err := r.CreateUpload(ctx, &Upload{ShareID: shareID, BlobHash: hash, OriginalFilename: "o.txt", Size: 1,
		StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1", UploadMethod: "put",
		UploadedAt: now, ExpiresAt: now + 1000}); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, shareID, "o.txt", now+1, "127.0.0.1", 0); err != nil || !ok {
		t.Fatalf("consume: %v %v", ok, err)
	}
	// Inside the presigned download grace window the CAS guard must refuse.
	if ok, err := r.StartBlobPurging(ctx, hash, now+2, now); err != nil || ok {
		t.Fatalf("StartBlobPurging inside grace = %v, err=%v; want false", ok, err)
	}
	b, _ := r.GetBlob(ctx, hash)
	if b.State != BlobActive {
		t.Fatalf("blob state inside grace = %s, want active", b.State)
	}
	if ok, err := r.StartBlobPurging(ctx, hash, now+2, now+2); err != nil || !ok {
		t.Fatalf("StartBlobPurging after grace = %v, err=%v; want true", ok, err)
	}
}

func TestDeleteUploadByShareID(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "kkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkk"
	if err := r.InsertBlobIfAbsent(ctx, hash, 1, "local", now); err != nil {
		t.Fatal(err)
	}
	create := func(shareID string) {
		t.Helper()
		if err := r.CreateUpload(ctx, &Upload{
			ShareID: shareID, BlobHash: hash, OriginalFilename: "d.txt", Size: 1,
			StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1",
			UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 100,
		}); err != nil {
			t.Fatal(err)
		}
	}
	create("deleteuploadrow1")
	if ok, err := r.DeleteUploadByShareID(ctx, "deleteuploadrow1"); err != nil || !ok {
		t.Fatalf("delete new upload: %v %v", ok, err)
	}
	if ok, err := r.DeleteUploadByShareID(ctx, "deleteuploadrow1"); err != nil || ok {
		t.Fatalf("second delete: %v %v", ok, err)
	}
	create("deleteuploadrow2")
	if err := r.RecordDownload(ctx, "deleteuploadrow2", now+1, 0); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.DeleteUploadByShareID(ctx, "deleteuploadrow2"); err != nil || ok {
		t.Fatalf("delete downloaded upload: %v %v", ok, err)
	}
	if _, err := r.GetUpload(ctx, "deleteuploadrow2"); err != nil {
		t.Fatalf("downloaded upload must remain: %v", err)
	}
}

func TestRecoveredPurgedBlobEligibleForAuditCleanup(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "llllllllllllllllllllllllllllllllllllllllllllllllllll"
	if err := r.InsertBlobIfAbsent(ctx, hash, 1, "local", now-100); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now-100); err != nil || !ok {
		t.Fatalf("activate: %v %v", ok, err)
	}
	shareID := "recoveronce00001"
	if err := r.CreateUpload(ctx, &Upload{
		ShareID: shareID, BlobHash: hash, OriginalFilename: "r.txt", Size: 1,
		StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1",
		UploadMethod: "put", UploadedAt: now - 100, ExpiresAt: now + 100,
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, shareID, "r.txt", now-90, "127.0.0.1", 0); err != nil || !ok {
		t.Fatalf("consume: %v %v", ok, err)
	}
	if ok, err := r.CASBlobState(ctx, hash, BlobActive, BlobPurging, now-100); err != nil || !ok {
		t.Fatalf("mark purging: %v %v", ok, err)
	}
	if _, _, err := r.RecoverStaleBlobs(ctx, now, now-10); err != nil {
		t.Fatal(err)
	}
	stats, err := r.CleanupReclaimedUploads(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Downloaded != 1 {
		t.Fatalf("cleanup stats = %+v, want downloaded=1", stats)
	}
	if _, err := r.GetUpload(ctx, shareID); err != ErrNotFound {
		t.Fatalf("upload after cleanup err=%v, want not found", err)
	}
}

func TestConsumeOnceAndDeleteConcurrent(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "hhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhh"
	if err := r.InsertBlobIfAbsent(ctx, hash, 1, "local", now); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.CASBlobState(ctx, hash, BlobCreating, BlobActive, now); err != nil || !ok {
		t.Fatalf("activate blob: %v %v", ok, err)
	}
	const shareID = "concurrentonce01"
	if err := r.CreateUpload(ctx, &Upload{
		ShareID: shareID, BlobHash: hash, OriginalFilename: "c.txt", Size: 1,
		StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1",
		UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 100,
	}); err != nil {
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
		consumeOK, consumeErr = r.ConsumeOnceUpload(ctx, shareID, "c.txt", now+1, "1.1.1.1", 0)
	}()
	go func() {
		defer wg.Done()
		<-start
		deleteOK, deleteErr = r.SoftDeleteUpload(ctx, shareID, "c.txt", now+1, "2.2.2.2")
	}()
	close(start)
	wg.Wait()
	if consumeErr != nil || deleteErr != nil {
		t.Fatalf("concurrent errors: consume=%v delete=%v", consumeErr, deleteErr)
	}
	if consumeOK == deleteOK {
		t.Fatalf("want exactly one winner: consume=%v delete=%v", consumeOK, deleteOK)
	}
	got, err := r.GetUpload(ctx, shareID)
	if err != nil || got.DeletedAt == nil || got.DeleteReason == nil {
		t.Fatalf("upload after race: %+v err=%v", got, err)
	}
	want := ReasonDownloaded
	if deleteOK {
		want = ReasonUser
	}
	if *got.DeleteReason != want {
		t.Fatalf("delete reason = %q, want %q", *got.DeleteReason, want)
	}
}

func TestUpdateCreatingBlobBackend(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hash := "iiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiiii"
	if err := r.InsertBlobIfAbsent(ctx, hash, 4, "s3", now); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateCreatingBlobBackend(ctx, hash, "local", now+1); err != nil {
		t.Fatal(err)
	}
	b, err := r.GetBlob(ctx, hash)
	if err != nil || b.StorageBackend != "local" || b.State != BlobCreating || b.UpdatedAt != now+1 {
		t.Fatalf("blob after backend update: %+v err=%v", b, err)
	}
}

func TestPresignExpiryProtectsOrphanBlob(t *testing.T) {
	ctx := context.Background()
	r := openTestRepo(t)
	now := time.Now().Unix()
	hashOnce := "jjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjj"
	hashKeep := "kkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkkk"
	for _, h := range []string{hashOnce, hashKeep} {
		if err := r.InsertBlobIfAbsent(ctx, h, 1, "local", now); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.CASBlobState(ctx, h, BlobCreating, BlobActive, now); err != nil || !ok {
			t.Fatalf("activate %s: %v %v", h, ok, err)
		}
	}
	const onceID = "presignonce00001"
	if err := r.CreateUpload(ctx, &Upload{
		ShareID: onceID, BlobHash: hashOnce, OriginalFilename: "p.txt", Size: 1,
		StorageBackend: "local", DownloadMode: ModeOnce, ClientIP: "127.0.0.1",
		UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 3600,
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.ConsumeOnceUpload(ctx, onceID, "p.txt", now, "127.0.0.1", now+600); err != nil || !ok {
		t.Fatalf("consume with presign expiry: %v %v", ok, err)
	}
	up, err := r.GetUpload(ctx, onceID)
	if err != nil || up.PresignExpiresAt == nil || *up.PresignExpiresAt != now+600 {
		t.Fatalf("once presign expiry: %+v err=%v", up, err)
	}
	orphans, err := r.ListOrphanBlobs(ctx, now+61, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range orphans {
		if b.Hash == hashOnce {
			t.Fatal("orphan listed before recorded presign expiry")
		}
	}
	if ok, err := r.StartBlobPurging(ctx, hashOnce, now+61, now); err != nil || ok {
		t.Fatalf("StartBlobPurging before presign expiry: %v %v", ok, err)
	}
	orphans, err = r.ListOrphanBlobs(ctx, now+601, now+601, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range orphans {
		if b.Hash == hashOnce {
			found = true
		}
	}
	if !found {
		t.Fatal("orphan not listed after recorded presign expiry")
	}

	const keepID = "presignkeep00001"
	if err := r.CreateUpload(ctx, &Upload{
		ShareID: keepID, BlobHash: hashKeep, OriginalFilename: "k.txt", Size: 1,
		StorageBackend: "local", DownloadMode: ModeKeep, ClientIP: "127.0.0.1",
		UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 3600,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordDownload(ctx, keepID, now+10, now+100); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordDownload(ctx, keepID, now+20, now+200); err != nil {
		t.Fatal(err)
	}
	up, err = r.GetUpload(ctx, keepID)
	if err != nil || up.PresignExpiresAt == nil || *up.PresignExpiresAt != now+200 {
		t.Fatalf("keep presign max expiry: %+v err=%v", up, err)
	}
	if ok, err := r.SoftDeleteUpload(ctx, keepID, "k.txt", now+30, "127.0.0.1"); err != nil || !ok {
		t.Fatalf("delete keep: %v %v", ok, err)
	}
	if ok, err := r.StartBlobPurging(ctx, hashKeep, now+150, now+150); err != nil || ok {
		t.Fatalf("keep blob purged before recorded presign expiry: %v %v", ok, err)
	}
	if ok, err := r.StartBlobPurging(ctx, hashKeep, now+201, now+201); err != nil || !ok {
		t.Fatalf("keep blob not purgeable after recorded presign expiry: %v %v", ok, err)
	}
}

func TestSQLiteMemoryDSN(t *testing.T) {
	for _, dsn := range []string{
		"file:memdb1?mode=memory&cache=shared",
		"file::memory:?cache=shared",
		":memory:",
	} {
		if got := SQLiteFilePath(dsn); got != ":memory:" {
			t.Fatalf("SQLiteFilePath(%q) = %q, want :memory:", dsn, got)
		}
	}
	ctx := context.Background()
	r, err := Open(ctx, "sqlite", "file:memdb1?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	defer r.Close()
	now := time.Now().Unix()
	hash := "llllllllllllllllllllllllllllllllllllllllllllllllllll"
	if err := r.InsertBlobIfAbsent(ctx, hash, 3, "local", now); err != nil {
		t.Fatal(err)
	}
	if b, err := r.GetBlob(ctx, hash); err != nil || b.Hash != hash {
		t.Fatalf("memory sqlite blob: %+v err=%v", b, err)
	}
}
