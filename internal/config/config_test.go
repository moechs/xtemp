package config

import (
	"strconv"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 5000 || cfg.StorageType != StorageLocal || cfg.DBDriver != DBDriverSQLite {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.StoragePath != DefaultStoragePath || cfg.TmpPath != "store/.tmp" {
		t.Fatalf("unexpected default paths: storage=%q tmp=%q", cfg.StoragePath, cfg.TmpPath)
	}
	s := cfg.Runtime().Snapshot()
	if s.MaxUploadSize != DefaultMaxUploadSize || s.RetentionSeconds != DefaultRetentionSeconds || !s.ProxyDownload {
		t.Fatalf("unexpected runtime defaults: %+v", s)
	}
	if cfg.ClientIPHeader != "" {
		t.Fatalf("default client ip header = %q, want empty", cfg.ClientIPHeader)
	}

	if cfg.UploadIdleTimeout != 60*time.Second || cfg.UploadMaxDuration != 3600*time.Second || cfg.MaxConcurrentUploads != 16 {
		t.Fatalf("unexpected upload limits defaults: idle=%v max=%v concurrent=%d", cfg.UploadIdleTimeout, cfg.UploadMaxDuration, cfg.MaxConcurrentUploads)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != "127.0.0.1" || cfg.TrustedProxies[1] != "::1" {
		t.Fatalf("default trusted proxies = %v, want loopback only", cfg.TrustedProxies)
	}
	if cfg.Host != "" || cfg.ListenAddr() != ":5000" {
		t.Fatalf("default listen host = %q addr = %q, want all interfaces on :5000", cfg.Host, cfg.ListenAddr())
	}
}

func TestHostBinding(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"XTEMP_HOST": "127.0.0.1", "XTEMP_PORT": "5800"}, "127.0.0.1:5800"},
		{map[string]string{"XTEMP_HOST": "::1", "XTEMP_PORT": "5800"}, "[::1]:5800"},
		{map[string]string{"XTEMP_HOST": "0.0.0.0"}, "0.0.0.0:5000"},
		{map[string]string{"XTEMP_PORT": "5800"}, ":5800"},
	}
	for _, tc := range cases {
		cfg, err := LoadFrom(envMap(tc.env))
		if err != nil {
			t.Fatalf("LoadFrom(%v) error: %v", tc.env, err)
		}
		if got := cfg.ListenAddr(); got != tc.want {
			t.Fatalf("LoadFrom(%v) listen addr = %q, want %q", tc.env, got, tc.want)
		}
	}
	for _, bad := range []string{"localhost", "127.0.0.1:5000", "not-an-ip"} {
		if _, err := LoadFrom(envMap(map[string]string{"XTEMP_HOST": bad})); err == nil {
			t.Fatalf("XTEMP_HOST=%q unexpectedly accepted", bad)
		}
	}
}

func TestCanonicalEnvPrefixPrecedence(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{
		"XTEMP_PORT":                      "6000",
		"PORT":                            "7000",
		"XTEMP_MAX_UPLOAD_SIZE":           "2048",
		"MAX_UPLOAD_SIZE":                 "4096",
		"XTEMP_STORAGE_TYPE":              "s3",
		"STORAGE_TYPE":                    "local",
		"XTEMP_S3_ENDPOINT":               "http://new-minio:9000",
		"S3_ENDPOINT":                     "http://old-minio:9000",
		"XTEMP_S3_REGION":                 "us-east-1",
		"S3_REGION":                       "eu-west-1",
		"XTEMP_S3_ACCESS_KEY_ID":          "new-access",
		"S3_ACCESS_KEY_ID":                "old-access",
		"XTEMP_S3_SECRET_ACCESS_KEY":      "new-secret",
		"S3_SECRET_ACCESS_KEY":            "old-secret",
		"XTEMP_S3_BUCKET_NAME":            "new-bucket",
		"S3_BUCKET_NAME":                  "old-bucket",
		"XTEMP_S3_FORCE_PATH_STYLE":       "false",
		"S3_FORCE_PATH_STYLE":             "true",
		"XTEMP_S3_KEY_PREFIX":             "new-prefix",
		"S3_KEY_PREFIX":                   "old-prefix",
		"XTEMP_S3_PROXY_DOWNLOAD":         "false",
		"S3_PROXY_DOWNLOAD":               "true",
		"XTEMP_S3_PRESIGN_EXPIRY_SECONDS": "120",
		"S3_PRESIGN_EXPIRY_SECONDS":       "600",
		"XTEMP_TRUSTED_PROXIES":           "10.0.0.0/8",
		"TRUSTED_PROXIES":                 "192.168.0.0/16",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 6000 || cfg.StorageType != StorageS3 || cfg.S3Endpoint != "http://new-minio:9000" ||
		cfg.S3Region != "us-east-1" || cfg.S3AccessKeyID != "new-access" || cfg.S3SecretAccessKey != "new-secret" ||
		cfg.S3BucketName != "new-bucket" || cfg.S3ForcePathStyle || cfg.S3KeyPrefix != "new-prefix" {
		t.Fatalf("canonical env values not applied: %+v", cfg)
	}
	rt := cfg.Runtime().Snapshot()
	if rt.MaxUploadSize != 2048 || rt.ProxyDownload || rt.PresignExpirySeconds != 120 {
		t.Fatalf("canonical runtime env values not applied: %+v", rt)
	}
	if len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0] != "10.0.0.0/8" {
		t.Fatalf("canonical trusted proxies not applied: %v", cfg.TrustedProxies)
	}
}

