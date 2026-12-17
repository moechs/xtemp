// Package store abstracts physical blob storage. Blobs are addressed solely by
// their content hash; metadata lives in the database.
package store

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	ErrNotFound    = errors.New("object not found")
	ErrUnsupported = errors.New("operation not supported")
)

// Object is an opened blob or byte range. Close must be called by the caller.
type Object struct {
	Body    io.ReadCloser
	Size    int64
	ETag    string
	ModTime time.Time
}

// Store is the storage backend contract implemented by local and S3 stores.
// Hash values must be validated by implementations before being used in keys.
type Store interface {
	// Put stores content under hash. Implementations are idempotent: writing
	// identical content for an existing hash succeeds.
	Put(ctx context.Context, hash string, r io.Reader, size int64) error
	// Open returns the object or a byte range. offset=0, length=-1 means full.
	Open(ctx context.Context, hash string, offset, length int64) (*Object, error)
	// Delete removes the physical object; deleting a missing object succeeds.
	Delete(ctx context.Context, hash string) error
	// PresignGet returns a short-lived direct URL for the object with download
	// headers for filename. Local storage returns ErrUnsupported.
	PresignGet(ctx context.Context, hash, filename string, ttl time.Duration) (string, error)
	// Health checks backend availability.
	Health(ctx context.Context) error
}
