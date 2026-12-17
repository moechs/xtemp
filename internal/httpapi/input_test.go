package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/moechs/xtemp/internal/config"
)

func TestSanitizeUserAgent(t *testing.T) {
	raw := string([]byte{0xff, 0xfe}) + "Mozilla\x00\t/5.0" + strings.Repeat("中", 600)
	got := sanitizeUserAgent(raw)
	if !utf8.ValidString(got) {
		t.Fatalf("sanitized user agent is not valid UTF-8: %q", got)
	}
	if strings.ContainsAny(got, "\x00\t\n\r") {
		t.Fatalf("sanitized user agent contains control characters: %q", got)
	}
	if utf8.RuneCountInString(got) != 512 {
		t.Fatalf("sanitized user agent rune count = %d, want 512", utf8.RuneCountInString(got))
	}
	if !strings.HasPrefix(got, "Mozilla/5.0") {
		t.Fatalf("sanitized user agent prefix = %q", got[:min(20, len(got))])
	}
	if got := sanitizeUserAgent(string([]byte{0xff, 0xfe}) + "short"); got != "short" {
		t.Fatalf("short invalid user agent = %q", got)
	}
}

func TestUploadSanitizesUserAgent(t *testing.T) {
	env := newTestEnv(t, nil, true)
	req := httptest.NewRequest(http.MethodPut, "/ua.txt", strings.NewReader("body"))
	req.Header.Set("User-Agent", string([]byte{0xff})+"bad\x00\tagent")
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	shareID, _ := decoded["id"].(string)
	up, err := env.repo.GetUpload(context.Background(), shareID)
	if err != nil {
		t.Fatal(err)
	}
	if up.UserAgent != "badagent" {
		t.Fatalf("stored user agent = %q", up.UserAgent)
	}
	if !utf8.ValidString(up.UserAgent) {
		t.Fatalf("stored user agent invalid UTF-8: %q", up.UserAgent)
	}
}

func TestJSONResponsesNoStore(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, "ok", nil)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestClientIPProxyChain(t *testing.T) {
	s := &Server{cfg: &config.Config{
		ClientIPHeader: "X-Forwarded-For",
		TrustedProxies: []string{"10.0.0.0/8"},
	}}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.5")
	if got := s.clientIP(req); got != "203.0.113.5" {
		t.Fatalf("proxied client ip = %q, want 203.0.113.5", got)
	}

	req.RemoteAddr = "198.51.100.7:1234"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := s.clientIP(req); got != "198.51.100.7" {
		t.Fatalf("untrusted peer client ip = %q, want direct peer", got)
	}

	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := s.clientIP(req); got != "1.2.3.4" {
		t.Fatalf("trusted peer client ip = %q, want header ip", got)
	}
}