func TestCanonicalR2Env(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{
		"XTEMP_STORAGE_TYPE":         "r2",
		"R2_ACCOUNT_ID":              "oldacct",
		"XTEMP_R2_ACCOUNT_ID":        "newacct",
		"R2_ACCESS_KEY_ID":           "oldkey",
		"XTEMP_R2_ACCESS_KEY_ID":     "newkey",
		"R2_SECRET_ACCESS_KEY":       "oldsecret",
		"XTEMP_R2_SECRET_ACCESS_KEY": "newsecret",
		"R2_BUCKET_NAME":             "oldbucket",
		"XTEMP_R2_BUCKET_NAME":       "newbucket",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.S3Endpoint != "https://newacct.r2.cloudflarestorage.com" || cfg.S3AccessKeyID != "newkey" ||
		cfg.S3SecretAccessKey != "newsecret" || cfg.S3BucketName != "newbucket" {
		t.Fatalf("unexpected canonical r2 mapping: %+v", cfg)
	}
}

func TestEnvOverridesAndRuntimePatch(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{
		"PORT":                           "8080",
		"MAX_UPLOAD_SIZE":                "1024",
		"XTEMP_RETENTION_SECONDS":        "120",
		"XTEMP_CLEANUP_INTERVAL_SECONDS": "30",
		"XTEMP_CLIENT_IP_HEADER":         "X-Forwarded-For",
		"S3_PROXY_DOWNLOAD":              "false",
		"S3_PRESIGN_EXPIRY_SECONDS":      "120",
		"XTEMP_LOG_LEVEL":                "debug",
		"XTEMP_PUBLIC_BASE_URL":          "https://files.example.com/",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 8080 || cfg.ClientIPHeader != "X-Forwarded-For" || cfg.PublicBaseURL != "https://files.example.com" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	rt := cfg.Runtime()
	if rt.MaxUploadSize() != 1024 || rt.ProxyDownload() || rt.PresignExpirySeconds() != 120 {
		t.Fatalf("unexpected runtime: %+v", rt.Snapshot())
	}
	newMax := int64(2048)
	newRet := int64(300)
	if _, err := rt.ApplyPatch(SettingsPatch{MaxUploadSize: &newMax, RetentionSeconds: &newRet}); err != nil {
		t.Fatal(err)
	}
	if rt.MaxUploadSize() != 2048 || rt.RetentionSeconds() != 300 {
		t.Fatalf("patch not applied: %+v", rt.Snapshot())
	}
	bad := int64(-1)
	if _, err := rt.ApplyPatch(SettingsPatch{MaxUploadSize: &bad}); err == nil {
		t.Fatal("expected validation error")
	}
	if rt.MaxUploadSize() != 2048 {
		t.Fatal("failed patch must not mutate settings")
	}
	badPresign := int64(10)
	if _, err := rt.ApplyPatch(SettingsPatch{PresignExpirySeconds: &badPresign}); err == nil {
		t.Fatal("expected presign range error")
	}
}

func TestR2AliasAndValidation(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{
		"STORAGE_TYPE":         "r2",
		"R2_ACCOUNT_ID":        "acct123",
		"R2_ACCESS_KEY_ID":     "key",
		"R2_SECRET_ACCESS_KEY": "secret",
		"R2_BUCKET_NAME":       "bucket",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.S3Endpoint != "https://acct123.r2.cloudflarestorage.com" || cfg.S3AccessKeyID != "key" || cfg.S3BucketName != "bucket" {
		t.Fatalf("unexpected r2 mapping: %+v", cfg)
	}
	if _, err := LoadFrom(envMap(map[string]string{"STORAGE_TYPE": "s3"})); err == nil {
		t.Fatal("expected error for incomplete s3 config")
	}
	if _, err := LoadFrom(envMap(map[string]string{"XTEMP_DB_DRIVER": "mysql"})); err == nil {
		t.Fatal("expected error for missing mysql dsn")
	}
	if _, err := LoadFrom(envMap(map[string]string{"PORT": "99999"})); err == nil {
		t.Fatal("expected invalid port error")
	}
}

func TestSQLiteDSNDefaultsToDBPath(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{"XTEMP_STORAGE_PATH": "/tmp/xtemp-test"}))
	if err != nil {
		t.Fatal(err)
	}
	want := "file:db/xtemp.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	if cfg.DBDSN != want {
		t.Fatalf("dsn = %q, want %q", cfg.DBDSN, want)
	}
	cfg, err = LoadFrom(envMap(map[string]string{"XTEMP_DB_PATH": "/tmp/custom/xtemp.db"}))
	if err != nil {
		t.Fatal(err)
	}
	if want := "file:/tmp/custom/xtemp.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"; cfg.DBDSN != want {
		t.Fatalf("custom dsn = %q, want %q", cfg.DBDSN, want)
	}
}

