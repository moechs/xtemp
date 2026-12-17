// Package config loads runtime configuration from defaults and environment
// variables and exposes mutable settings that may be updated at runtime.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultPort             = 5000
	DefaultStoragePath      = "./store"
	DefaultDBPath           = "./db/xtemp.db"
	DefaultMaxUploadSize    = int64(50 << 20)
	DefaultRetentionSeconds = int64(24 * 3600)
	DefaultCleanupInterval  = int64(3600)
	DefaultPresignExpiry    = int64(600)
	MinPresignExpiry        = int64(60)
	MaxPresignExpiry        = int64(604800)
	DefaultLogLevel         = "info"

	DefaultUploadIdleTimeoutSeconds = int64(60)
	MinUploadIdleTimeoutSeconds     = int64(1)
	MaxUploadIdleTimeoutSeconds     = int64(3600)
	DefaultUploadMaxDurationSeconds = int64(3600)
	MinUploadMaxDurationSeconds     = int64(1)
	MaxUploadMaxDurationSeconds     = int64(86400)
	DefaultMaxConcurrentUploads     = int64(16)
	MinMaxConcurrentUploads         = int64(1)
	MaxMaxConcurrentUploads         = int64(1024)

	MaxUploadSizeLimit        = int64(1) << 40 // 1 TiB
	MaxRetentionSeconds       = int64(10 * 365 * 24 * 60 * 60)
	MaxCleanupIntervalSeconds = int64(365 * 24 * 60 * 60)

	StorageLocal = "local"
	StorageS3    = "s3"
	StorageR2    = "r2"

	DBDriverSQLite   = "sqlite"
	DBDriverMySQL    = "mysql"
	DBDriverPostgres = "postgres"
)

// AuditConfig contains only the database settings needed by read-only/audit
// CLI commands. It does not require or validate storage/S3 configuration.
type AuditConfig struct {
	DBDriver string
	DBDSN    string
}

// Config holds immutable process configuration plus initial values for the
// runtime-mutable settings. Secrets are never logged or serialized.
type Config struct {
	Port int
	Host string

	StorageType   string
	StoragePath   string
	TmpPath       string
	PublicBaseURL string

	UploadIdleTimeout    time.Duration
	UploadMaxDuration    time.Duration
	MaxConcurrentUploads int

	S3Endpoint        string
	S3Region          string
	S3AccessKeyID     string
	S3SecretAccessKey string
	S3BucketName      string
	S3ForcePathStyle  bool
	S3KeyPrefix       string

	DBDriver string
	DBDSN    string

	ClientIPHeader    string
	TrustedProxies    []string
	ConfigAPIPassword string
	LogLevel          string

	runtime *Runtime
}

// Settings is the set of values that can be changed at runtime without a
// restart. They are never persisted.
type Settings struct {
	MaxUploadSize          int64 `json:"max_upload_size"`
	RetentionSeconds       int64 `json:"retention_seconds"`
	CleanupIntervalSeconds int64 `json:"cleanup_interval_seconds"`
	ProxyDownload          bool  `json:"proxy_download"`
	PresignExpirySeconds   int64 `json:"presign_expiry_seconds"`
}

// SettingsPatch is a partial update for Settings.
type SettingsPatch struct {
	MaxUploadSize          *int64 `json:"max_upload_size"`
	RetentionSeconds       *int64 `json:"retention_seconds"`
	CleanupIntervalSeconds *int64 `json:"cleanup_interval_seconds"`
	ProxyDownload          *bool  `json:"proxy_download"`
	PresignExpirySeconds   *int64 `json:"presign_expiry_seconds"`
}

// Runtime stores the hot-updatable settings behind a lock.
type Runtime struct {
	mu sync.RWMutex
	s  Settings
}

func newRuntime(s Settings) *Runtime { return &Runtime{s: s} }

// Snapshot returns a consistent copy of the runtime settings.
func (r *Runtime) Snapshot() Settings {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.s
}

func (r *Runtime) MaxUploadSize() int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.s.MaxUploadSize
}

