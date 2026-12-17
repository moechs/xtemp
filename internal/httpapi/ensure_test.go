package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moechs/xtemp/internal/cleanup"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
	"github.com/moechs/xtemp/internal/xtemp"
)

func writeTempUpload(t *testing.T, dir string, content []byte) (string, string) {
	t.Helper()
	f, err := os.CreateTemp(dir, "ensure-*")
	if err != nil {
		t.Fatal(err)
	}
	name := f.Name()
	if _, err := f.Write(content); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	return name, xtemp.EncodeHash(sum[:])
}

func TestEnsureBlobStates(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	ctx := context.Background()
	now := time.Now().Unix()
	backend := env.cfg.StorageType

	contentActive := []byte("active-content")
	tmpActive, hashActive := writeTempUpload(t, env.cfg.TmpPath, contentActive)
	defer os.Remove(tmpActive)
	if err := env.repo.InsertBlobIfAbsent(ctx, hashActive, int64(len(contentActive)), backend, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hashActive, repo.BlobCreating, repo.BlobActive, now); err != nil || !ok {
		t.Fatalf("activate: %v %v", ok, err)
	}
	if _, err := env.srv.ensureBlob(ctx, hashActive, int64(len(contentActive)), tmpActive, backend); err != nil {
		t.Fatal(err)
	}

	contentCreating := []byte("creating-content")
	tmpCreating, hashCreating := writeTempUpload(t, env.cfg.TmpPath, contentCreating)
	defer os.Remove(tmpCreating)
	if err := env.repo.InsertBlobIfAbsent(ctx, hashCreating, int64(len(contentCreating)), "s3", now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.srv.ensureBlob(ctx, hashCreating, int64(len(contentCreating)), tmpCreating, backend); err != nil {
		t.Fatal(err)
	}
	b, err := env.repo.GetBlob(ctx, hashCreating)
	if err != nil || b.State != repo.BlobActive || b.StorageBackend != backend {
		t.Fatalf("creating blob after ensure: %+v err=%v", b, err)
	}

	contentPurged := []byte("purged-content")
	tmpPurged, hashPurged := writeTempUpload(t, env.cfg.TmpPath, contentPurged)
	defer os.Remove(tmpPurged)
	if err := env.repo.InsertBlobIfAbsent(ctx, hashPurged, int64(len(contentPurged)), backend, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hashPurged, repo.BlobCreating, repo.BlobPurged, now); err != nil || !ok {
		t.Fatalf("purge: %v %v", ok, err)
	}
	if _, err := env.srv.ensureBlob(ctx, hashPurged, int64(len(contentPurged)), tmpPurged, backend); err != nil {
		t.Fatal(err)
	}
	b, err = env.repo.GetBlob(ctx, hashPurged)
	if err != nil || b.State != repo.BlobActive || b.PurgedAt != nil {
		t.Fatalf("republished blob: %+v err=%v", b, err)
	}
	if _, err := env.store.Open(ctx, hashPurged, 0, -1); err != nil {
		t.Fatalf("republished object missing: %v", err)
	}

	contentPurging := []byte("purging-content")
	tmpPurging, hashPurging := writeTempUpload(t, env.cfg.TmpPath, contentPurging)
	defer os.Remove(tmpPurging)
	if err := env.repo.InsertBlobIfAbsent(ctx, hashPurging, int64(len(contentPurging)), backend, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hashPurging, repo.BlobCreating, repo.BlobActive, now); err != nil || !ok {
		t.Fatalf("activate purging: %v %v", ok, err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hashPurging, repo.BlobActive, repo.BlobPurging, now); err != nil || !ok {
		t.Fatalf("purging: %v %v", ok, err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if _, err := env.srv.ensureBlob(waitCtx, hashPurging, int64(len(contentPurging)), tmpPurging, backend); err == nil {
		t.Fatal("expected timeout waiting for purging blob")
	}

	contentMismatch := []byte("mismatch-content")
	tmpMismatch, hashMismatch := writeTempUpload(t, env.cfg.TmpPath, contentMismatch)
	defer os.Remove(tmpMismatch)
	if err := env.repo.InsertBlobIfAbsent(ctx, hashMismatch, int64(len(contentMismatch)), "s3", now); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hashMismatch, repo.BlobCreating, repo.BlobActive, now); err != nil || !ok {
		t.Fatalf("activate mismatch: %v %v", ok, err)
	}
	if _, err := env.srv.ensureBlob(ctx, hashMismatch, int64(len(contentMismatch)), tmpMismatch, backend); err == nil || !strings.Contains(err.Error(), "stored in backend") {
		t.Fatalf("backend mismatch err=%v", err)
	}

	contentRollback := []byte("rollback-content")
	_, hashRollback := writeTempUpload(t, env.cfg.TmpPath, contentRollback)
	if err := env.repo.InsertBlobIfAbsent(ctx, hashRollback, int64(len(contentRollback)), backend, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hashRollback, repo.BlobCreating, repo.BlobPurged, now); err != nil || !ok {
		t.Fatalf("purge rollback blob: %v %v", ok, err)
	}
	missing := filepath.Join(env.cfg.TmpPath, "missing-temp")
	if _, err := env.srv.ensureBlob(ctx, hashRollback, int64(len(contentRollback)), missing, backend); err == nil {
		t.Fatal("expected missing temp file error")
	}
	b, err = env.repo.GetBlob(ctx, hashRollback)
	if err != nil || b.State != repo.BlobPurged || b.PurgedAt == nil {
		t.Fatalf("rolled back blob: %+v err=%v", b, err)
	}
}

type blockingDeleteStore struct {
	store.Store
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockingDeleteStore) Delete(ctx context.Context, hash string) error {
	s.once.Do(func() { close(s.started) })
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.Store.Delete(ctx, hash)
}

func TestCleanerUploadInterleaving(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	ctx := context.Background()
	content := []byte("interleave-content")
	sum := sha256.Sum256(content)
	hash := xtemp.EncodeHash(sum[:])
	now := time.Now().Unix()
	if err := env.repo.InsertBlobIfAbsent(ctx, hash, int64(len(content)), "local", now); err != nil {
		t.Fatal(err)
	}
	if ok, err := env.repo.CASBlobState(ctx, hash, repo.BlobCreating, repo.BlobActive, now); err != nil || !ok {
		t.Fatalf("activate: %v %v", ok, err)
	}
	if err := env.store.Put(ctx, hash, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}

	wrapped := &blockingDeleteStore{Store: env.store, started: make(chan struct{}), release: make(chan struct{})}
	env.srv.store = wrapped
	cleaner := cleanup.New(env.repo, wrapped, env.cfg, env.log)
	cleanDone := make(chan error, 1)
	go func() {
		_, err := cleaner.RunOnce(ctx)
		cleanDone <- err
	}()
	select {
	case <-wrapped.started:
	case <-time.After(2 * time.Second):
		t.Fatal("cleaner did not start deleting orphan blob")
	}

	type result struct {
		status int
		err    error
		body   string
	}
	resCh := make(chan result, 1)
	go func() {
		req, err := http.NewRequest(http.MethodPut, env.http.URL+"/upload/interleave.txt", bytes.NewReader(content))
		if err != nil {
			resCh <- result{err: err}
			return
		}
		req.Header.Set("Accept", "application/json")
		resp, err := env.http.Client().Do(req)
		if err != nil {
			resCh <- result{err: err}
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		resCh <- result{status: resp.StatusCode, body: string(body)}
	}()
	time.Sleep(150 * time.Millisecond)
	close(wrapped.release)
	select {
	case res := <-resCh:
		if res.err != nil || res.status != http.StatusCreated {
			t.Fatalf("upload during cleanup status=%d body=%s err=%v", res.status, res.body, res.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not finish after cleaner released")
	}
	if err := <-cleanDone; err != nil {
		t.Fatalf("cleaner RunOnce: %v", err)
	}
	b, err := env.repo.GetBlob(ctx, hash)
	if err != nil || b.State != repo.BlobActive {
		t.Fatalf("blob after interleaving: %+v err=%v", b, err)
	}
	obj, err := env.store.Open(ctx, hash, 0, -1)
	if err != nil {
		t.Fatalf("republished object missing: %v", err)
	}
	data, _ := io.ReadAll(obj.Body)
	obj.Body.Close()
	if !bytes.Equal(data, content) {
		t.Fatalf("republished content = %q", data)
	}
}
