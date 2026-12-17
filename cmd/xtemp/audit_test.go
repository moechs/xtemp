package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/version"
)

func TestCLIHelpAndVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runCLI(nil, &out, &errOut); code != 0 {
		t.Fatalf("help exit=%d stderr=%s", code, errOut.String())
	}
	for _, want := range []string{"serve", "audit", "version", "xtemp serve"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help missing %q: %s", want, out.String())
		}
	}
	if errOut.Len() != 0 {
		t.Fatalf("help stderr=%s", errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := runCLI([]string{"version"}, &out, &errOut); code != 0 {
		t.Fatalf("version exit=%d stderr=%s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "xtemp "+version.Version) || !strings.Contains(out.String(), "commit:") {
		t.Fatalf("version output=%s", out.String())
	}

	out.Reset()
	errOut.Reset()
	if code := runCLI([]string{"--version", "--format", "json"}, &out, &errOut); code != 0 {
		t.Fatalf("version json exit=%d stderr=%s", code, errOut.String())
	}
	var info versionOutput
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		t.Fatalf("version json invalid: %v output=%s", err, out.String())
	}
	if info.Version != version.Version || info.Commit != version.Commit || info.GoVersion == "" || info.OS == "" || info.Arch == "" {
		t.Fatalf("version json = %+v", info)
	}

	out.Reset()
	errOut.Reset()
	if code := runCLI([]string{"bogus"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "unknown command") {
		t.Fatalf("unknown command exit=%d stderr=%s", code, errOut.String())
	}
}

func TestAuditCLIMissingDatabaseDoesNotCreateFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing", "xtemp.db")
	t.Setenv("XTEMP_DB_DRIVER", "sqlite")
	t.Setenv("XTEMP_DB_PATH", path)
	t.Setenv("XTEMP_DB_DSN", "")
	t.Setenv("XTEMP_STORAGE_TYPE", "s3") // audit CLI must not require storage credentials
	var out, errOut bytes.Buffer
	code := runCLI([]string{"audit", "stats"}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "database not found") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("database file must not be created: err=%v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("database directory must not be created: err=%v", err)
	}

	empty := filepath.Join(t.TempDir(), "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XTEMP_DB_PATH", empty)
	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "list"}, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "empty") {
		t.Fatalf("empty db exit=%d stderr=%s", code, errOut.String())
	}
	if info, err := os.Stat(empty); err != nil || info.Size() != 0 {
		t.Fatalf("empty db file was modified: info=%v err=%v", info, err)
	}
}