func TestURLValidation(t *testing.T) {
	bad := []map[string]string{
		{"XTEMP_PUBLIC_BASE_URL": "files.example.com"},
		{"XTEMP_PUBLIC_BASE_URL": "ftp://files.example.com"},
		{"STORAGE_TYPE": "s3", "S3_ENDPOINT": "not-a-url", "S3_ACCESS_KEY_ID": "k", "S3_SECRET_ACCESS_KEY": "s", "S3_BUCKET_NAME": "b"},
	}
	for _, env := range bad {
		if _, err := LoadFrom(envMap(env)); err == nil {
			t.Fatalf("expected validation error for %v", env)
		}
	}
	cfg, err := LoadFrom(envMap(map[string]string{
		"STORAGE_TYPE": "s3", "S3_ENDPOINT": "http://minio:9000/", "S3_ACCESS_KEY_ID": "k", "S3_SECRET_ACCESS_KEY": "s", "S3_BUCKET_NAME": "b",
	}))
	if err != nil || cfg.S3Endpoint == "" {
		t.Fatalf("valid s3 config rejected: %v", err)
	}
}

func TestStorageFamily(t *testing.T) {
	if StorageFamily(StorageLocal) != StorageLocal {
		t.Fatal("local family mismatch")
	}
	if StorageFamily(StorageR2) != StorageS3 || StorageFamily(StorageS3) != StorageS3 {
		t.Fatal("r2 and s3 must share the object storage family")
	}
}

func TestRuntimeBounds(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value string
	}{
		{"XTEMP_MAX_UPLOAD_SIZE", strconv.FormatInt(MaxUploadSizeLimit+1, 10)},
		{"XTEMP_RETENTION_SECONDS", strconv.FormatInt(MaxRetentionSeconds+1, 10)},
		{"XTEMP_CLEANUP_INTERVAL_SECONDS", strconv.FormatInt(MaxCleanupIntervalSeconds+1, 10)},
	} {
		if _, err := LoadFrom(envMap(map[string]string{tc.key: tc.value})); err == nil {
			t.Fatalf("%s above limit must fail", tc.key)
		}
	}
	cfg, err := LoadFrom(envMap(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	rt := cfg.Runtime()
	tooLarge := MaxUploadSizeLimit + 1
	if _, err := rt.ApplyPatch(SettingsPatch{MaxUploadSize: &tooLarge}); err == nil {
		t.Fatal("max_upload_size above limit must fail")
	}
	tooLong := MaxRetentionSeconds + 1
	if _, err := rt.ApplyPatch(SettingsPatch{RetentionSeconds: &tooLong}); err == nil {
		t.Fatal("retention_seconds above limit must fail")
	}
	tooFrequent := MaxCleanupIntervalSeconds + 1
	if _, err := rt.ApplyPatch(SettingsPatch{CleanupIntervalSeconds: &tooFrequent}); err == nil {
		t.Fatal("cleanup_interval_seconds above limit must fail")
	}
}

func TestUploadLimitsConfig(t *testing.T) {
	cfg, err := LoadFrom(envMap(map[string]string{
		"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "120",
		"XTEMP_UPLOAD_MAX_DURATION_SECONDS": "300",
		"XTEMP_MAX_CONCURRENT_UPLOADS":      "4",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UploadIdleTimeout != 120*time.Second || cfg.UploadMaxDuration != 300*time.Second || cfg.MaxConcurrentUploads != 4 {
		t.Fatalf("upload limits = %v/%v/%d, want 120s/300s/4", cfg.UploadIdleTimeout, cfg.UploadMaxDuration, cfg.MaxConcurrentUploads)
	}
	for _, env := range []map[string]string{
		{"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "0"},
		{"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "3601"},
		{"XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS": "abc"},
		{"XTEMP_UPLOAD_MAX_DURATION_SECONDS": "0"},
		{"XTEMP_UPLOAD_MAX_DURATION_SECONDS": "86401"},
		{"XTEMP_UPLOAD_MAX_DURATION_SECONDS": "abc"},
		{"XTEMP_MAX_CONCURRENT_UPLOADS": "0"},
		{"XTEMP_MAX_CONCURRENT_UPLOADS": "1025"},
	} {
		if _, err := LoadFrom(envMap(env)); err == nil {
			t.Fatalf("env %v unexpectedly accepted", env)
		}
	}
}
