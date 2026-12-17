package xtemp

import (
	"crypto/sha256"
	"strings"
	"testing"
	"time"
)

func TestShareID(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id, err := NewShareID()
		if err != nil {
			t.Fatal(err)
		}
		if len(id) != 16 || !ValidateShareID(id) {
			t.Fatalf("invalid share id %q", id)
		}
		if seen[id] {
			t.Fatalf("duplicate share id %q", id)
		}
		seen[id] = true
	}
	for _, bad := range []string{"", "short", "ABCDEFGHIJKLMNOP", "abcdefghijklmno1", "abcdefghijklmnopq"} {
		if ValidateShareID(bad) {
			t.Fatalf("expected %q to be invalid", bad)
		}
	}
}

func TestHashEncoding(t *testing.T) {
	sum := sha256.Sum256([]byte("abc"))
	h := EncodeHash(sum[:])
	if len(h) != 52 || !ValidateHash(h) {
		t.Fatalf("invalid encoded hash %q", h)
	}
	sum2 := sha256.Sum256([]byte("abcd"))
	if EncodeHash(sum2[:]) == h {
		t.Fatal("different content produced same hash")
	}
	if ValidateHash(strings.ToUpper(h)) {
		t.Fatal("hash validation must be lowercase")
	}
}

func TestSanitizeFilename(t *testing.T) {
	good := map[string]string{
		"  report.txt  ": "report.txt",
		"v1..2.pdf":      "v1..2.pdf",
		"数据.csv":         "数据.csv",
		"a b.txt":        "a b.txt",
	}
	for raw, want := range good {
		got, err := SanitizeFilename(raw)
		if err != nil || got != want {
			t.Fatalf("SanitizeFilename(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	bad := []string{
		"", "   ", ".", "..", "a/b.txt", `a\b.txt`, "a\x00b", "line\nbreak",
		"a\u0085b", "a\u202Eb", "a\u200Bb", "a\u2028b", strings.Repeat("a", 256),
	}
	for _, raw := range bad {
		if got, err := SanitizeFilename(raw); err == nil {
			t.Fatalf("expected error for %q, got %q", raw, got)
		}
	}
}

func TestContentDisposition(t *testing.T) {
	v := ContentDisposition("报告 final.pdf")
	if !strings.HasPrefix(v, "attachment;") {
		t.Fatalf("unexpected disposition %q", v)
	}
	if !strings.Contains(v, "filename") {
		t.Fatalf("missing filename in %q", v)
	}
}

func TestResolveClientIP(t *testing.T) {
	if got := ResolveClientIP("203.0.113.7:54321", nil); got != "203.0.113.7" {
		t.Fatalf("remote ip = %q", got)
	}
	if got := ResolveClientIP("[2001:db8::1]:443", nil); got != "2001:db8::1" {
		t.Fatalf("remote ipv6 = %q", got)
	}
	if got := ResolveClientIP("10.0.0.1:1", []string{"garbage, 198.51.100.9, 10.0.0.2"}); got != "10.0.0.2" {
		t.Fatalf("header ip = %q", got)
	}
	if got := ResolveClientIP("10.0.0.1:1", []string{"garbage, 198.51.100.9, 10.0.0.2"}, "10.0.0.0/8"); got != "198.51.100.9" {
		t.Fatalf("trusted chain ip = %q", got)
	}
	if got := ResolveClientIP("10.0.0.1:1", []string{"1.2.3.4, 203.0.113.5"}, "10.0.0.0/8"); got != "203.0.113.5" {
		t.Fatalf("spoofed chain ip = %q", got)
	}
	if got := ResolveClientIP("10.0.0.1:1", []string{"not-an-ip"}); got != "10.0.0.1" {
		t.Fatalf("fallback ip = %q", got)
	}
}

func TestFormatTime(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	orig := time.Local
	time.Local = loc
	defer func() { time.Local = orig }()
	got := FormatTime(time.Date(2026, 12, 16, 2, 30, 0, 0, time.UTC))
	if got != "2026-12-16T10:30:00+08:00" {
		t.Fatalf("formatted time = %q", got)
	}
}