func seedAuditCLI(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "xtemp.db")
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	ctx := context.Background()
	r, err := repo.Open(ctx, "sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	now := time.Now().Unix()
	activeHash := strings.Repeat("a", 52)
	purgedHash := strings.Repeat("b", 52)
	for _, item := range []struct {
		hash string
		size int64
	}{
		{activeHash, 45},
		{purgedHash, 123},
	} {
		if err := r.InsertBlobIfAbsent(ctx, item.hash, item.size, "local", now-100); err != nil {
			t.Fatal(err)
		}
		if ok, err := r.CASBlobState(ctx, item.hash, repo.BlobCreating, repo.BlobActive, now-99); err != nil || !ok {
			t.Fatalf("activate blob: %v %v", ok, err)
		}
	}
	if err := r.CreateUpload(ctx, &repo.Upload{
		ShareID: "activekeep000001", BlobHash: activeHash, OriginalFilename: "keep.txt", Size: 45,
		StorageBackend: "local", DownloadMode: repo.ModeKeep, ClientIP: "203.0.113.10", UserAgent: "ua-active",
		UploadMethod: "put", UploadedAt: now - 60, ExpiresAt: now + 3600,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.CreateUpload(ctx, &repo.Upload{
		ShareID: "cleanup000000001", BlobHash: purgedHash, OriginalFilename: "cleanup.txt", Size: 123,
		StorageBackend: "local", DownloadMode: repo.ModeOnce, ClientIP: "203.0.113.20", UserAgent: "ua-deleted",
		UploadMethod: "put", UploadedAt: now - 120, ExpiresAt: now - 60,
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := r.ExpireUploads(ctx, now, 10); err != nil || n != 1 {
		t.Fatalf("expire uploads n=%d err=%v", n, err)
	}
	if ok, err := r.CASBlobState(ctx, purgedHash, repo.BlobActive, repo.BlobPurging, now-20); err != nil || !ok {
		t.Fatalf("purging blob: %v %v", ok, err)
	}
	if ok, err := r.MarkBlobPurged(ctx, purgedHash, now-15); err != nil || !ok {
		t.Fatalf("mark purged: %v %v", ok, err)
	}
	t.Setenv("XTEMP_DB_DRIVER", "sqlite")
	t.Setenv("XTEMP_DB_PATH", path)
	t.Setenv("XTEMP_DB_DSN", "")
	t.Setenv("XTEMP_STORAGE_TYPE", "s3") // no S3 credentials required for audit CLI
}

func TestAuditCLIStatsListCSVAndCleanup(t *testing.T) {
	seedAuditCLI(t)
	dbPath := os.Getenv("XTEMP_DB_PATH")
	beforeDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer

	code := runCLI([]string{"audit", "stats", "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("stats exit=%d stderr=%s", code, errOut.String())
	}
	var statsAudit struct {
		Database string `json:"database"`
		Uploads  int64  `json:"uploads"`
		Deleted  int64  `json:"deleted"`
		Blobs    int64  `json:"blobs_total"`
		Purged   int64  `json:"blobs_purged"`
	}
	if err := json.Unmarshal(out.Bytes(), &statsAudit); err != nil {
		t.Fatalf("stats json: %v output=%s", err, out.String())
	}
	if statsAudit.Database != "sqlite" || statsAudit.Uploads != 2 || statsAudit.Deleted != 1 || statsAudit.Blobs != 2 || statsAudit.Purged != 1 {
		t.Fatalf("stats json = %+v", statsAudit)
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "stats", "--since", "24h"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "Database: sqlite") || !strings.Contains(out.String(), "Uploads: 2 rows") {
		t.Fatalf("stats table exit=%d out=%s err=%s", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "list", "--status", "deleted", "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("list json exit=%d stderr=%s", code, errOut.String())
	}
	var views []uploadView
	if err := json.Unmarshal(out.Bytes(), &views); err != nil {
		t.Fatalf("list json: %v output=%s", err, out.String())
	}
	if len(views) != 1 || views[0].Filename != "cleanup.txt" || views[0].Status != "deleted" || views[0].Reason == nil || *views[0].Reason != "expired" {
		t.Fatalf("list json views=%+v", views)
	}
	if _, err := time.Parse(time.RFC3339, views[0].UploadedAt); err != nil {
		t.Fatalf("uploaded_at not RFC3339: %q", views[0].UploadedAt)
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "list", "--format", "csv"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("list csv exit=%d stderr=%s", code, errOut.String())
	}
	records, err := csv.NewReader(strings.NewReader(out.String())).ReadAll()
	if err != nil {
		t.Fatalf("csv parse: %v output=%s", err, out.String())
	}
	if len(records) != 3 || len(records[0]) != 18 || records[1][2] != "cleanup.txt" || records[1][5] != "deleted" {
		t.Fatalf("csv records=%v", records)
	}
	for _, idx := range []int{10, 11} {
		if _, err := time.Parse(time.RFC3339, records[1][idx]); err != nil {
			t.Fatalf("csv time field %d is not RFC3339: %q", idx, records[1][idx])
		}
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "list", "--search", "KEEP"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "keep.txt") || strings.Contains(out.String(), "cleanup.txt") {
		t.Fatalf("search exit=%d out=%s err=%s", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "list", "--mode", "invalid"}, &out, &errOut)
	if code != 2 || !strings.Contains(errOut.String(), "--mode") {
		t.Fatalf("invalid mode exit=%d stderr=%s", code, errOut.String())
	}
	afterDB, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeDB, afterDB) {
		t.Fatal("read-only audit commands modified the database file")
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "cleanup", "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("cleanup exit=%d stderr=%s", code, errOut.String())
	}
	var cleanupOut struct {
		Deleted    int64 `json:"deleted"`
		Expired    int64 `json:"expired"`
		Downloaded int64 `json:"downloaded"`
		User       int64 `json:"user"`
	}
	if err := json.Unmarshal(out.Bytes(), &cleanupOut); err != nil || cleanupOut.Deleted != 1 || cleanupOut.Expired != 1 {
		t.Fatalf("cleanup output=%s err=%v parsed=%+v", out.String(), err, cleanupOut)
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "list", "--format", "json"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("list after cleanup exit=%d stderr=%s", code, errOut.String())
	}
	views = nil
	if err := json.Unmarshal(out.Bytes(), &views); err != nil || len(views) != 1 || views[0].Filename != "keep.txt" {
		t.Fatalf("list after cleanup views=%+v err=%v", views, err)
	}

	out.Reset()
	errOut.Reset()
	code = runCLI([]string{"audit", "cleanup"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "No fully reclaimed") {
		t.Fatalf("second cleanup exit=%d out=%s err=%s", code, out.String(), errOut.String())
	}
}

func TestAuditHelpCommands(t *testing.T) {
	var out, errOut bytes.Buffer
	for _, args := range [][]string{
		{"serve", "--help"},
		{"audit"},
		{"audit", "--help"},
		{"audit", "stats", "--help"},
		{"audit", "list", "--help"},
		{"audit", "cleanup", "--help"},
		{"version", "--help"},
	} {
		out.Reset()
		errOut.Reset()
		if code := runCLI(args, &out, &errOut); code != 0 || out.Len() == 0 {
			t.Fatalf("args=%v exit=%d out=%q err=%q", args, code, out.String(), errOut.String())
		}
	}
}

func TestCSVSafe(t *testing.T) {
	cases := map[string]string{
		"normal.txt":  "normal.txt",
		"=SUM(A1)":    "'=SUM(A1)",
		" +cmd":       "' +cmd",
		"-2+3":        "'-2+3",
		"@import":     "'@import",
		"\tformula":   "'\tformula",
		"  plain.txt": "  plain.txt",
		"":            "",
	}
	for input, want := range cases {
		if got := csvSafe(input); got != want {
			t.Fatalf("csvSafe(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAuditStatsTableWriteError(t *testing.T) {
	if err := writeAuditStatsTable(errorWriter{}, "sqlite", repo.AuditStats{}); err == nil {
		t.Fatal("expected write error")
	}
}

type errorWriter struct{}

func (errorWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }

func TestAuditTimeParsing(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local)
	since, until, err := parseTimeRange("", "2026-12-16", now)
	if err != nil || since != nil || until == nil {
		t.Fatalf("date-only range: since=%v until=%v err=%v", since, until, err)
	}
	endOfDay := time.Date(2026, 12, 16, 23, 59, 59, 999999999, time.Local)
	if *until != endOfDay.Unix() {
		t.Fatalf("--until date-only = %d, want end of day %d", *until, endOfDay.Unix())
	}
	since, until, err = parseTimeRange("2026-12-16", "", now)
	if err != nil || since == nil || until != nil {
		t.Fatalf("date-only since: since=%v until=%v err=%v", since, until, err)
	}
	startOfDay := time.Date(2026, 12, 16, 0, 0, 0, 0, time.Local)
	if *since != startOfDay.Unix() {
		t.Fatalf("--since date-only = %d, want start of day %d", *since, startOfDay.Unix())
	}
	if _, _, err := parseTimeRange("106752d", "", now); err == nil {
		t.Fatal("overflowing relative days must be rejected")
	}
}

func TestAuditFlagValueHelpDoesNotTriggerHelp(t *testing.T) {
	seedAuditCLI(t)
	var out, errOut bytes.Buffer
	code := runCLI([]string{"audit", "list", "--search", "--help"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut.String())
	}
	if strings.Contains(out.String(), "Usage: xtemp audit list") {
		t.Fatalf("--search value --help triggered help output: %s", out.String())
	}
}

func TestAuditTimeParsingDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	orig := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = orig })
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	for _, day := range []string{"2026-03-08", "2026-11-01"} {
		_, until, err := parseTimeRange("", day, now)
		if err != nil || until == nil {
			t.Fatalf("%s: until=%v err=%v", day, until, err)
		}
		start, _ := time.ParseInLocation("2006-01-02", day, loc)
		want := start.AddDate(0, 0, 1).Add(-time.Nanosecond).Unix()
		if *until != want {
			t.Fatalf("%s: until=%d want=%d", day, *until, want)
		}
	}
}

func TestCLIFlagErrorsIncludeUsageHint(t *testing.T) {
	cases := []struct {
		args     []string
		wantHint string
	}{
		{[]string{"audit", "list", "--bogus"}, `Run "xtemp audit list --help" for usage.`},
		{[]string{"audit", "stats", "--bogus"}, `Run "xtemp audit stats --help" for usage.`},
		{[]string{"audit", "cleanup", "--bogus"}, `Run "xtemp audit cleanup --help" for usage.`},
		{[]string{"version", "--bogus"}, `Run "xtemp version --help" for usage.`},
	}
	for _, tc := range cases {
		var out, errOut bytes.Buffer
		if code := runCLI(tc.args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), tc.wantHint) {
			t.Fatalf("args=%v exit=%d stderr=%q", tc.args, code, errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := runCLI([]string{"audit", "list", "--help"}, &out, &errOut); code != 0 ||
		!strings.Contains(out.String(), "Usage: xtemp audit list") || errOut.Len() != 0 {
		t.Fatalf("help exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}