func (r *Runtime) RetentionSeconds() int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.s.RetentionSeconds
}

func (r *Runtime) CleanupIntervalSeconds() int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.s.CleanupIntervalSeconds
}

func (r *Runtime) ProxyDownload() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.s.ProxyDownload
}

func (r *Runtime) PresignExpirySeconds() int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.s.PresignExpirySeconds
}

// ApplyPatch validates and applies a partial settings update atomically. On
// validation failure no field is changed.
func (r *Runtime) ApplyPatch(p SettingsPatch) (Settings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.s
	if p.MaxUploadSize != nil {
		if *p.MaxUploadSize <= 0 || *p.MaxUploadSize > MaxUploadSizeLimit {
			return r.s, fmt.Errorf("max_upload_size must be between 1 and %d", MaxUploadSizeLimit)
		}
		next.MaxUploadSize = *p.MaxUploadSize
	}
	if p.RetentionSeconds != nil {
		if *p.RetentionSeconds <= 0 || *p.RetentionSeconds > MaxRetentionSeconds {
			return r.s, fmt.Errorf("retention_seconds must be between 1 and %d", MaxRetentionSeconds)
		}
		next.RetentionSeconds = *p.RetentionSeconds
	}
	if p.CleanupIntervalSeconds != nil {
		if *p.CleanupIntervalSeconds <= 0 || *p.CleanupIntervalSeconds > MaxCleanupIntervalSeconds {
			return r.s, fmt.Errorf("cleanup_interval_seconds must be between 1 and %d", MaxCleanupIntervalSeconds)
		}
		next.CleanupIntervalSeconds = *p.CleanupIntervalSeconds
	}
	if p.ProxyDownload != nil {
		next.ProxyDownload = *p.ProxyDownload
	}
	if p.PresignExpirySeconds != nil {
		if *p.PresignExpirySeconds < MinPresignExpiry || *p.PresignExpirySeconds > MaxPresignExpiry {
			return r.s, fmt.Errorf("presign_expiry_seconds must be between %d and %d", MinPresignExpiry, MaxPresignExpiry)
		}
		next.PresignExpirySeconds = *p.PresignExpirySeconds
	}
	r.s = next
	return next, nil
}

// Runtime returns the mutable settings holder.
func (c *Config) Runtime() *Runtime { return c.runtime }

// StorageFamily maps concrete backend names to their storage family so R2 and
// generic S3 (same object-store protocol) are treated as one family.
func StorageFamily(storageType string) string {
	if storageType == StorageLocal {
		return StorageLocal
	}
	return StorageS3
}

// StorageFamily returns the family of the configured backend.
func (c *Config) StorageFamily() string { return StorageFamily(c.StorageType) }

// ListenAddr returns the TCP listen address derived from Host and Port. An
// empty Host binds all interfaces.
func (c *Config) ListenAddr() string {
	port := strconv.Itoa(c.Port)
	if c.Host == "" {
		return ":" + port
	}
	return net.JoinHostPort(c.Host, port)
}

// Load builds a Config from defaults overridden by environment variables.
func Load() (*Config, error) { return LoadFrom(os.Getenv) }

// LoadAudit builds database-only configuration for CLI audit commands.
func LoadAudit() (*AuditConfig, error) { return LoadAuditFrom(os.Getenv) }

// LoadAuditFrom builds database-only configuration using getenv.
func LoadAuditFrom(getenv func(string) string) (*AuditConfig, error) {
	driver, dsn, err := parseDatabaseConfig(getenv)
	if err != nil {
		return nil, err
	}
	return &AuditConfig{DBDriver: driver, DBDSN: dsn}, nil
}

