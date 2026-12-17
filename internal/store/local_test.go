package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moechs/xtemp/internal/xtemp"
)

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return xtemp.EncodeHash(sum[:])
}

func TestLocalStorePutOpenDelete(t *testing.T) {
	base := t.TempDir()
	tmp := filepath.Join(base, ".tmp")
	st, err := NewLocalStore(base, tmp)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	content := "hello temporary world"
	hash := hashOf(content)

	if err := st.Put(ctx, hash, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	// Idempotent overwrite of identical content.
	if err := st.Put(ctx, hash, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	// Size mismatch must fail and not publish.
	other := hashOf("other")
	if err := st.Put(ctx, other, strings.NewReader("abcd"), 10); err == nil {
		t.Fatal("expected size mismatch error")
	}
	if _, err := os.Stat(filepath.Join(base, "blobs", other[:2], other)); !os.IsNotExist(err) {
		t.Fatal("failed put should not publish blob")
	}

	obj, err := st.Open(ctx, hash, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(obj.Body)
	obj.Body.Close()
	if err != nil || string(data) != content {
		t.Fatalf("read = %q, err=%v", data, err)
	}
	if obj.Size != int64(len(content)) || obj.ETag != `"`+hash+`"` {
		t.Fatalf("unexpected object metadata: %+v", obj)
	}

	ranged, err := st.Open(ctx, hash, 6, 9)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(ranged.Body)
	ranged.Body.Close()
	if string(part) != "temporary" {
		t.Fatalf("range read = %q", part)
	}

	if _, err := st.PresignGet(ctx, hash, "a.txt", time.Minute); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("presign err = %v", err)
	}
	if err := st.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, hash); err != nil {
		t.Fatalf("idempotent delete failed: %v", err)
	}
	if _, err := st.Open(ctx, hash, 0, -1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open deleted err = %v", err)
	}
	if _, err := st.Open(ctx, "bad", 0, -1); err == nil {
		t.Fatal("expected invalid hash error")
	}
	var b bytes.Buffer
	obj, err = st.Open(ctx, other, 0, -1)
	if err == nil {
		obj.Body.Close()
		t.Fatal("expected not found")
	}
	_ = b
}

func TestCopyBlobAtomicFallback(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.tmp")
	content := []byte("cross-device fallback content")
	if err := os.WriteFile(src, content, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out", "blob")
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(dir, "blobs", ".staging")
	if err := copyBlobAtomic(src, dst, staging); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("copied = %q err=%v", got, err)
	}
	if info, _ := os.Stat(dst); info.Mode().Perm() != filePerm {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging directory not empty after publish: entries=%v err=%v", entries, err)
	}
	entries, err = os.ReadDir(filepath.Dir(dst))
	if err != nil || len(entries) != 1 || entries[0].Name() != "blob" {
		t.Fatalf("destination directory has unexpected entries: %v err=%v", entries, err)
	}
}

func TestLocalStoreCleanupStaging(t *testing.T) {
	base := t.TempDir()
	st, err := NewLocalStore(base, filepath.Join(base, ".tmp"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	stale := filepath.Join(st.stagingDir, "blob-publish-stale")
	fresh := filepath.Join(st.stagingDir, "blob-publish-fresh")
	unrelated := filepath.Join(st.stagingDir, "keep.txt")
	for _, path := range []string{stale, fresh, unrelated} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := now.Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(unrelated, old, old); err != nil {
		t.Fatal(err)
	}
	staleLink := filepath.Join(st.stagingDir, "blob-publish-link")
	if err := os.Symlink(unrelated, staleLink); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	removed, err := st.CleanupStaging(now.Add(-time.Hour))
	if err != nil || removed != 1 {
		t.Fatalf("CleanupStaging removed=%d err=%v", removed, err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale staging file was not removed")
	}
	for _, path := range []string{fresh, unrelated} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unexpected removal of %s: %v", path, err)
		}
	}
	if _, err := os.Lstat(staleLink); err != nil {
		t.Fatalf("staging symlink was removed: %v", err)
	}
}
