package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
)

type testEnv struct {
	cfg   *config.Config
	repo  *repo.Repo
	srv   *Server
	http  *httptest.Server
	store store.Store
	log   *slog.Logger
}

func newTestEnv(t *testing.T, overrides map[string]string, useLocal bool) *testEnv {
	t.Helper()
	base := t.TempDir()
	env := map[string]string{
		"XTEMP_STORAGE_PATH": base,
		"XTEMP_TMP_PATH":     filepath.Join(base, ".tmp"),
		"XTEMP_DB_PATH":      filepath.Join(base, "xtemp.db"),
	}
	for k, v := range overrides {
		env[k] = v
	}
	cfg, err := config.LoadFrom(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if useLocal {
		cfg.StorageType = config.StorageLocal
	}
	r, err := repo.Open(context.Background(), cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	var st store.Store
	if cfg.StorageType == config.StorageLocal {
		st, err = store.NewLocalStore(cfg.StoragePath, cfg.TmpPath)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		st, err = store.NewS3Store(store.S3Options{
			Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, AccessKeyID: cfg.S3AccessKeyID,
			SecretAccessKey: cfg.S3SecretAccessKey, Bucket: cfg.S3BucketName,
			KeyPrefix: cfg.S3KeyPrefix, ForcePathStyle: cfg.S3ForcePathStyle,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(cfg, r, st, logger)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return &testEnv{cfg: cfg, repo: r, srv: srv, http: ts, store: st, log: logger}
}

func multipartRequest(t *testing.T, target, field, filename, contentType string, content []byte) (*http.Request, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	part, err := mw.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, target, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req, mw.FormDataContentType()
}

func readBody(t *testing.T, resp *http.Response) (int, map[string]any, string) {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	_ = json.Unmarshal(body, &decoded)
	return resp.StatusCode, decoded, string(body)
}

func TestHealthStaticAndPublicConfig(t *testing.T) {
	env := newTestEnv(t, map[string]string{"XTEMP_RETENTION_SECONDS": "3600"}, true)
	client := env.http.Client()

	resp, err := client.Get(env.http.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("GET / status = %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "script-src 'self'") ||
		strings.Contains(resp.Header.Get("Content-Security-Policy"), "unsafe-inline") {
		t.Fatalf("unexpected CSP: %q", resp.Header.Get("Content-Security-Policy"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %v", resp.Header)
	}
	resp.Body.Close()

	resp, err = client.Get(env.http.URL + "/static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("static app.js status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	resp.Body.Close()

	resp, _ = client.Get(env.http.URL + "/favicon.ico")
	if resp.StatusCode != 204 {
		t.Fatalf("favicon status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	for _, path := range []string{"/healthz", "/readyz"} {
		resp, err := client.Get(env.http.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		status, decoded, raw := readBody(t, resp)
		if status != 200 || decoded["status"] == "" || decoded["code"] != float64(0) || decoded["message"] == "" {
			t.Fatalf("%s -> %d %s", path, status, raw)
		}
	}

	resp, _ = client.Get(env.http.URL + "/config/max_upload_size")
	status, decoded, _ := readBody(t, resp)
	if status != 200 || decoded["max_upload_size"].(float64) != float64(50<<20) || decoded["code"] != float64(0) || decoded["message"] == nil {
		t.Fatalf("max_upload_size response: %d %v", status, decoded)
	}

	resp, _ = client.Get(env.http.URL + "/config/retention_policy")
	status, decoded, _ = readBody(t, resp)
	if status != 200 || decoded["retention_seconds"].(float64) != 3600 || decoded["auto_cleanup"] != true ||
		decoded["proxy_download"] != true || decoded["presign_expiry_seconds"].(float64) != 600 ||
		decoded["upload_max_duration_seconds"].(float64) != 3600 {
		t.Fatalf("retention policy response: %d %v", status, decoded)
	}
	resp, _ = client.Get(env.http.URL + "/config/settings")
	if resp.StatusCode != 404 {
		t.Fatalf("admin API must be disabled without password, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = client.Get(env.http.URL + "/not-found")
	if resp.StatusCode != 404 {
		t.Fatalf("unknown path status = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestOnceUploadFlowAndAudit(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	content := []byte("temporary hello once")
	req, _ := multipartRequest(t, env.http.URL+"/", "file", "hello.txt", "text/html", content)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 test")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != 201 {
		t.Fatalf("upload status=%d body=%s", status, raw)
	}
	if decoded["download_mode"] != "once" || decoded["filepath"] != "hello.txt" || decoded["url"] == "" || decoded["notice"] == "" {
		t.Fatalf("unexpected once response: %v", decoded)
	}
	if _, ok := decoded["delete_url"]; ok {
		t.Fatalf("once response must not advertise delete_url: %v", decoded)
	}
	shareID := decoded["id"].(string)
	if !strings.HasPrefix(decoded["url"].(string), env.http.URL+"/"+shareID+"/") {
		t.Fatalf("url = %v", decoded["url"])
	}

	up, err := env.repo.GetUpload(context.Background(), shareID)
	if err != nil {
		t.Fatal(err)
	}
	if up.DownloadMode != repo.ModeOnce || up.ClientIP != "127.0.0.1" || up.UploadMethod != "post" ||
		up.Size != int64(len(content)) || up.ExpiresAt-up.UploadedAt != env.cfg.Runtime().RetentionSeconds() {
		t.Fatalf("audit fields: %+v", up)
	}
	if up.DeleteReason != nil || up.DownloadCount != 0 {
		t.Fatalf("fresh upload audit: %+v", up)
	}

	// HEAD does not consume the one-time link.
	headReq, _ := http.NewRequest(http.MethodHead, decoded["url"].(string), nil)
	headResp, err := client.Do(headReq)
	if err != nil {
		t.Fatal(err)
	}
	headResp.Body.Close()
	if headResp.StatusCode != 200 || headResp.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.Contains(headResp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("HEAD status=%d headers=%v", headResp.StatusCode, headResp.Header)
	}
	up, _ = env.repo.GetUpload(context.Background(), shareID)
	if up.DeletedAt != nil {
		t.Fatal("HEAD must not consume once upload")
	}

	// Concurrent GETs: exactly one succeeds.
	results := make(chan int, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := client.Get(decoded["url"].(string))
			if err != nil {
				results <- 0
				return
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			results <- resp.StatusCode
		}()
	}
	wg.Wait()
	close(results)
	okCount, notFoundCount := 0, 0
	for code := range results {
		switch code {
		case 200:
			okCount++
		case 404:
			notFoundCount++
		}
	}
	if okCount != 1 || notFoundCount != 1 {
		t.Fatalf("concurrent once GET results ok=%d notfound=%d", okCount, notFoundCount)
	}
	up, _ = env.repo.GetUpload(context.Background(), shareID)
	if up.DeleteReason == nil || *up.DeleteReason != repo.ReasonDownloaded || up.DownloadCount != 1 || up.DeleteClientIP == nil {
		t.Fatalf("consume audit fields: %+v", up)
	}
	resp, _ = client.Get(decoded["url"].(string))
	if resp.StatusCode != 404 {
		t.Fatalf("consumed once link status=%d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestOnceUploadBodyMatchesContent(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	content := []byte("body-bytes-123")
	req, _ := multipartRequest(t, env.http.URL+"/", "file", "body.txt", "", content)
	req.Header.Set("Accept", "application/json")
	resp, _ := client.Do(req)
	_, decoded, raw := readBody(t, resp)
	if resp.StatusCode != 201 {
		t.Fatalf("upload failed: %s", raw)
	}
	resp, err := client.Get(decoded["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(data, content) {
		t.Fatalf("download mismatch status=%d data=%q", resp.StatusCode, data)
	}
	if resp.Header.Get("Content-Type") != "application/octet-stream" || !strings.Contains(resp.Header.Get("Content-Disposition"), "body.txt") {
		t.Fatalf("download headers: %v", resp.Header)
	}
}

func TestCurlTextResponses(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()

	putOnce := func(target string, body string, ua string, extra map[string]string) (*http.Response, string) {
		req, err := http.NewRequest(http.MethodPut, target, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("User-Agent", ua)
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp, string(data)
	}

	resp, body := putOnce(env.http.URL+"/note.txt", "curl once content", "curl/8.4.0", nil)
	if resp.StatusCode != 201 || !strings.HasPrefix(body, "\n") || !strings.HasSuffix(body, "\n\n") ||
		!strings.Contains(body, "✔ Success - uploaded note.txt (17 B)") ||
		!strings.Contains(body, "Expires after 1 download or on ") ||
		!strings.Contains(body, "whichever comes first") ||
		!strings.Contains(body, "Download (run one):\n  wget '"+env.http.URL+"/") ||
		!strings.Contains(body, "curl -fLO --no-clobber '"+env.http.URL+"/") ||
		!strings.Contains(body, "QR Code:\n  "+env.http.URL+"/qr/") {
		t.Fatalf("once text response status=%d body=%s", resp.StatusCode, body)
	}
	for _, path := range []string{"/upload/uploaded.txt", "/keep/kept.txt"} {
		resp, body := putOnce(env.http.URL+path, "keep-content-"+path, "curl/8.4.0", nil)
		if resp.StatusCode != 201 {
			t.Fatalf("%s status=%d body=%s", path, resp.StatusCode, body)
		}
		if !strings.HasPrefix(body, "\n") || !strings.HasSuffix(body, "\n\n") ||
			!strings.Contains(body, "Download:\n  wget '"+env.http.URL+"/") ||
			!strings.Contains(body, "curl -fLO --no-clobber '"+env.http.URL+"/") ||
			!strings.Contains(body, "Delete:\n  curl -f -X DELETE '"+env.http.URL+"/") ||
			!strings.Contains(body, "QR Code:\n  "+env.http.URL+"/qr/") {
			t.Fatalf("%s missing fields in body=%s", path, body)
		}
		line := ""
		for _, l := range strings.Split(body, "\n") {
			if strings.HasPrefix(l, "  Expires on ") {
				line = strings.TrimPrefix(l, "  Expires on ")
			}
		}
		if _, err := time.Parse("2006-01-02 15:04 -07:00", line); err != nil {
			t.Fatalf("expires_at is not human-readable with timezone: %q (%v)", line, err)
		}
	}

	resp, body = putOnce(env.http.URL+"/keep", "no-name", "curl/8.4.0", nil)
	if resp.StatusCode != 400 || !strings.Contains(body, "reserved") {
		t.Fatalf("PUT /keep status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = putOnce(env.http.URL+"/upload", "no-name", "curl/8.4.0", nil)
	if resp.StatusCode != 400 || !strings.Contains(body, "reserved") {
		t.Fatalf("PUT /upload status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = putOnce(env.http.URL+"/a/b.txt", "nested", "curl/8.4.0", nil)
	if resp.StatusCode != 400 {
		t.Fatalf("nested put status=%d body=%s", resp.StatusCode, body)
	}

	// Explicit Accept: application/json must override the curl user-agent fallback.
	resp, body = putOnce(env.http.URL+"/json-curl.txt", "json-curl", "curl/8.4.0", map[string]string{"Accept": "application/json"})
	if resp.StatusCode != 201 {
		t.Fatalf("json curl status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") || !strings.Contains(body, `"download_mode":"once"`) ||
		!strings.Contains(body, `"qr_url":`) || !strings.Contains(body, `"code":0`) || !strings.Contains(body, `"message":"File uploaded successfully"`) {
		t.Fatalf("curl with Accept json got content-type=%q body=%s", resp.Header.Get("Content-Type"), body)
	}
}

func TestKeepFlowRangeDeleteAndTimezone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	origLocal := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = origLocal })

	env := newTestEnv(t, map[string]string{"XTEMP_RETENTION_SECONDS": "7200"}, true)
	fixedNow := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	env.srv.SetNow(func() time.Time { return fixedNow })
	client := env.http.Client()

	content := "0123456789abcdef"
	req, _ := multipartRequest(t, env.http.URL+"/keep", "file", "data.bin", "text/html", []byte(content))
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != 201 {
		t.Fatalf("keep upload failed: %d %s", status, raw)
	}
	deleteURL, ok := decoded["delete_url"].(string)
	if decoded["download_mode"] != "keep" || !ok ||
		decoded["delete_command"] != "curl -f -X DELETE "+shellQuote(deleteURL) {
		t.Fatalf("keep response: %v", decoded)
	}
	expiresAt := decoded["expires_at"].(string)
	if !strings.HasSuffix(expiresAt, "+08:00") {
		t.Fatalf("expires_at must include local timezone, got %q", expiresAt)
	}
	if expiresAt != "2026-12-16T12:00:00+08:00" {
		t.Fatalf("expires_at = %q", expiresAt)
	}
	shareURL := decoded["url"].(string)

	// Repeated downloads are allowed in keep mode and increment audit counters.
	for i := 0; i < 2; i++ {
		resp, err := client.Get(shareURL)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || string(data) != content {
			t.Fatalf("keep GET %d status=%d data=%q", i, resp.StatusCode, data)
		}
		if resp.Header.Get("Content-Type") != "application/octet-stream" ||
			!strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
			t.Fatalf("keep headers: %v", resp.Header)
		}
	}
	up, _ := env.repo.GetUpload(context.Background(), decoded["id"].(string))
	if up.DownloadCount != 2 || up.LastDownloadAt == nil || up.DeletedAt != nil {
		t.Fatalf("keep audit after downloads: %+v", up)
	}

	// Range request.
	rangeReq, _ := http.NewRequest(http.MethodGet, shareURL, nil)
	rangeReq.Header.Set("Range", "bytes=2-5")
	resp, err = client.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || string(data) != "2345" || resp.Header.Get("Content-Range") != "bytes 2-5/16" {
		t.Fatalf("range status=%d data=%q cr=%q", resp.StatusCode, data, resp.Header.Get("Content-Range"))
	}

	// Unsatisfiable range.
	badRange, _ := http.NewRequest(http.MethodGet, shareURL, nil)
	badRange.Header.Set("Range", "bytes=100-200")
	resp, _ = client.Do(badRange)
	resp.Body.Close()
	if resp.StatusCode != 416 {
		t.Fatalf("unsatisfiable range status=%d", resp.StatusCode)
	}

	// Conditional GET.
	condReq, _ := http.NewRequest(http.MethodGet, shareURL, nil)
	condReq.Header.Set("If-None-Match", `"`+up.BlobHash+`"`)
	resp, _ = client.Do(condReq)
	resp.Body.Close()
	if resp.StatusCode != 304 {
		t.Fatalf("conditional GET status=%d", resp.StatusCode)
	}
	// Counted downloads: 2 full GETs + 1 successful range GET; the 416 and 304
	// responses must not increment the audit counter.
	up, _ = env.repo.GetUpload(context.Background(), decoded["id"].(string))
	if up.DownloadCount != 3 {
		t.Fatalf("download_count after 304 = %d, want 3", up.DownloadCount)
	}

	// HEAD.
	headReq, _ := http.NewRequest(http.MethodHead, shareURL, nil)
	resp, _ = client.Do(headReq)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Length") != "16" {
		t.Fatalf("HEAD status=%d cl=%q", resp.StatusCode, resp.Header.Get("Content-Length"))
	}

	// Delete is logical and requires exact filename.
	delReq, _ := http.NewRequest(http.MethodDelete, shareURL, nil)
	delReq.Header.Set("X-Forwarded-For", "198.51.100.4")
	resp, _ = client.Do(delReq)
	status, decoded, raw = readBody(t, resp)
	if status != 200 || decoded["code"] != float64(0) || !strings.Contains(fmt.Sprint(decoded["message"]), "data.bin") {
		t.Fatalf("delete failed: %d %s", status, raw)
	}
	up, _ = env.repo.GetUpload(context.Background(), up.ShareID)
	if up.DeleteReason == nil || *up.DeleteReason != repo.ReasonUser || up.DeleteClientIP == nil {
		t.Fatalf("delete audit: %+v", up)
	}
	// Download after delete is 404 and repeat delete is 404.
	resp, _ = client.Get(shareURL)
	if resp.StatusCode != 404 {
		t.Fatalf("GET after delete = %d", resp.StatusCode)
	}
	resp.Body.Close()
	delReq2, _ := http.NewRequest(http.MethodDelete, shareURL, nil)
	resp, _ = client.Do(delReq2)
	if resp.StatusCode != 404 {
		t.Fatalf("repeat delete = %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestDedupeSharesShareBlobAndIndependentDelete(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	content := []byte("same-content-dedupe")

	upload := func(filename string) map[string]any {
		req, _ := multipartRequest(t, env.http.URL+"/upload", "file", filename, "application/json", content)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		status, decoded, raw := readBody(t, resp)
		if status != 201 {
			t.Fatalf("upload %s failed: %d %s", filename, status, raw)
		}
		return decoded
	}
	first := upload("first.txt")
	second := upload("second.html")
	if first["id"] == second["id"] {
		t.Fatal("different uploads must get distinct share IDs")
	}
	up1, _ := env.repo.GetUpload(context.Background(), first["id"].(string))
	up2, _ := env.repo.GetUpload(context.Background(), second["id"].(string))
	if up1.BlobHash != up2.BlobHash {
		t.Fatalf("same content must share blob hash: %s %s", up1.BlobHash, up2.BlobHash)
	}
	// Only one physical blob file exists.
	blobPath := filepath.Join(env.cfg.StoragePath, "blobs", up1.BlobHash[:2], up1.BlobHash)
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("blob file missing: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(blobPath))
	if len(entries) != 1 {
		t.Fatalf("expected one physical blob, found %d", len(entries))
	}

	// Both filenames work and force octet-stream download.
	for _, u := range []map[string]any{first, second} {
		resp, err := client.Get(u["url"].(string))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !bytes.Equal(data, content) {
			t.Fatalf("download %v failed: %d %q", u["filepath"], resp.StatusCode, data)
		}
		if resp.Header.Get("Content-Type") != "application/octet-stream" {
			t.Fatalf("content type must always be octet-stream, got %q", resp.Header.Get("Content-Type"))
		}
	}

	// Delete first share; second remains available.
	delReq, _ := http.NewRequest(http.MethodDelete, first["url"].(string), nil)
	resp, _ := client.Do(delReq)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("delete first share = %d", resp.StatusCode)
	}
	resp, _ = client.Get(first["url"].(string))
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("deleted share still available: %d", resp.StatusCode)
	}
	resp, _ = client.Get(second["url"].(string))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("other share should remain available: %d", resp.StatusCode)
	}
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("physical blob must remain while another share is active: %v", err)
	}
}

func TestLimitsAndAdminConfigAPI(t *testing.T) {
	env := newTestEnv(t, map[string]string{
		"XTEMP_MAX_UPLOAD_SIZE":     "10",
		"XTEMP_CONFIG_API_PASSWORD": "s3cret",
	}, true)
	client := env.http.Client()

	// PUT with known Content-Length over limit is rejected early.
	putReq, _ := http.NewRequest(http.MethodPut, env.http.URL+"/big.txt", strings.NewReader("12345678901"))
	resp, _ := client.Do(putReq)
	if resp.StatusCode != 413 {
		t.Fatalf("oversized PUT = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Chunked/unknown length over limit.
	chunkReq, _ := http.NewRequest(http.MethodPut, env.http.URL+"/big2.txt", strings.NewReader("12345678901"))
	chunkReq.ContentLength = -1
	resp, _ = client.Do(chunkReq)
	if resp.StatusCode != 413 {
		t.Fatalf("oversized chunked PUT = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Multipart over limit.
	req, _ := multipartRequest(t, env.http.URL+"/", "file", "big3.txt", "", []byte("12345678901"))
	req.Header.Set("Accept", "application/json")
	resp, _ = client.Do(req)
	if resp.StatusCode != 413 {
		t.Fatalf("oversized POST = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Admin API auth.
	settingsURL := env.http.URL + "/config/settings"
	req, _ = http.NewRequest(http.MethodGet, settingsURL, nil)
	resp, _ = client.Do(req)
	if resp.StatusCode != 401 {
		t.Fatalf("unauthenticated admin = %d", resp.StatusCode)
	}
	resp.Body.Close()
	req, _ = http.NewRequest(http.MethodGet, settingsURL, nil)
	req.Header.Set("Authorization", "Bearer wrong")
	resp, _ = client.Do(req)
	if resp.StatusCode != 401 {
		t.Fatalf("wrong password admin = %d", resp.StatusCode)
	}
	resp.Body.Close()
	req, _ = http.NewRequest(http.MethodGet, settingsURL, nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, _ = client.Do(req)
	status, decoded, raw := readBody(t, resp)
	if status != 200 || decoded["max_upload_size"].(float64) != 10 || decoded["readonly"] == nil {
		t.Fatalf("admin GET settings: %d %v", status, raw)
	}

	// PATCH unknown field rejected.
	patchReq, _ := http.NewRequest(http.MethodPatch, settingsURL, strings.NewReader(`{"unknown":1}`))
	patchReq.Header.Set("Authorization", "Bearer s3cret")
	resp, _ = client.Do(patchReq)
	if resp.StatusCode != 400 {
		t.Fatalf("unknown field patch = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// PATCH valid changes runtime values.
	patchReq, _ = http.NewRequest(http.MethodPatch, settingsURL, strings.NewReader(`{"max_upload_size":4,"retention_seconds":1000,"proxy_download":false}`))
	patchReq.Header.Set("Authorization", "Bearer s3cret")
	resp, _ = client.Do(patchReq)
	status, decoded, raw = readBody(t, resp)
	if status != 200 || decoded["max_upload_size"].(float64) != 4 || decoded["retention_seconds"].(float64) != 1000 || decoded["proxy_download"] != false {
		t.Fatalf("admin PATCH: %d %v", status, raw)
	}

	// New uploads observe updated values (local ignores proxy_download).
	putReq, _ = http.NewRequest(http.MethodPut, env.http.URL+"/after.txt", strings.NewReader("12345"))
	putReq.Header.Set("Accept", "application/json")
	resp, _ = client.Do(putReq)
	if resp.StatusCode != 413 {
		t.Fatalf("upload exceeding patched max = %d", resp.StatusCode)
	}
	resp.Body.Close()

	putReq, _ = http.NewRequest(http.MethodPut, env.http.URL+"/keep/ok.txt", strings.NewReader("1234"))
	putReq.Header.Set("Accept", "application/json")
	resp, _ = client.Do(putReq)
	status, decoded, raw = readBody(t, resp)
	if status != 201 {
		t.Fatalf("upload after patch failed: %d %s", status, raw)
	}
	exp, err := time.Parse(time.RFC3339, decoded["expires_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	up, _ := env.repo.GetUpload(context.Background(), decoded["id"].(string))
	expUnix := up.UploadedAt + 1000
	if exp.Unix() != expUnix {
		t.Fatalf("snapshot expiry = %d, want %d", exp.Unix(), expUnix)
	}
}

func TestClientIPHeaderHandling(t *testing.T) {
	// Default: connection IP is used even when X-Forwarded-For is present.
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	upload := func(e *testEnv, filename string, xff string) *repo.Upload {
		req, _ := multipartRequest(t, e.http.URL+"/keep", "file", filename, "", []byte("ip-test"))
		req.Header.Set("Accept", "application/json")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, decoded, raw := readBody(t, resp)
		if resp.StatusCode != 201 {
			t.Fatalf("upload failed: %s", raw)
		}
		up, err := e.repo.GetUpload(context.Background(), decoded["id"].(string))
		if err != nil {
			t.Fatal(err)
		}
		return up
	}
	up := upload(env, "a.txt", "203.0.113.5")
	if up.ClientIP != "127.0.0.1" {
		t.Fatalf("default client ip = %q, want remote 127.0.0.1", up.ClientIP)
	}

	// Configured header: first valid IP from header, falling back to remote.
	env2 := newTestEnv(t, map[string]string{
		"XTEMP_CLIENT_IP_HEADER": "X-Forwarded-For",
		"XTEMP_TRUSTED_PROXIES":  "127.0.0.1,::1,10.0.0.0/8",
	}, true)
	client = env2.http.Client()
	up = upload(env2, "b.txt", "garbage, 198.51.100.9, 10.0.0.1")
	if up.ClientIP != "198.51.100.9" {
		t.Fatalf("header client ip = %q", up.ClientIP)
	}
	up = upload(env2, "c.txt", "invalid-ip")
	if up.ClientIP != "127.0.0.1" {
		t.Fatalf("fallback client ip = %q", up.ClientIP)
	}

	// A non-trusted peer cannot spoof the audit IP through the configured header.
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.RemoteAddr = "203.0.113.9:4567"
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	if got := env2.srv.clientIP(req); got != "203.0.113.9" {
		t.Fatalf("untrusted peer client ip = %q, want remote address", got)
	}
	req.RemoteAddr = "127.0.0.1:4567"
	if got := env2.srv.clientIP(req); got != "198.51.100.7" {
		t.Fatalf("trusted peer client ip = %q, want header address", got)
	}
}

type miniS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	bucket  string
}

func (f *miniS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/"+f.bucket && r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	prefix := "/" + f.bucket + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefix)
	switch r.Method {
	case http.MethodPut:
		data, _ := io.ReadAll(r.Body)
		f.objects[key] = data
		w.Header().Set("ETag", `"etag"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.WriteHeader(http.StatusOK)
		w.Write(data)
	case http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func TestS3PresignedRedirectModes(t *testing.T) {
	fake := &miniS3{objects: map[string][]byte{}, bucket: "bkt"}
	fsrv := httptest.NewServer(fake)
	defer fsrv.Close()
	env := newTestEnv(t, map[string]string{
		"XTEMP_STORAGE_TYPE":              "s3",
		"XTEMP_S3_ENDPOINT":               fsrv.URL,
		"XTEMP_S3_REGION":                 "us-east-1",
		"XTEMP_S3_ACCESS_KEY_ID":          "key",
		"XTEMP_S3_SECRET_ACCESS_KEY":      "secret",
		"XTEMP_S3_BUCKET_NAME":            "bkt",
		"XTEMP_S3_FORCE_PATH_STYLE":       "true",
		"XTEMP_S3_PROXY_DOWNLOAD":         "false",
		"XTEMP_S3_PRESIGN_EXPIRY_SECONDS": "300",
	}, false)

	client := env.http.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	// Once upload: response URL is the application URL; first GET claims and
	// redirects to a freshly signed S3 URL; second GET is 404.
	req, _ := multipartRequest(t, env.http.URL+"/", "file", "once-s3.txt", "", []byte("s3 once data"))
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != 201 {
		t.Fatalf("s3 once upload: %d %s", status, raw)
	}
	shareURL := decoded["url"].(string)
	if !strings.HasPrefix(shareURL, env.http.URL+"/") {
		t.Fatalf("upload response url must remain app URL, got %q", shareURL)
	}
	resp, err = client.Get(shareURL)
	if err != nil {
		t.Fatal(err)
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("once presigned status=%d", resp.StatusCode)
	}
	parsed, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("X-Amz-Signature") == "" || q.Get("X-Amz-Expires") != "300" {
		t.Fatalf("presigned URL missing signature/expiry: %s", loc)
	}
	if q.Get("response-content-type") != "application/octet-stream" {
		t.Fatalf("response-content-type = %q", q.Get("response-content-type"))
	}
	if disp := q.Get("response-content-disposition"); !strings.Contains(disp, "attachment") || !strings.Contains(disp, "once-s3.txt") {
		t.Fatalf("response-content-disposition = %q", disp)
	}
	resp, _ = client.Get(shareURL)
	if resp.StatusCode != 404 {
		t.Fatalf("second once request to app must be 404, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// keep upload: repeated requests each redirect to presigned URL.
	req, _ = multipartRequest(t, env.http.URL+"/keep", "file", "keep-s3.txt", "", []byte("s3 keep data"))
	req.Header.Set("Accept", "application/json")
	resp, _ = client.Do(req)
	status, decoded, raw = readBody(t, resp)
	if status != 201 {
		t.Fatalf("s3 keep upload: %d %s", status, raw)
	}
	keepURL := decoded["url"].(string)
	for i := 0; i < 2; i++ {
		resp, err = client.Get(keepURL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") == "" {
			t.Fatalf("keep presigned GET %d status=%d loc=%q", i, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	// HEAD in presign mode returns metadata without consuming keep share.
	headReq, _ := http.NewRequest(http.MethodHead, keepURL, nil)
	resp, _ = client.Do(headReq)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("HEAD presign status=%d", resp.StatusCode)
	}
}

func TestReadinessFailureAndCleanerIntegration(t *testing.T) {
	env := newTestEnv(t, map[string]string{"XTEMP_RETENTION_SECONDS": "60"}, true)
	// Close store directory by removing it to force readiness failure.
	if err := os.RemoveAll(filepath.Join(env.cfg.StoragePath, "blobs")); err != nil {
		t.Fatal(err)
	}
	resp, err := env.http.Client().Get(env.http.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatalf("readyz with missing storage = %d", resp.StatusCode)
	}
}

func TestKeepUploadEndpointsMultipart(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	for _, endpoint := range []string{"/upload", "/keep"} {
		req, _ := multipartRequest(t, env.http.URL+endpoint, "file", "keep.txt", "text/plain", []byte("keep"+endpoint))
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		status, decoded, raw := readBody(t, resp)
		if status != 201 || decoded["download_mode"] != "keep" || decoded["delete_url"] == nil || decoded["expires_at"] == nil {
			t.Fatalf("%s response: status=%d decoded=%v raw=%s", endpoint, status, decoded, raw)
		}
	}
}

func TestUnicodeFilenameRoundTrip(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	filename := "报告 2026.txt"
	content := []byte("unicode file")
	req, _ := multipartRequest(t, env.http.URL+"/keep", "file", filename, "text/plain", content)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != 201 {
		t.Fatalf("unicode upload failed: %d %s", status, raw)
	}
	if decoded["filepath"] != filename {
		t.Fatalf("filepath = %q, want %q", decoded["filepath"], filename)
	}
	resp, err = client.Get(decoded["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(data, content) {
		t.Fatalf("unicode download status=%d data=%q", resp.StatusCode, data)
	}
	if disp := resp.Header.Get("Content-Disposition"); !strings.Contains(disp, "attachment") || !strings.Contains(disp, "filename") {
		t.Fatalf("unicode disposition = %q", disp)
	}
}

func TestRecoveryMiddleware(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	// Panic before any write -> 500 JSON.
	h := env.srv.loggingMiddleware(env.srv.recoverMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "Internal Server Error") {
		t.Fatalf("panic before write: code=%d body=%q", rec.Code, rec.Body.String())
	}
	// Panic after a write must not overwrite the already written status/body.
	h2 := env.srv.loggingMiddleware(env.srv.recoverMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("partial"))
		panic("late boom")
	})))
	rec2 := httptest.NewRecorder()
	h2.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/boom2", nil))
	if rec2.Code != http.StatusCreated || rec2.Body.String() != "partial" {
		t.Fatalf("panic after write: code=%d body=%q", rec2.Code, rec2.Body.String())
	}
}

func TestDownloadResponsesAreNotCacheable(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/cache.txt", strings.NewReader("cache-check"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, decoded, raw := readBody(t, resp)
	urlValue, _ := decoded["url"].(string)
	if urlValue == "" {
		t.Fatalf("upload failed: %s", raw)
	}
	resp, err = client.Get(urlValue)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("download status=%d cache-control=%q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
}

func TestQRCodeEndpoint(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/qr-once.txt", strings.NewReader("qr-payload"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != http.StatusCreated {
		t.Fatalf("upload failed: %d %s", status, raw)
	}
	shareURL, _ := decoded["url"].(string)
	qrURL, _ := decoded["qr_url"].(string)
	if shareURL == "" || qrURL == "" || !strings.Contains(qrURL, "/qr/") {
		t.Fatalf("missing urls: url=%q qr_url=%q", shareURL, qrURL)
	}
	qrResp, err := client.Get(qrURL)
	if err != nil {
		t.Fatal(err)
	}
	pngData, _ := io.ReadAll(qrResp.Body)
	qrResp.Body.Close()
	if qrResp.StatusCode != http.StatusOK || qrResp.Header.Get("Content-Type") != "image/png" ||
		qrResp.Header.Get("Cache-Control") != "no-store" || !bytes.HasPrefix(pngData, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		t.Fatalf("qr response status=%d ct=%q cache=%q bytes=%d", qrResp.StatusCode, qrResp.Header.Get("Content-Type"), qrResp.Header.Get("Cache-Control"), len(pngData))
	}
	// Rendering a QR code must not consume a one-time share.
	resp, err = client.Get(shareURL)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download after qr status = %d", resp.StatusCode)
	}
	qrResp, err = client.Get(qrURL)
	if err != nil {
		t.Fatal(err)
	}
	qrResp.Body.Close()
	if qrResp.StatusCode != http.StatusNotFound {
		t.Fatalf("qr after consumed status = %d, want 404", qrResp.StatusCode)
	}
	resp, err = client.Get(env.http.URL + "/qr/invalid/name.txt")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("invalid qr status = %d, want 404", resp.StatusCode)
	}
}

func TestCLITextErrors(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	mkReq := func(accept string) *http.Request {
		req, err := http.NewRequest(http.MethodPut, env.http.URL+"/keep", strings.NewReader("x"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("User-Agent", "curl/8.4.0")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		return req
	}
	resp, err := client.Do(mkReq(""))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(resp.Header.Get("Content-Type"), "text/plain") ||
		!strings.Contains(string(body), "✘ Error:") || !strings.Contains(string(body), "reserved") {
		t.Fatalf("cli error status=%d ct=%q body=%s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	resp, err = client.Do(mkReq("application/json"))
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != http.StatusBadRequest || decoded["message"] == nil || decoded["code"] != float64(http.StatusBadRequest) || !strings.Contains(raw, "reserved") {
		t.Fatalf("json error status=%d body=%s", status, raw)
	}
}

func TestWantsTextNegotiation(t *testing.T) {
	cases := []struct {
		name, query, accept, ua string
		want                    bool
	}{
		{"format text overrides json", "format=text", "application/json", "curl/8", true},
		{"format json overrides text", "format=json", "text/plain", "curl/8", false},
		{"q prefers text", "", "application/json;q=0.2, text/plain;q=0.9", "curl/8", true},
		{"q prefers json", "", "text/plain;q=0.2, application/json;q=0.9", "curl/8", false},
		{"zero q text is not preferred", "", "text/plain;q=0, application/json;q=0.1", "curl/8", false},
		{"explicit json beats curl", "", "application/json", "curl/8", false},
		{"explicit text beats browser", "", "text/plain", "Mozilla/5.0", true},
		{"wildcard uses curl ua", "", "*/*", "curl/8", true},
		{"wildcard browser defaults json", "", "*/*", "Mozilla/5.0", false},
		{"no accept curl", "", "", "curl/8", true},
		{"equal q defaults json", "", "text/plain, application/json", "curl/8", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := "/"
			if tc.query != "" {
				target += "?" + tc.query
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			if tc.ua != "" {
				req.Header.Set("User-Agent", tc.ua)
			}
			if got := wantsText(req); got != tc.want {
				t.Fatalf("wantsText = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeleteSuccessNegotiatesText(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/keep/delete-me.txt", strings.NewReader("bye"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", status, raw)
	}
	delReq, err := http.NewRequest(http.MethodDelete, decoded["delete_url"].(string), nil)
	if err != nil {
		t.Fatal(err)
	}
	delReq.Header.Set("User-Agent", "curl/8.4.0")
	resp, err = client.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/plain") ||
		!strings.Contains(string(body), "Successfully deleted delete-me.txt") {
		t.Fatalf("delete text response status=%d ct=%q body=%s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
}

func TestS3PresignTTLCappedByExpiry(t *testing.T) {
	fake := &miniS3{objects: map[string][]byte{}, bucket: "bkt"}
	fsrv := httptest.NewServer(fake)
	defer fsrv.Close()
	env := newTestEnv(t, map[string]string{
		"XTEMP_STORAGE_TYPE":              "s3",
		"XTEMP_S3_ENDPOINT":               fsrv.URL,
		"XTEMP_S3_REGION":                 "us-east-1",
		"XTEMP_S3_ACCESS_KEY_ID":          "key",
		"XTEMP_S3_SECRET_ACCESS_KEY":      "secret",
		"XTEMP_S3_BUCKET_NAME":            "bkt",
		"XTEMP_S3_FORCE_PATH_STYLE":       "true",
		"XTEMP_S3_PROXY_DOWNLOAD":         "false",
		"XTEMP_S3_PRESIGN_EXPIRY_SECONDS": "300",
		"XTEMP_RETENTION_SECONDS":         "5",
	}, false)
	base := time.Now().Truncate(time.Second)
	env.srv.SetNow(func() time.Time { return base })
	client := env.http.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	req, _ := multipartRequest(t, env.http.URL+"/keep", "file", "ttl.txt", "", []byte("ttl"))
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", status, raw)
	}
	shareURL := decoded["url"].(string)
	env.srv.SetNow(func() time.Time { return base.Add(3 * time.Second) })
	resp, err = client.Get(shareURL)
	if err != nil {
		t.Fatal(err)
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("presigned status=%d", resp.StatusCode)
	}
	parsed, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Query().Get("X-Amz-Expires"); got != "2" {
		t.Fatalf("X-Amz-Expires=%q, want 2", got)
	}
	up, err := env.repo.GetUpload(context.Background(), decoded["id"].(string))
	if err != nil || up.PresignExpiresAt == nil || *up.PresignExpiresAt != base.Unix()+5 {
		t.Fatalf("presign expiry not recorded: %+v err=%v", up, err)
	}
}

func TestDeleteRequiresExactFilename(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	client := env.http.Client()
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/upload/Case.txt", strings.NewReader("exact"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	status, decoded, raw := readBody(t, resp)
	if status != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", status, raw)
	}
	deleteURL := decoded["delete_url"].(string)
	wrong := strings.Replace(deleteURL, "/Case.txt", "/case.txt", 1)
	if wrong == deleteURL {
		t.Fatalf("delete url missing filename: %s", deleteURL)
	}
	wrongReq, err := http.NewRequest(http.MethodDelete, wrong, nil)
	if err != nil {
		t.Fatal(err)
	}
	wrongResp, err := client.Do(wrongReq)
	if err != nil {
		t.Fatal(err)
	}
	wrongResp.Body.Close()
	if wrongResp.StatusCode != http.StatusNotFound {
		t.Fatalf("wrong-case delete status=%d, want 404", wrongResp.StatusCode)
	}
	deleteReq, err := http.NewRequest(http.MethodDelete, deleteURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	deleteResp, err := client.Do(deleteReq)
	if err != nil {
		t.Fatal(err)
	}
	deleteResp.Body.Close()
	if deleteResp.StatusCode != http.StatusOK {
		t.Fatalf("exact delete status=%d, want 200", deleteResp.StatusCode)
	}
}