// LoadFrom builds a Config using getenv as the environment lookup.
func LoadFrom(getenv func(string) string) (*Config, error) {
	cfg := &Config{
		Port:             DefaultPort,
		StorageType:      StorageLocal,
		StoragePath:      DefaultStoragePath,
		S3Region:         "auto",
		S3ForcePathStyle: true,
		DBDriver:         DBDriverSQLite,
		LogLevel:         DefaultLogLevel,
		TrustedProxies:   []string{"127.0.0.1", "::1"},
	}
	initial := Settings{
		MaxUploadSize:          DefaultMaxUploadSize,
		RetentionSeconds:       DefaultRetentionSeconds,
		CleanupIntervalSeconds: DefaultCleanupInterval,
		ProxyDownload:          true,
		PresignExpirySeconds:   DefaultPresignExpiry,
	}

	if v := strings.TrimSpace(envValue(getenv, "XTEMP_PORT", "PORT")); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid XTEMP_PORT value %q", v)
		}
		cfg.Port = p
	}
	if v := strings.TrimSpace(envValue(getenv, "XTEMP_HOST", "")); v != "" {
		ip := net.ParseIP(v)
		if ip == nil {
			return nil, fmt.Errorf("invalid XTEMP_HOST value %q", v)
		}
		cfg.Host = ip.String()
	}
	if v := strings.TrimSpace(getenv("XTEMP_STORAGE_PATH")); v != "" {
		cfg.StoragePath = filepath.Clean(v)
	}
	if v := strings.TrimSpace(getenv("XTEMP_PUBLIC_BASE_URL")); v != "" {
		parsed, err := url.Parse(v)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("invalid XTEMP_PUBLIC_BASE_URL %q", v)
		}
		cfg.PublicBaseURL = strings.TrimRight(v, "/")
	}
	if v := strings.ToLower(strings.TrimSpace(envValue(getenv, "XTEMP_STORAGE_TYPE", "STORAGE_TYPE"))); v != "" {
		switch v {
		case StorageLocal, StorageS3, StorageR2:
			cfg.StorageType = v
		default:
			return nil, fmt.Errorf("invalid XTEMP_STORAGE_TYPE %q", v)
		}
	}

	var err error
	if initial.MaxUploadSize, err = envInt64(getenv, "XTEMP_MAX_UPLOAD_SIZE", "MAX_UPLOAD_SIZE", initial.MaxUploadSize, 1, MaxUploadSizeLimit); err != nil {
		return nil, err
	}
	if initial.RetentionSeconds, err = envInt64(getenv, "XTEMP_RETENTION_SECONDS", "", initial.RetentionSeconds, 1, MaxRetentionSeconds); err != nil {
		return nil, err
	}
	if initial.CleanupIntervalSeconds, err = envInt64(getenv, "XTEMP_CLEANUP_INTERVAL_SECONDS", "", initial.CleanupIntervalSeconds, 1, MaxCleanupIntervalSeconds); err != nil {
		return nil, err
	}
	if initial.PresignExpirySeconds, err = envInt64(getenv, "XTEMP_S3_PRESIGN_EXPIRY_SECONDS", "S3_PRESIGN_EXPIRY_SECONDS", initial.PresignExpirySeconds, MinPresignExpiry, MaxPresignExpiry); err != nil {
		return nil, err
	}

	idleSeconds, err := envInt64(getenv, "XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS", "", DefaultUploadIdleTimeoutSeconds, MinUploadIdleTimeoutSeconds, MaxUploadIdleTimeoutSeconds)
	if err != nil {
		return nil, err
	}
	cfg.UploadIdleTimeout = time.Duration(idleSeconds) * time.Second
	maxDurationSeconds, err := envInt64(getenv, "XTEMP_UPLOAD_MAX_DURATION_SECONDS", "", DefaultUploadMaxDurationSeconds, MinUploadMaxDurationSeconds, MaxUploadMaxDurationSeconds)
	if err != nil {
		return nil, err
	}
	cfg.UploadMaxDuration = time.Duration(maxDurationSeconds) * time.Second
	maxConcurrentUploads, err := envInt64(getenv, "XTEMP_MAX_CONCURRENT_UPLOADS", "", DefaultMaxConcurrentUploads, MinMaxConcurrentUploads, MaxMaxConcurrentUploads)
	if err != nil {
		return nil, err
	}
	cfg.MaxConcurrentUploads = int(maxConcurrentUploads)
	if v := strings.TrimSpace(envValue(getenv, "XTEMP_S3_PROXY_DOWNLOAD", "S3_PROXY_DOWNLOAD")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid XTEMP_S3_PROXY_DOWNLOAD value %q", v)
		}
		initial.ProxyDownload = b
	}
	if v := strings.TrimSpace(envValue(getenv, "XTEMP_S3_FORCE_PATH_STYLE", "S3_FORCE_PATH_STYLE")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("invalid XTEMP_S3_FORCE_PATH_STYLE value %q", v)
		}
		cfg.S3ForcePathStyle = b
	}

	cfg.S3Endpoint = strings.TrimSpace(envValue(getenv, "XTEMP_S3_ENDPOINT", "S3_ENDPOINT"))
	cfg.S3Region = strings.TrimSpace(envValue(getenv, "XTEMP_S3_REGION", "S3_REGION"))
	if cfg.S3Region == "" {
		cfg.S3Region = "auto"
	}
	cfg.S3AccessKeyID = envValue(getenv, "XTEMP_S3_ACCESS_KEY_ID", "S3_ACCESS_KEY_ID")
	cfg.S3SecretAccessKey = envValue(getenv, "XTEMP_S3_SECRET_ACCESS_KEY", "S3_SECRET_ACCESS_KEY")
	cfg.S3BucketName = strings.TrimSpace(envValue(getenv, "XTEMP_S3_BUCKET_NAME", "S3_BUCKET_NAME"))
	cfg.S3KeyPrefix = strings.Trim(strings.TrimSpace(envValue(getenv, "XTEMP_S3_KEY_PREFIX", "S3_KEY_PREFIX")), "/")

	if err := resolveStorage(cfg, getenv); err != nil {
		return nil, err
	}

	cfg.TmpPath = strings.TrimSpace(getenv("XTEMP_TMP_PATH"))
	if cfg.TmpPath == "" {
		if cfg.StorageType == StorageLocal {
			cfg.TmpPath = filepath.Join(cfg.StoragePath, ".tmp")
		} else {
			cfg.TmpPath = filepath.Join(os.TempDir(), "xtemp")
		}
	}
	cfg.TmpPath = filepath.Clean(cfg.TmpPath)

	driver, dsn, err := parseDatabaseConfig(getenv)
	if err != nil {
		return nil, err
	}
	cfg.DBDriver = driver
	cfg.DBDSN = dsn

	cfg.ClientIPHeader = strings.TrimSpace(getenv("XTEMP_CLIENT_IP_HEADER"))
	cfg.ConfigAPIPassword = getenv("XTEMP_CONFIG_API_PASSWORD")

	if v := strings.ToLower(strings.TrimSpace(getenv("XTEMP_LOG_LEVEL"))); v != "" {
		switch v {
		case "debug", "info", "warn", "error":
			cfg.LogLevel = v
		default:
			return nil, fmt.Errorf("invalid XTEMP_LOG_LEVEL %q", v)
		}
	}
	if v := strings.TrimSpace(envValue(getenv, "XTEMP_TRUSTED_PROXIES", "TRUSTED_PROXIES")); v != "" {
		proxies, err := parseTrustedProxies(v)
		if err != nil {
			return nil, err
		}
		if len(proxies) > 0 {
			cfg.TrustedProxies = proxies
		}
	}

	cfg.runtime = newRuntime(initial)
	return cfg, nil
}

