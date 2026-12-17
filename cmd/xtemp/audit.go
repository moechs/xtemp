package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/xtemp"
)

func runAudit(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		writeAuditHelp(stdout)
		return 0
	}
	switch args[0] {
	case "stats":
		return runAuditStats(args[1:], stdout, stderr)
	case "list":
		return runAuditList(args[1:], stdout, stderr)
	case "cleanup":
		return runAuditCleanup(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown audit command %q\n\n", args[0])
		writeAuditHelp(stderr)
		return 2
	}
}

func writeAuditHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: xtemp audit <command> [options]

Commands:
  stats     Show database statistics from uploads and blobs
  list      List upload history with filter, search and CSV/JSON output
  cleanup   Remove upload history whose blobs were fully reclaimed

Run "xtemp audit <command> --help" for command options.
`)
}

func writeAuditStatsHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: xtemp audit stats [options]

Options:
  --since TIME          Include uploads at or after TIME (RFC3339, YYYY-MM-DD, 24h or 7d)
  --until TIME          Include uploads at or before TIME (date-only includes the whole day)
  --format FORMAT       Output format: table or json (default table)
`)
}

func writeAuditListHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: xtemp audit list [options]

Filters:
  --since TIME          Uploaded at or after TIME
  --until TIME          Uploaded at or before TIME (date-only includes the whole day)
  --share-id ID         Exact share ID
  --filename TEXT       Case-insensitive filename substring
  --ip IP               Exact uploader IP
  --search TEXT         Search filename, share ID and upload/delete IP
  --mode MODE           once or keep
  --status STATUS       active, expired or deleted
  --reason REASON       downloaded, user or expired
  --min-size BYTES      Minimum file size
  --max-size BYTES      Maximum file size

Pagination and output:
  --limit N             Default 50, maximum 1000
  --before-id ID        Return rows with ID less than ID
  --format FORMAT       table, json or csv (default table)
`)
}

func writeAuditCleanupHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: xtemp audit cleanup [options]

Remove upload history records that are logically deleted and whose
referenced blob was fully purged by the cleaner. Blob rows and physical
storage objects are not touched.

Options:
  --format FORMAT       Output format: table or json (default table)
`)
}

func openAuditRepo(ctx context.Context, readOnly bool) (*repo.Repo, string, error) {
	cfg, err := config.LoadAudit()
	if err != nil {
		return nil, "", fmt.Errorf("configuration error: %w", err)
	}
	dsn := cfg.DBDSN
	if cfg.DBDriver == config.DBDriverSQLite {
		path := repo.SQLiteFilePath(cfg.DBDSN)
		if path == "" || path == ":memory:" {
			return nil, "", fmt.Errorf("database not found: %s", cfg.DBDSN)
		}
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, "", fmt.Errorf("database not found: %s", path)
			}
			return nil, "", fmt.Errorf("stat database %s: %w", path, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, "", fmt.Errorf("database not found or empty: %s", path)
		}
		if readOnly {
			dsn = "file:" + path + "?mode=ro&_pragma=busy_timeout(5000)"
		}
	}
	r, err := repo.OpenWithOptions(ctx, cfg.DBDriver, dsn, repo.OpenOptions{SkipMigrations: true, ReadOnly: readOnly})
	if err != nil {
		return nil, "", err
	}
	return r, cfg.DBDriver, nil
}

const maxRelativeDays int64 = (1<<63 - 1) / int64(24*time.Hour)

func parseTimeOption(raw string, now time.Time, endOfDay bool) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var t time.Time
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		t = parsed
	} else if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		t = parsed
	} else if parsed, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		if endOfDay {
			parsed = parsed.AddDate(0, 0, 1).Add(-time.Nanosecond)
		}
		t = parsed
	} else if strings.HasSuffix(raw, "d") {
		days, err := strconv.ParseInt(strings.TrimSuffix(raw, "d"), 10, 64)
		if err != nil || days <= 0 || days > maxRelativeDays {
			return nil, fmt.Errorf("invalid time %q (use RFC3339, YYYY-MM-DD, 24h or 7d)", raw)
		}
		t = now.Add(-time.Duration(days) * 24 * time.Hour)
	} else if duration, err := time.ParseDuration(raw); err == nil && duration > 0 {
		t = now.Add(-duration)
	} else {
		return nil, fmt.Errorf("invalid time %q (use RFC3339, YYYY-MM-DD, 24h or 7d)", raw)
	}
	unix := t.Unix()
	return &unix, nil
}

