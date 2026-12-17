package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moechs/xtemp/internal/xtemp"
)

const (
	dirPerm  os.FileMode = 0o750
	filePerm os.FileMode = 0o640
)

// LocalStore stores blobs on the local filesystem under <base>/blobs/<xx>/<hash>.
// Cross-device publish staging stays under <base>/blobs/.staging so it shares
// the blob filesystem and can be cleaned independently.
type LocalStore struct {
	baseDir    string
	tmpDir     string
	stagingDir string
}

func NewLocalStore(baseDir, tmpDir string) (*LocalStore, error) {
	baseDir = filepath.Clean(baseDir)
	tmpDir = filepath.Clean(tmpDir)
	if err := os.MkdirAll(filepath.Join(baseDir, "blobs"), dirPerm); err != nil {
		return nil, fmt.Errorf("create storage directory: %w", err)
	}
	if err := os.MkdirAll(tmpDir, dirPerm); err != nil {
		return nil, fmt.Errorf("create temp directory: %w", err)
	}
	stagingDir := filepath.Join(baseDir, "blobs", ".staging")
	if err := os.MkdirAll(stagingDir, dirPerm); err != nil {
		return nil, fmt.Errorf("create staging directory: %w", err)
	}
	return &LocalStore{baseDir: baseDir, tmpDir: tmpDir, stagingDir: stagingDir}, nil
}

func (s *LocalStore) blobPath(hash string) (string, error) {
	if !xtemp.ValidateHash(hash) {
		return "", fmt.Errorf("invalid content hash")
	}
	return filepath.Join(s.baseDir, "blobs", hash[:2], hash), nil
}

func (s *LocalStore) Put(ctx context.Context, hash string, r io.Reader, size int64) error {
	dst, err := s.blobPath(hash)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
		return fmt.Errorf("create blob directory: %w", err)
	}
	tmp, err := os.CreateTemp(s.tmpDir, "blob-*")
	if err != nil {
		return fmt.Errorf("create staging file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	buf := make([]byte, 32*1024)
	n, err := io.CopyBuffer(tmp, &ctxReader{ctx: ctx, r: r}, buf)
	if err != nil {
		return fmt.Errorf("write blob: %w", err)
	}
	if size >= 0 && n != size {
		return fmt.Errorf("blob size mismatch: wrote %d bytes, expected %d", n, size)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync blob: %w", err)
	}
	if err := tmp.Chmod(filePerm); err != nil {
		return fmt.Errorf("chmod blob: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close blob: %w", err)
	}
	if err := os.Rename(tmpName, dst); err == nil {
		committed = true
		return nil
	} else if !isCrossDeviceError(err) {
		return fmt.Errorf("publish blob: %w", err)
	} else if copyErr := copyBlobAtomic(tmpName, dst, s.stagingDir); copyErr != nil {
		return fmt.Errorf("publish blob: %v (cross-device copy failed: %w)", err, copyErr)
	}
	committed = true
	_ = os.Remove(tmpName)
	return nil
}

// copyBlobAtomic stages a copy in the blob-side staging directory and renames
// it into place. It is used only when the upload temp directory is on a
// different filesystem from the final blob.
func copyBlobAtomic(srcPath, dstPath, stagingDir string) error {
	if err := os.MkdirAll(stagingDir, dirPerm); err != nil {
		return err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	staged, err := os.CreateTemp(stagingDir, "blob-publish-*")
	if err != nil {
		return err
	}
	stagedName := staged.Name()
	committed := false
	defer func() {
		if !committed {
			staged.Close()
			os.Remove(stagedName)
		}
	}()
	buf := make([]byte, 32*1024)
	if _, err := io.CopyBuffer(staged, src, buf); err != nil {
		return err
	}
	if err := staged.Sync(); err != nil {
		return err
	}
	if err := staged.Chmod(filePerm); err != nil {
		return err
	}
	if err := staged.Close(); err != nil {
		return err
	}
	if err := os.Rename(stagedName, dstPath); err != nil {
		return err
	}
	committed = true
	return nil
}

func (s *LocalStore) Open(ctx context.Context, hash string, offset, length int64) (*Object, error) {
	path, err := s.blobPath(hash)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	size := info.Size()
	if offset < 0 {
		offset = 0
	}
	if length < 0 {
		length = size - offset
	}
	if offset > size || length < 0 || offset+length > size {
		f.Close()
		return nil, fmt.Errorf("invalid byte range")
	}
	var reader io.Reader
	if offset == 0 && length == size {
		reader = f
	} else {
		reader = io.NewSectionReader(f, offset, length)
	}
	return &Object{
		Body:    &combinedCloser{Reader: reader, Closer: f},
		Size:    size,
		ETag:    `"` + hash + `"`,
		ModTime: info.ModTime(),
	}, nil
}

func (s *LocalStore) Delete(ctx context.Context, hash string) error {
	path, err := s.blobPath(hash)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (s *LocalStore) PresignGet(ctx context.Context, hash, filename string, ttl time.Duration) (string, error) {
	return "", ErrUnsupported
}

func (s *LocalStore) Health(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, dir := range []string{filepath.Join(s.baseDir, "blobs"), s.stagingDir, s.tmpDir} {
		info, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("storage directory %s: %w", dir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("storage path %s is not a directory", dir)
		}
	}
	return nil
}

// CleanupStaging removes stale cross-device publish staging files. Only
// regular files with the blob- prefix inside the dedicated staging directory
// are eligible for removal.
func (s *LocalStore) CleanupStaging(olderThan time.Time) (int, error) {
	entries, err := os.ReadDir(s.stagingDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	removed := 0
	var firstErr error
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "blob-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(olderThan) {
			continue
		}
		if err := os.Remove(filepath.Join(s.stagingDir, name)); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

type combinedCloser struct {
	io.Reader
	io.Closer
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