func parseDatabaseConfig(getenv func(string) string) (string, string, error) {
	driver := strings.ToLower(strings.TrimSpace(getenv("XTEMP_DB_DRIVER")))
	if driver == "" {
		driver = DBDriverSQLite
	}
	switch driver {
	case DBDriverSQLite, DBDriverMySQL, DBDriverPostgres:
	default:
		return "", "", fmt.Errorf("invalid XTEMP_DB_DRIVER %q", driver)
	}
	dsn := strings.TrimSpace(getenv("XTEMP_DB_DSN"))
	if driver == DBDriverSQLite && dsn == "" {
		dbPath := strings.TrimSpace(getenv("XTEMP_DB_PATH"))
		if dbPath == "" {
			dbPath = DefaultDBPath
		}
		dsn = "file:" + filepath.Clean(dbPath) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	}
	if driver != DBDriverSQLite && dsn == "" {
		return "", "", fmt.Errorf("XTEMP_DB_DSN is required for driver %s", driver)
	}
	return driver, dsn, nil
}

// envValue returns the canonical XTEMP_ variable when it is set and
// non-empty, otherwise the legacy variable for backward compatibility.
func envValue(getenv func(string) string, name, legacy string) string {
	if v := getenv(name); strings.TrimSpace(v) != "" {
		return v
	}
	if legacy != "" {
		if v := getenv(legacy); strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func validateEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("invalid S3 endpoint %q", raw)
	}
	return nil
}

