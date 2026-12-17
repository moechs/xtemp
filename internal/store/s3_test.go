package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/smithy-go"
	"github.com/moechs/xtemp/internal/xtemp"
)

type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	bucket  string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	if trimmed == f.bucket || trimmed == f.bucket+"/" {
		if r.Method == http.MethodHead || r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			return
		}
	}
	if !strings.HasPrefix(trimmed, f.bucket+"/") {
		http.Error(w, "no bucket", http.StatusNotFound)
		return
	}
	key := strings.TrimPrefix(trimmed, f.bucket+"/")
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key] = body
		w.Header().Set("ETag", `"etag"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>`))
			return
		}
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			parts := strings.Split(strings.TrimPrefix(rng, "bytes="), "-")
			start, _ := strconv.Atoi(parts[0])
			end, _ := strconv.Atoi(parts[1])
			if end >= len(data) {
				end = len(data) - 1
			}
			part := data[start : end+1]
			w.Header().Set("Content-Range", "bytes "+parts[0]+"-"+strconv.Itoa(end)+"/"+strconv.Itoa(len(data)))
			w.Header().Set("Content-Length", strconv.Itoa(len(part)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(part)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("ETag", `"etag"`)
		w.WriteHeader(http.StatusOK)
		w.Write(data)
	case http.MethodHead:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func newFakeS3Store(t *testing.T, prefix string) (*S3Store, *fakeS3) {
	t.Helper()
	fake := &fakeS3{objects: map[string][]byte{}, bucket: "test-bucket"}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	st, err := NewS3Store(S3Options{
		Endpoint: srv.URL, Region: "us-east-1", AccessKeyID: "key", SecretAccessKey: "secret",
		Bucket: "test-bucket", KeyPrefix: prefix, ForcePathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, fake
}

func TestS3StoreOperations(t *testing.T) {
	ctx := context.Background()
	st, fake := newFakeS3Store(t, "tenant")
	content := "s3 object content"
	sum := sha256.Sum256([]byte(content))
	hash := xtemp.EncodeHash(sum[:])

	if err := st.Put(ctx, hash, strings.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	if _, ok := fake.objects["tenant/blobs/"+hash]; !ok {
		t.Fatalf("object not stored under prefixed key: %+v", fake.objects)
	}
	obj, err := st.Open(ctx, hash, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(obj.Body)
	obj.Body.Close()
	if string(data) != content || obj.Size != int64(len(content)) {
		t.Fatalf("open content=%q size=%d", data, obj.Size)
	}
	ranged, err := st.Open(ctx, hash, 3, 6)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(ranged.Body)
	ranged.Body.Close()
	if string(part) != "object" {
		t.Fatalf("range content = %q", part)
	}
	if err := st.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Open(ctx, hash, 0, -1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open deleted err = %v", err)
	}
}

func TestS3PresignGet(t *testing.T) {
	ctx := context.Background()
	st, _ := newFakeS3Store(t, "")
	sum := sha256.Sum256([]byte("presign"))
	hash := xtemp.EncodeHash(sum[:])
	rawURL, err := st.PresignGet(ctx, hash, "报告 final.pdf", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(u.Path, "/test-bucket/blobs/"+hash) {
		t.Fatalf("presign path = %q", u.Path)
	}
	q := u.Query()
	if q.Get("X-Amz-Expires") != "600" {
		t.Fatalf("X-Amz-Expires = %q", q.Get("X-Amz-Expires"))
	}
	if q.Get("response-content-type") != "application/octet-stream" {
		t.Fatalf("response-content-type = %q", q.Get("response-content-type"))
	}
	if disp := q.Get("response-content-disposition"); !strings.HasPrefix(disp, "attachment;") {
		t.Fatalf("response-content-disposition = %q", disp)
	}
	if q.Get("X-Amz-Signature") == "" {
		t.Fatal("missing signature")
	}
	if _, err := st.PresignGet(ctx, "bad", "a.txt", time.Minute); err == nil {
		t.Fatal("expected invalid hash error")
	}
}

func TestIsS3NotFound(t *testing.T) {
	if !isS3NotFound(&smithy.GenericAPIError{Code: "NoSuchKey", Message: "missing"}) {
		t.Fatal("NoSuchKey should map to not found")
	}
	if isS3NotFound(&smithy.GenericAPIError{Code: "AccessDenied", Message: "denied"}) {
		t.Fatal("AccessDenied must not map to not found")
	}
}