func parseTimeRange(sinceRaw, untilRaw string, now time.Time) (*int64, *int64, error) {
	since, err := parseTimeOption(sinceRaw, now, false)
	if err != nil {
		return nil, nil, fmt.Errorf("--since: %w", err)
	}
	until, err := parseTimeOption(untilRaw, now, true)
	if err != nil {
		return nil, nil, fmt.Errorf("--until: %w", err)
	}
	if since != nil && until != nil && *since > *until {
		return nil, nil, errors.New("--since must not be after --until")
	}
	return since, until, nil
}

func runAuditStats(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit stats", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	sinceRaw := fs.String("since", "", "start time")
	untilRaw := fs.String("until", "", "end time")
	formatRaw := fs.String("format", "table", "output format")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeAuditStatsHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "Run \"xtemp audit stats --help\" for usage.\n")
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	format, err := parseFormat(*formatRaw, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	now := time.Now()
	since, until, err := parseTimeRange(*sinceRaw, *untilRaw, now)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx := context.Background()
	r, driver, err := openAuditRepo(ctx, true)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer r.Close()
	stats, err := r.AuditStats(ctx, since, until, now.Unix())
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if format == "json" {
		out := struct {
			Database string `json:"database"`
			repo.AuditStats
		}{Database: driver, AuditStats: stats}
		if err := json.NewEncoder(stdout).Encode(out); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if err := writeAuditStatsTable(stdout, driver, stats); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func writeAuditStatsTable(w io.Writer, driver string, s repo.AuditStats) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Database: %s\n", driver)
	fmt.Fprintf(&b, "Uploads: %d rows, %s logical\n", s.Uploads, formatBytes(s.UploadBytes))
	fmt.Fprintf(&b, "  active:    %d\n", s.Active)
	fmt.Fprintf(&b, "  expired:   %d\n", s.Expired)
	fmt.Fprintf(&b, "  deleted:   %d\n", s.Deleted)
	fmt.Fprintf(&b, "  mode:      once=%d keep=%d\n", s.OnceCount, s.KeepCount)
	fmt.Fprintf(&b, "  reasons:   downloaded=%d user=%d expired=%d\n", s.DeletedDownloaded, s.DeletedUser, s.DeletedExpired)
	fmt.Fprintf(&b, "Downloads: sum=%d, files_with_downloads=%d\n", s.DownloadTotal, s.FilesWithDownloads)
	fmt.Fprintf(&b, "Blobs: %d rows (active=%d creating=%d purging=%d purged=%d)\n", s.BlobsTotal, s.BlobsActive, s.BlobsCreating, s.BlobsPurging, s.BlobsPurged)
	fmt.Fprintf(&b, "  active_bytes: %s\n", formatBytes(s.BlobActiveBytes))
	fmt.Fprintf(&b, "  creating_bytes: %s\n", formatBytes(s.BlobCreatingBytes))
	fmt.Fprintf(&b, "  purging_bytes: %s\n", formatBytes(s.BlobPurgingBytes))
	fmt.Fprintf(&b, "  purged_bytes: %s\n", formatBytes(s.BlobPurgedBytes))
	_, err := io.WriteString(w, b.String())
	return err
}

func runAuditList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	sinceRaw := fs.String("since", "", "start upload time")
	untilRaw := fs.String("until", "", "end upload time")
	shareID := fs.String("share-id", "", "exact share ID")
	filename := fs.String("filename", "", "filename substring")
	ip := fs.String("ip", "", "uploader IP")
	search := fs.String("search", "", "search text")
	mode := fs.String("mode", "", "once or keep")
	status := fs.String("status", "", "active, expired or deleted")
	reason := fs.String("reason", "", "downloaded, user or expired")
	minSizeRaw := fs.String("min-size", "", "minimum size in bytes")
	maxSizeRaw := fs.String("max-size", "", "maximum size in bytes")
	limit := fs.Int("limit", 50, "maximum rows")
	beforeID := fs.Int64("before-id", 0, "cursor")
	formatRaw := fs.String("format", "table", "output format")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeAuditListHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "Run \"xtemp audit list --help\" for usage.\n")
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	format, err := parseFormat(*formatRaw, true)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if *limit <= 0 || *limit > 1000 {
		fmt.Fprintln(stderr, "--limit must be between 1 and 1000")
		return 2
	}
	if *beforeID < 0 {
		fmt.Fprintln(stderr, "--before-id must not be negative")
		return 2
	}
	modeVal := strings.ToLower(strings.TrimSpace(*mode))
	switch modeVal {
	case "", repo.ModeOnce, repo.ModeKeep:
	default:
		fmt.Fprintln(stderr, "--mode must be once or keep")
		return 2
	}
	statusVal := strings.ToLower(strings.TrimSpace(*status))
	switch statusVal {
	case "", "active", "expired", "deleted":
	default:
		fmt.Fprintln(stderr, "--status must be active, expired or deleted")
		return 2
	}
	reasonVal := strings.ToLower(strings.TrimSpace(*reason))
	switch reasonVal {
	case "", repo.ReasonDownloaded, repo.ReasonUser, repo.ReasonExpired:
	default:
		fmt.Fprintln(stderr, "--reason must be downloaded, user or expired")
		return 2
	}
	minSize, err := parseOptionalSize(*minSizeRaw, "--min-size")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	maxSize, err := parseOptionalSize(*maxSizeRaw, "--max-size")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if minSize != nil && maxSize != nil && *minSize > *maxSize {
		fmt.Fprintln(stderr, "--min-size must not be greater than --max-size")
		return 2
	}
	now := time.Now()
	since, until, err := parseTimeRange(*sinceRaw, *untilRaw, now)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx := context.Background()
	r, _, err := openAuditRepo(ctx, true)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer r.Close()
	rows, err := r.ListUploads(ctx, repo.UploadFilter{
		Since: since, Until: until,
		ShareID: strings.TrimSpace(*shareID), Filename: strings.TrimSpace(*filename),
		IP: strings.TrimSpace(*ip), Search: strings.TrimSpace(*search),
		Mode: modeVal, Status: statusVal, Reason: reasonVal,
		MinSize: minSize, MaxSize: maxSize, BeforeID: *beforeID, Limit: *limit,
	}, now.Unix())
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	views := make([]uploadView, 0, len(rows))
	for i := range rows {
		views = append(views, makeUploadView(&rows[i], now.Unix()))
	}
	switch format {
	case "json":
		if err := json.NewEncoder(stdout).Encode(views); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	case "csv":
		if err := writeUploadsCSV(stdout, views); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	default:
		if err := writeUploadsTable(stdout, views); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	return 0
}

