package httpapi

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/moechs/xtemp/internal/repo"
)

func TestUploadRejectsStalledBody(t *testing.T) {
	env := newTestEnv(t, map[string]string{"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "1"}, true)
	u, err := url.Parse(env.http.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	req := "PUT /stalled.txt HTTP/1.1\r\nHost: " + u.Host + "\r\nContent-Length: 100\r\n\r\nabc"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d body = %s, want 408", resp.StatusCode, body)
	}
	uploads, err := env.repo.ListUploads(context.Background(), repo.UploadFilter{Limit: 10}, time.Now().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if len(uploads) != 0 {
		t.Fatalf("stalled upload created %d upload records", len(uploads))
	}
}

func TestSlowProgressingUploadSucceeds(t *testing.T) {
	env := newTestEnv(t, map[string]string{"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "2"}, true)
	pr, pw := io.Pipe()
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/slow.txt", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 8
	type result struct {
		status int
		err    error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := env.http.Client().Do(req)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		done <- result{status: resp.StatusCode}
	}()
	// Total duration exceeds the 2s idle window, but every gap stays below it.
	for i := 0; i < 4; i++ {
		if _, err := pw.Write([]byte("ab")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(600 * time.Millisecond)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if res.err != nil || res.status != http.StatusCreated {
		t.Fatalf("slow progressing upload status=%d err=%v, want 201", res.status, res.err)
	}
}

func TestUploadConcurrencyLimit(t *testing.T) {
	env := newTestEnv(t, map[string]string{
		"XTEMP_MAX_CONCURRENT_UPLOADS":      "1",
		"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "10",
	}, true)
	pr, pw := io.Pipe()
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/hold.txt", pr)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 4
	firstDone := make(chan int, 1)
	go func() {
		resp, err := env.http.Client().Do(req)
		if err != nil {
			firstDone <- -1
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		firstDone <- resp.StatusCode
	}()
	if _, err := pw.Write([]byte("ab")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(env.srv.uploadSlots) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("upload slot was not acquired")
		}
		time.Sleep(10 * time.Millisecond)
	}
	second, err := http.NewRequest(http.MethodPut, env.http.URL+"/second.txt", strings.NewReader("xyz"))
	if err != nil {
		t.Fatal(err)
	}
	second.Header.Set("Accept", "application/json")
	resp, err := env.http.Client().Do(second)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("second upload status=%d retry-after=%q body=%s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	if _, err := pw.Write([]byte("cd")); err != nil {
		t.Fatal(err)
	}
	if err := pw.Close(); err != nil {
		t.Fatal(err)
	}
	if status := <-firstDone; status != http.StatusCreated {
		t.Fatalf("first upload status = %d, want 201", status)
	}
	third, err := http.NewRequest(http.MethodPut, env.http.URL+"/third.txt", strings.NewReader("xyz"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = env.http.Client().Do(third)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("third upload status = %d, want 201", resp.StatusCode)
	}
}

func TestDefaultTrustedProxiesLoopbackOnly(t *testing.T) {
	env := newTestEnv(t, map[string]string{"XTEMP_CLIENT_IP_HEADER": "X-Forwarded-For"}, true)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.1.2.3:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := env.srv.clientIP(req); got != "10.1.2.3" {
		t.Fatalf("private peer client ip = %q, want remote address", got)
	}
	req.RemoteAddr = "127.0.0.1:1234"
	if got := env.srv.clientIP(req); got != "203.0.113.9" {
		t.Fatalf("loopback peer client ip = %q, want forwarded address", got)
	}
}

func TestEarlyRejectFlushesWithoutReadingBody(t *testing.T) {
	env := newTestEnv(t, map[string]string{"XTEMP_MAX_UPLOAD_SIZE": "5"}, true)
	u, err := url.Parse(env.http.URL)
	if err != nil {
		t.Fatal(err)
	}
	request := func(label, head string) (int, string) {
		t.Helper()
		conn, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.Write([]byte(head)); err != nil {
			t.Fatal(err)
		}
		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("%s: read response: %v", label, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	status, body := request("oversized", "PUT /big.txt HTTP/1.1\r\nHost: "+u.Host+"\r\nContent-Length: 100\r\n\r\n")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized early reject status=%d body=%s, want 413", status, body)
	}
	status, body = request("reserved-path", "PUT /upload HTTP/1.1\r\nHost: "+u.Host+"\r\nContent-Length: 100\r\n\r\n")
	if status != http.StatusBadRequest {
		t.Fatalf("reserved path early reject status=%d body=%s, want 400", status, body)
	}
}

func TestUploadMaxDurationAbortsSlowDrip(t *testing.T) {
	env := newTestEnv(t, map[string]string{
		"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "2",
		"XTEMP_UPLOAD_MAX_DURATION_SECONDS": "2",
		"XTEMP_MAX_CONCURRENT_UPLOADS":      "1",
	}, true)
	u, err := url.Parse(env.http.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	head := "PUT /drip.txt HTTP/1.1\r\nHost: " + u.Host + "\r\nTransfer-Encoding: chunked\r\n\r\n"
	if _, err := conn.Write([]byte(head)); err != nil {
		t.Fatal(err)
	}
	// One byte every 300ms keeps the idle timeout alive; the absolute 2s
	// upload duration must still terminate the request.
	for i := 0; i < 8; i++ {
		if _, err := conn.Write([]byte("1\r\na\r\n")); err != nil {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("slow-drip status=%d body=%s, want 408", resp.StatusCode, body)
	}
	// The upload slot must be released after the timeout.
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/after.txt", strings.NewReader("ok"))
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := env.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("upload after slot timeout status=%d, want 201", resp2.StatusCode)
	}
}

func TestCompensateFailedUploadRemovesShareRow(t *testing.T) {
	env := newTestEnv(t, map[string]string{}, true)
	ctx := context.Background()
	now := time.Now().Unix()
	hash := "jjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjj"
	if err := env.repo.InsertBlobIfAbsent(ctx, hash, 1, "local", now); err != nil {
		t.Fatal(err)
	}
	shareID := "onceonceonceonce"
	if err := env.repo.CreateUpload(ctx, &repo.Upload{
		ShareID: shareID, BlobHash: hash, OriginalFilename: "x.txt", Size: 1,
		StorageBackend: "local", DownloadMode: repo.ModeOnce, ClientIP: "127.0.0.1",
		UploadMethod: "put", UploadedAt: now, ExpiresAt: now + 100,
	}); err != nil {
		t.Fatal(err)
	}
	env.srv.compensateFailedUpload(shareID)
	if _, err := env.repo.GetUpload(ctx, shareID); err == nil {
		t.Fatal("share row still present after compensation")
	}
}

func TestMultipartTrailingBodyUsesUploadTimeouts(t *testing.T) {
	env := newTestEnv(t, map[string]string{
		"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "2",
		"XTEMP_UPLOAD_MAX_DURATION_SECONDS": "2",
		"XTEMP_MAX_CONCURRENT_UPLOADS":      "1",
	}, true)
	u, err := url.Parse(env.http.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	boundary := "b"
	prefix := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\r\nContent-Type: text/plain\r\n\r\nhello\r\n--" + boundary + "\r\nContent-Disposition: form-data; name=\"extra\"\r\n\r\n"
	total := len(prefix) + 100000
	head := fmt.Sprintf("POST /upload HTTP/1.1\r\nHost: %s\r\nContent-Type: multipart/form-data; boundary=%s\r\nContent-Length: %d\r\nAccept: application/json\r\n\r\n", u.Host, boundary, total)
	if _, err := conn.Write([]byte(head + prefix)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if _, err := conn.Write([]byte("x")); err != nil {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("multipart trailing status=%d body=%s, want 408", resp.StatusCode, body)
	}
	req, err := http.NewRequest(http.MethodPut, env.http.URL+"/after-multipart.txt", strings.NewReader("ok"))
	if err != nil {
		t.Fatal(err)
	}
	resp2, err := env.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("upload after multipart timeout status=%d, want 201", resp2.StatusCode)
	}
}