func resolveStorage(cfg *Config, getenv func(string) string) error {
	switch cfg.StorageType {
	case StorageLocal:
		return nil
	case StorageS3:
		if cfg.S3Endpoint == "" || cfg.S3AccessKeyID == "" || cfg.S3SecretAccessKey == "" || cfg.S3BucketName == "" {
			return errors.New("XTEMP_STORAGE_TYPE=s3 requires XTEMP_S3_ENDPOINT, XTEMP_S3_ACCESS_KEY_ID, XTEMP_S3_SECRET_ACCESS_KEY and XTEMP_S3_BUCKET_NAME")
		}
		if err := validateEndpoint(cfg.S3Endpoint); err != nil {
			return err
		}
		return nil
	case StorageR2:
		if cfg.S3AccessKeyID == "" {
			cfg.S3AccessKeyID = envValue(getenv, "XTEMP_R2_ACCESS_KEY_ID", "R2_ACCESS_KEY_ID")
		}
		if cfg.S3SecretAccessKey == "" {
			cfg.S3SecretAccessKey = envValue(getenv, "XTEMP_R2_SECRET_ACCESS_KEY", "R2_SECRET_ACCESS_KEY")
		}
		if cfg.S3BucketName == "" {
			cfg.S3BucketName = strings.TrimSpace(envValue(getenv, "XTEMP_R2_BUCKET_NAME", "R2_BUCKET_NAME"))
		}
		if cfg.S3Endpoint == "" {
			account := strings.TrimSpace(envValue(getenv, "XTEMP_R2_ACCOUNT_ID", "R2_ACCOUNT_ID"))
			if account == "" {
				return errors.New("XTEMP_STORAGE_TYPE=r2 requires XTEMP_R2_ACCOUNT_ID or XTEMP_S3_ENDPOINT")
			}
			cfg.S3Endpoint = fmt.Sprintf("https://%s.r2.cloudflarestorage.com", account)
		}
		if cfg.S3AccessKeyID == "" || cfg.S3SecretAccessKey == "" || cfg.S3BucketName == "" {
			return errors.New("XTEMP_STORAGE_TYPE=r2 requires access key, secret key and bucket name")
		}
		if err := validateEndpoint(cfg.S3Endpoint); err != nil {
			return err
		}
		if strings.TrimSpace(envValue(getenv, "XTEMP_S3_REGION", "S3_REGION")) == "" {
			cfg.S3Region = "auto"
		}
		return nil
	}
	return fmt.Errorf("unsupported XTEMP_STORAGE_TYPE %q", cfg.StorageType)
}

func envInt64(getenv func(string) string, name, legacy string, def, min, max int64) (int64, error) {
	v := strings.TrimSpace(envValue(getenv, name, legacy))
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s value %q", name, v)
	}
	if n < min || (max > 0 && n > max) {
		return 0, fmt.Errorf("out of range %s value %q", name, v)
	}
	return n, nil
}

func parseTrustedProxies(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(p); err == nil {
			out = append(out, p)
			continue
		}
		if ip := net.ParseIP(p); ip != nil {
			out = append(out, p)
			continue
		}
		return nil, fmt.Errorf("invalid XTEMP_TRUSTED_PROXIES entry %q", p)
	}
	return out, nil
}