func parseFormat(raw string, allowCSV bool) (string, error) {
	format := strings.ToLower(strings.TrimSpace(raw))
	switch format {
	case "table", "json":
		return format, nil
	case "csv":
		if allowCSV {
			return format, nil
		}
	}
	if allowCSV {
		return "", fmt.Errorf("invalid --format %q (want table, json or csv)", raw)
	}
	return "", fmt.Errorf("invalid --format %q (want table or json)", raw)
}

func parseOptionalSize(raw, flagName string) (*int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return nil, fmt.Errorf("%s must be a non-negative byte count", flagName)
	}
	return &value, nil
}

type uploadView struct {
	ID             int64   `json:"id"`
	ShareID        string  `json:"share_id"`
	Filename       string  `json:"original_filename"`
	Size           int64   `json:"size"`
	Mode           string  `json:"download_mode"`
	Status         string  `json:"status"`
	Reason         *string `json:"delete_reason"`
	ClientIP       string  `json:"client_ip"`
	UserAgent      string  `json:"user_agent"`
	UploadMethod   string  `json:"upload_method"`
	UploadedAt     string  `json:"uploaded_at"`
	ExpiresAt      string  `json:"expires_at"`
	LastDownloadAt *string `json:"last_download_at"`
	DownloadCount  int64   `json:"download_count"`
	DeletedAt      *string `json:"deleted_at"`
	DeleteClientIP *string `json:"delete_client_ip"`
	BlobHash       string  `json:"blob_hash"`
	StorageBackend string  `json:"storage_backend"`
}

func makeUploadView(u *repo.Upload, now int64) uploadView {
	return uploadView{
		ID: u.ID, ShareID: u.ShareID, Filename: u.OriginalFilename,
		Size: u.Size, Mode: u.DownloadMode, Status: repo.UploadStatus(u, now),
		Reason: copyStringPtr(u.DeleteReason), ClientIP: u.ClientIP, UserAgent: u.UserAgent,
		UploadMethod:   u.UploadMethod,
		UploadedAt:     xtemp.FormatTime(time.Unix(u.UploadedAt, 0)),
		ExpiresAt:      xtemp.FormatTime(time.Unix(u.ExpiresAt, 0)),
		LastDownloadAt: timePtrString(u.LastDownloadAt),
		DownloadCount:  u.DownloadCount,
		DeletedAt:      timePtrString(u.DeletedAt),
		DeleteClientIP: copyStringPtr(u.DeleteClientIP),
		BlobHash:       u.BlobHash, StorageBackend: u.StorageBackend,
	}
}

func copyStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	copy := *v
	return &copy
}

func timePtrString(v *int64) *string {
	if v == nil {
		return nil
	}
	s := xtemp.FormatTime(time.Unix(*v, 0))
	return &s
}

func writeUploadsCSV(w io.Writer, views []uploadView) error {
	header := []string{
		"id", "share_id", "original_filename", "size", "download_mode", "status",
		"delete_reason", "client_ip", "user_agent", "upload_method",
		"uploaded_at", "expires_at", "last_download_at", "download_count",
		"deleted_at", "delete_client_ip", "blob_hash", "storage_backend",
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, v := range views {
		record := []string{
			csvSafe(strconv.FormatInt(v.ID, 10)), csvSafe(v.ShareID), csvSafe(v.Filename),
			csvSafe(strconv.FormatInt(v.Size, 10)), csvSafe(v.Mode), csvSafe(v.Status),
			csvSafe(stringValue(v.Reason)), csvSafe(v.ClientIP), csvSafe(v.UserAgent), csvSafe(v.UploadMethod),
			csvSafe(v.UploadedAt), csvSafe(v.ExpiresAt), csvSafe(stringValue(v.LastDownloadAt)),
			csvSafe(strconv.FormatInt(v.DownloadCount, 10)), csvSafe(stringValue(v.DeletedAt)),
			csvSafe(stringValue(v.DeleteClientIP)), csvSafe(v.BlobHash), csvSafe(v.StorageBackend),
		}
		if err := cw.Write(record); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func csvSafe(value string) string {
	if value == "" {
		return value
	}
	if value[0] == '\t' || value[0] == '\r' {
		return "'" + value
	}
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if trimmed == "" {
		return value
	}
	switch trimmed[0] {
	case '=', '+', '-', '@':
		return "'" + value
	}
	return value
}

func stringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func writeUploadsTable(w io.Writer, views []uploadView) error {
	if len(views) == 0 {
		_, err := fmt.Fprintln(w, "No uploads found.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSHARE_ID\tFILENAME\tSIZE\tMODE\tSTATUS\tIP\tUPLOADED_AT\tEXPIRES_AT\tDOWNLOADS\tLAST_DOWNLOAD_AT\tREASON\tDELETE_IP")
	for _, v := range views {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n",
			v.ID, v.ShareID, tableCell(v.Filename, 40), formatBytes(v.Size),
			v.Mode, v.Status, tableCell(v.ClientIP, 39), v.UploadedAt, v.ExpiresAt,
			v.DownloadCount, dashValue(stringValue(v.LastDownloadAt)),
			dashValue(stringValue(v.Reason)), dashValue(stringValue(v.DeleteClientIP)))
	}
	return tw.Flush()
}

func tableCell(value string, maxRunes int) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func dashValue(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func runAuditCleanup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit cleanup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	formatRaw := fs.String("format", "table", "output format")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeAuditCleanupHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "Run \"xtemp audit cleanup --help\" for usage.\n")
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	format, err := parseFormat(*formatRaw, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx := context.Background()
	r, _, err := openAuditRepo(ctx, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer r.Close()
	stats, err := r.CleanupReclaimedUploads(ctx, 500)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if format == "json" {
		out := struct {
			Deleted    int64 `json:"deleted"`
			Expired    int64 `json:"expired"`
			Downloaded int64 `json:"downloaded"`
			User       int64 `json:"user"`
		}{Deleted: stats.Total, Expired: stats.Expired, Downloaded: stats.Downloaded, User: stats.User}
		if err := json.NewEncoder(stdout).Encode(out); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if stats.Total == 0 {
		fmt.Fprintln(stdout, "No fully reclaimed upload history records to clean up.")
		return 0
	}
	fmt.Fprintf(stdout, "Cleanup completed: deleted %d upload history records\n", stats.Total)
	fmt.Fprintf(stdout, "  expired: %d\n", stats.Expired)
	fmt.Fprintf(stdout, "  downloaded: %d\n", stats.Downloaded)
	fmt.Fprintf(stdout, "  user: %d\n", stats.User)
	return 0
}

func formatBytes(size int64) string {
	if size < 0 {
		size = 0
	}
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	value := float64(size)
	i := -1
	for value >= unit && i < len(units)-1 {
		value /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", value, units[i])
}
