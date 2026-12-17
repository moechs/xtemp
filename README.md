# XTemp File Hub

## Overview

XTemp is a small self-hosted temporary file sharing service built around one
simple workflow:

```sh
curl -T example.txt https://your-server.example/
```

Uploads are anonymous, links are unguessable, expired files are removed
automatically and every upload is recorded for auditing with logical deletes.
Content is stored once per SHA-256 hash, so duplicate uploads never waste disk
or object storage space.

## Fork Notice

This repository is a fork of
[anonsaber/xtemp](https://github.com/anonsaber/xtemp) by Emiya, rewritten from
scratch. The original MIT license and copyright notice
(`Copyright (c) 2025 Emiya`) are preserved in [LICENSE](LICENSE).

## Features

- Anonymous uploads with `curl -T` (raw `PUT`), multipart `POST`, or the bundled web UI.
- Two share modes:
  - **once** (default): `PUT /<filename>` and `POST /`. The link works once; after the first download request the share is logically deleted.
  - **keep**: `PUT /upload/<filename>`, `/keep/<filename>` and their `POST` counterparts. The link can be downloaded repeatedly until it expires and the response includes the delete URL and expiry time.
- Content-addressed storage: SHA-256 hash deduplicates physical blobs while each upload gets its own random `share_id`, filename and audit record.
- Storage backends: local filesystem (default), Cloudflare R2, MinIO, RustFS or any S3-compatible endpoint.
- Database backends: SQLite (default), MySQL, PostgreSQL. Schema migrations run on startup.
- Audit trail: uploader IP, upload time, expiry snapshot, download count, last download time, storage backend, content hash, logical delete reason and deleting IP stay in the database until explicitly trimmed by `xtemp audit cleanup`.
- Background cleanup worker: expires uploads from the database, reclaims unreferenced blobs and removes stale temporary files without scanning or deleting unknown storage files.
- Proxy or presigned downloads: stream bytes through the service (default) or redirect to a freshly signed S3 URL. Upload response URLs always stay on the configured XTemp domain.
- Every download is served as `application/octet-stream` with an attachment disposition and `X-Content-Type-Options: nosniff`.
- Runtime settings API (memory only, no persistence) protected with a bearer password.
- Single binary with embedded web assets, structured logs, graceful shutdown, health and readiness probes, non-root container image.
- Local-only audit CLI (`xtemp audit`) for database statistics, filtered upload lists with CSV/JSON output, and cleanup of fully reclaimed upload history records.
- Build version metadata (`xtemp version`) injected at build time and exposed through OCI image labels.

## Usage

### Web interface

Open the service URL, click **I Understand and Agree** to acknowledge the
terms, then drop a file onto the upload area or click it to pick one. Web uploads
use `POST /upload` (keep semantics).

- The interface is bilingual (English and Chinese). The language follows the
  browser preference, and the switch in the header overrides it for later visits.
- The upload button reads **Choose File** until a file is selected, then
  **Start Upload**, so it never opens an error for a missing selection.
- Progress is shown in three phases: transfer, server-side processing and the
  final result. A failed upload reports the reason in the interface language and
  offers a retry button; a `503` retry button counts down the `Retry-After` value.
  Retries are never automatic.
- The result view shows the filename, the uploaded size, the expiry time in the
  reader's locale, a QR code, and download, copy-link and delete actions. Deleting
  asks for confirmation in a dialog; **Return to Home** starts another upload.

### Command line

```sh
# Default one-time download (curl appends the local filename automatically)
curl -T example.txt http://localhost:5000

# Same with multipart POST
curl -X POST -F "file=@example.txt" http://localhost:5000/

# Keep mode (recommended /upload path): repeatable downloads, delete command and expiry
curl -T example.txt http://localhost:5000/upload/

# Keep mode on the alternative path
curl -T example.txt http://localhost:5000/keep/

# Multipart keep mode
curl -X POST -F "file=@example.txt" http://localhost:5000/upload
curl -X POST -F "file=@example.txt" http://localhost:5000/keep

# Download
curl -OJ http://localhost:5000/<share_id>/<filename>

# Delete (logical)
curl -f -X DELETE http://localhost:5000/<share_id>/<filename>
```

`PUT /upload` (or `/keep`) without a filename returns `400` and asks for the
reserved path plus a filename (`PUT /upload/<filename>` or `PUT /upload/` with
curl appending the filename). Nested paths are not accepted; filenames are
single path segments.

Responses are JSON by default. Requests with `?format=text`, `Accept: text/plain`
(preferred over JSON by quality value) or a `curl`/`wget` user agent receive a
plain-text response (errors and DELETE successes follow the same negotiation);
an explicit `Accept: application/json` (or `?format=json`) forces JSON even for
`curl`.

A `curl -T` text response looks like:

```text

✔ Success - uploaded example.txt (123 B)
  Expires after 1 download or on 2026-12-16 10:30 +08:00, whichever comes first

Download (run one):
  wget 'https://your-server.example/<share_id>/example.txt'
  curl -fLO --no-clobber 'https://your-server.example/<share_id>/example.txt'

QR Code:
  https://your-server.example/qr/<share_id>/example.txt

```

Keep-mode responses use `Download:` and include a `Delete:` block with
`curl -f -X DELETE '...'`; downloads remain repeatable until expiry. The
download curl command uses `--no-clobber`, available since curl 7.83.0; older
curl versions can use the wget command instead. Generated QR codes are served as PNG
images at `GET /qr/<share_id>/<filename>` for active shares; generating a QR
code does not consume a one-time share, while downloading through its target URL
does.

### Response examples

Once mode (`POST /` or `PUT /<filename>`):

```json
{
  "code": 0,
  "message": "File uploaded successfully",
  "id": "<share_id>",
  "filepath": "example.txt",
  "url": "https://your-server.example/<share_id>/example.txt",
  "qr_url": "https://your-server.example/qr/<share_id>/example.txt",
  "size": 123,
  "download_mode": "once",
  "notice": "This link can be downloaded only once. It will be removed automatically after the first download."
}
```

Keep mode (`/upload`, `/keep`):

```json
{
  "code": 0,
  "message": "File uploaded successfully",
  "id": "<share_id>",
  "filepath": "example.txt",
  "url": "https://your-server.example/<share_id>/example.txt",
  "qr_url": "https://your-server.example/qr/<share_id>/example.txt",
  "delete_url": "https://your-server.example/<share_id>/example.txt",
  "delete_command": "curl -f -X DELETE 'https://your-server.example/<share_id>/example.txt'",
  "size": 123,
  "download_mode": "keep",
  "expires_at": "2026-12-16T10:30:00+08:00"
}
```

Expiry timestamps are RFC3339 with an explicit offset. They use the process
timezone (`TZ` if set, for example `TZ=Asia/Shanghai`).

All JSON responses include `code` and `message`. `code` is `0` for successful
responses; on errors it is the non-zero HTTP status code and `message` contains
the error description.

### HTTP endpoints

| Method | Path | Purpose |
|---|---|---|
| `PUT` | `/{filename}` | One-time upload |
| `PUT` | `/upload/{filename}`, `/keep/{filename}` | Keep upload |
| `POST` | `/`, `/upload`, `/keep` | Multipart upload (once, keep, keep) |
| `GET` | `/{share_id}/{filename}` | Download, with `Range`, `If-None-Match` and `HEAD` |
| `DELETE` | `/{share_id}/{filename}` | Logical delete |
| `GET` | `/qr/{share_id}/{filename}` | QR code PNG for an active share |
| `GET` | `/` | Embedded web UI |
| `GET` | `/static/{name}` | Embedded CSS, JavaScript and icons |
| `GET` | `/favicon.ico` | Empty `204`, so browsers stop requesting an icon |
| `GET` | `/healthz` | Liveness; `200` while the process serves requests |
| `GET` | `/readyz` | Readiness; `200` when the database and storage respond, else `503` |
| `GET` | `/config/max_upload_size` | Public upload size limit used by the web UI |
| `GET` | `/config/retention_policy` | Public retention, storage and presign summary |
| `GET` | `/config/settings` | Admin settings (bearer password) |
| `PATCH` | `/config/settings` | Admin settings update (bearer password) |

`/healthz` answers without touching the database or storage, so it is safe as a
container liveness probe. `/readyz` pings both with a two-second timeout and is
the right target for a readiness probe or load balancer.

## Security model

- Anonymous by design: whoever holds a share URL can download it and can
  logically delete the active share with a DELETE request (keep-mode responses
  include the delete command). Share IDs contain 80 bits of entropy.
- Downloads never render inline: responses always use
  `Content-Type: application/octet-stream`, `Content-Disposition: attachment`
  and `nosniff`, regardless of the uploaded filename or request content type.
- No user-supplied value is used in storage paths. Storage keys are derived from
  the database-recorded SHA-256 hash only.
- Logical deletes only affect one share record. Physical blobs are removed by
  the cleanup worker after the last active share referencing them is gone.
- Client IP for audit uses the direct connection address by default. Set
  `XTEMP_CLIENT_IP_HEADER=X-Forwarded-For` (or another header) behind a trusted
  reverse proxy; the header is only read when the connection comes from an
  address listed in `XTEMP_TRUSTED_PROXIES`, otherwise the direct address is used.
  Header chains are resolved right-to-left while skipping trusted proxy addresses;
  `XTEMP_TRUSTED_PROXIES` defaults to loopback only (`127.0.0.1`, `::1`); keep
  it limited to the actual reverse proxy addresses (or CIDRs).
- Every response carries `X-Content-Type-Options: nosniff`, `X-Frame-Options:
  DENY`, `Referrer-Policy: no-referrer`, `Permissions-Policy: camera=(),
  microphone=(), geolocation=()` and a Content Security Policy that allows only
  same-origin scripts and styles (`default-src 'self'; script-src 'self';
  style-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none';
  frame-ancestors 'none'`). The embedded UI therefore ships no inline scripts,
  inline styles or third-party assets.
- The admin configuration API is disabled unless `XTEMP_CONFIG_API_PASSWORD` is
  set and requires `Authorization: Bearer <password>`.

## Configuration

All application configuration is read from environment variables. Canonical
names use the `XTEMP_` prefix; legacy unprefixed aliases (`PORT`,
`MAX_UPLOAD_SIZE`, `STORAGE_TYPE`, `S3_*`, `R2_*`, `TRUSTED_PROXIES`,
`S3_PRESIGN_EXPIRY_SECONDS`, `S3_PROXY_DOWNLOAD`, `S3_FORCE_PATH_STYLE`) are
still accepted when the corresponding `XTEMP_` variable is unset. Invalid values
fail at startup. `XTEMP_PORT` sets the listen port and `XTEMP_HOST` restricts
the bind address. Upload size is limited to 1 byte–1 TiB, retention to 1
second–10 years and the cleanup interval to 1 second–365 days; presign expiry is
limited to 60–604800 seconds. Out-of-range values fail at startup instead of
being clamped. Filenames are limited to 255 UTF-8 bytes and reject control,
format and bidirectional control characters. Stored User-Agent values are
cleaned to valid UTF-8 without control characters and truncated to 512 runes.

### General

| Variable | Default | Description |
|---|---|---|
| `XTEMP_PORT` | `5000` | HTTP listen port |
| `XTEMP_HOST` | empty (all interfaces) | IP address to bind, e.g. `127.0.0.1` or `::1` |
| `XTEMP_MAX_UPLOAD_SIZE` | `52428800` | Max upload size in bytes |
| `XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS` | `60` | Per-read idle timeout for upload bodies in seconds (1–3600); stalled uploads receive `408` |
| `XTEMP_UPLOAD_MAX_DURATION_SECONDS` | `3600` | Absolute maximum duration of an upload request in seconds (1–86400); slow-drip uploads receive `408` |
| `XTEMP_MAX_CONCURRENT_UPLOADS` | `16` | Maximum concurrent upload requests (1–1024); excess requests receive `503` with `Retry-After: 1` |
| `XTEMP_RETENTION_SECONDS` | `86400` | Retention applied to new uploads (snapshot at upload time) |
| `XTEMP_CLEANUP_INTERVAL_SECONDS` | `3600` | Cleanup worker interval |
| `XTEMP_STORAGE_PATH` | `./store` | Local blob storage root (relative to the working directory) |
| `XTEMP_TMP_PATH` | `<storage>/.tmp` (default `./store/.tmp`) or `$TMPDIR/xtemp` (e.g. `/tmp/xtemp`) for S3 | Upload staging directory; must fit the largest upload |
| `XTEMP_PUBLIC_BASE_URL` | empty | Fixed public base URL used when generating share links |
| `XTEMP_CLIENT_IP_HEADER` | empty | Header to read client IP from when the connection is from a trusted proxy; empty or invalid falls back to direct connection IP |
| `XTEMP_CONFIG_API_PASSWORD` | empty | Bearer password for `/config/settings`; empty disables the API (404) |
| `XTEMP_TRUSTED_PROXIES` | loopback only (`127.0.0.1`, `::1`) | Trusted reverse proxies for forwarded proto and client IP header handling |
| `XTEMP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

`XTEMP_HOST` accepts an IP literal; for example `XTEMP_HOST=127.0.0.1` binds
only to loopback when running the binary directly. In a container keep the
default bind and restrict the published port with
`-p 127.0.0.1:5000:5000` instead.

### Storage backends

`XTEMP_STORAGE_TYPE` selects the backend: `local` (default), `s3`, or `r2`
(`r2` derives its endpoint from `XTEMP_R2_ACCOUNT_ID` and accepts `XTEMP_R2_*`
credentials and bucket name).

| Variable | Default | Description |
|---|---|---|
| `XTEMP_STORAGE_TYPE` | `local` | `local`, `s3`, `r2` |
| `XTEMP_S3_ENDPOINT` | required for `s3` | S3-compatible endpoint, e.g. `http://minio:9000` or `http://rustfs:9000` |
| `XTEMP_S3_REGION` | `auto` | Region for SigV4, e.g. `us-east-1` for MinIO/RustFS |
| `XTEMP_S3_ACCESS_KEY_ID` | required | Access key (`r2` falls back to `XTEMP_R2_ACCESS_KEY_ID`) |
| `XTEMP_S3_SECRET_ACCESS_KEY` | required | Secret key (`r2` falls back to `XTEMP_R2_SECRET_ACCESS_KEY`) |
| `XTEMP_S3_BUCKET_NAME` | required | Bucket name (`r2` falls back to `XTEMP_R2_BUCKET_NAME`) |
| `XTEMP_S3_FORCE_PATH_STYLE` | `true` | Path-style addressing |
| `XTEMP_S3_KEY_PREFIX` | empty | Optional object key prefix |
| `XTEMP_S3_PROXY_DOWNLOAD` | `true` | `true`: stream downloads through XTemp. `false`: redirect to a freshly signed S3 URL |
| `XTEMP_S3_PRESIGN_EXPIRY_SECONDS` | `600` | Presigned URL lifetime, 60–604800 seconds |

When `XTEMP_S3_PROXY_DOWNLOAD=false`, upload responses still use the XTemp domain and
share URL. Each download request verifies the share, then responds `302` with a
newly generated presigned S3 URL carrying `response-content-type` and
`response-content-disposition` for the current filename. In once mode the share
is logically consumed before the redirect, so later requests to the XTemp URL
return `404`; the generated presigned URL remains fetchable until its short
expiry. Local storage always proxies downloads.

Switching storage backends while blobs exist is not supported without migrating
blobs; blobs record the backend they were written to. Local storage keeps
cross-filesystem publish staging files under
`<storage>/blobs/.staging/blob-publish-*`; stale staging files are removed by
the cleanup worker.

### Database

| Variable | Default | Description |
|---|---|---|
| `XTEMP_DB_DRIVER` | `sqlite` | `sqlite`, `mysql`, `postgres` |
| `XTEMP_DB_DSN` | SQLite derived from `XTEMP_DB_PATH` | Connection string; required for MySQL/PostgreSQL |
| `XTEMP_DB_PATH` | `./db/xtemp.db` | SQLite database file; the parent directory is created automatically by `xtemp serve`, not by audit CLI commands |

Examples:

```sh
# MySQL
XTEMP_DB_DRIVER=mysql
XTEMP_DB_DSN='xtemp:password@tcp(127.0.0.1:3306)/xtemp?parseTime=false&charset=utf8mb4'

# PostgreSQL
XTEMP_DB_DRIVER=postgres
XTEMP_DB_DSN='postgres://xtemp:password@127.0.0.1:5432/xtemp?sslmode=disable'
```

SQLite runs with WAL mode and is intended for a single service instance. When
using a remote database, multiple instances can share the database and an
S3-compatible backend; local storage is node-local. Always mount a persistent
volume for SQLite and local blobs.

## Runtime configuration API

The API is disabled (404) when `XTEMP_CONFIG_API_PASSWORD` is empty. All methods
require `Authorization: Bearer <password>`; passwords are never accepted in URLs.

| Method | Path | Description |
|---|---|---|
| `GET` | `/config/settings` | Current settings and read-only summary |
| `PATCH` | `/config/settings` | Partially update runtime settings |

Mutable settings (memory only, reset to environment/default values on restart):

- `max_upload_size`
- `retention_seconds` (applies to new uploads only)
- `cleanup_interval_seconds`
- `proxy_download`
- `presign_expiry_seconds` (60–604800)

```sh
curl -H "Authorization: Bearer $XTEMP_CONFIG_API_PASSWORD" \
  http://localhost:5000/config/settings

curl -X PATCH \
  -H "Authorization: Bearer $XTEMP_CONFIG_API_PASSWORD" \
  -H "Content-Type: application/json" \
  -d '{"max_upload_size":104857600,"retention_seconds":172800}' \
  http://localhost:5000/config/settings
```

Public read-only endpoints used by the web UI: `GET /config/max_upload_size`,
`GET /config/retention_policy`. Active shares also expose a PNG QR code at
`GET /qr/<share_id>/<filename>`.

## Lifecycle semantics

1. Upload streams to a temporary file while hashing; the blob is published under
   its SHA-256 hash and recorded in `blobs`. A share record is inserted with a
   snapshot expiry `uploaded_at + retention_seconds`.
2. `GET /<share_id>/<filename>` checks the share is active and not expired.
   - `keep`: increments `download_count`, updates `last_download_at`, serves the
     file. Supports `Range`, `If-None-Match` and `HEAD`.
   - `once`: atomically sets `deleted_at`, `delete_reason=downloaded`,
     `delete_client_ip`, increments the counter, then serves/redirects. A second
     request returns `404`. `HEAD` never consumes a once link.
   `HEAD` returns metadata only (200 with `Content-Length`, `ETag` and
   `Content-Disposition`) and does not follow GET `Range`, `304` or presigned
   `302` paths.
3. `DELETE /<share_id>/<filename>` verifies share ID + exact filename and marks
   the share as deleted (`delete_reason=user`). No physical file is touched.
4. The cleanup worker marks expired shares (`delete_reason=expired`), then
   reclaims blobs that have no active shares, and deletes stale upload temp
   files. It only deletes blobs recorded in the database.
5. Audit rows in `uploads` and `blobs` are kept by the service. An operator can
   remove history rows whose upload is logically deleted and whose blob was fully
   purged with `xtemp audit cleanup`; `blobs` rows and physical objects are never
   removed by that command.

Limitations: identical content shares one physical blob across share records;
once mode with presigned redirects cannot revoke the short-lived presigned URL
itself, only stop issuing new ones from the XTemp URL. Swapping storage backends
requires data migration. Local storage and SQLite are node-local.

## CLI and audit tools

The `xtemp` binary is both the server and a local operations CLI. Running the
binary without arguments prints help; start the service explicitly with
`xtemp serve`.

```sh
xtemp                          # show top-level help
xtemp serve                    # start the HTTP service and background cleaner
xtemp version                  # show version, commit, build date, Go and platform
xtemp version --format json    # machine-readable version information
xtemp audit stats              # upload/blob statistics from the current database
xtemp audit list               # list uploads (table output)
xtemp audit list --status active --mode keep
xtemp audit list --since 7d --search backup --format csv > audit.csv
xtemp audit list --ip 203.0.113.10 --format json
xtemp audit cleanup            # remove fully reclaimed upload history records
```

`xtemp audit list` filters use existing `uploads` columns only:

- `--since` / `--until`: RFC3339, `YYYY-MM-DD`, or relative like `24h` / `7d`;
  a date-only `--until` value includes the entire day
- `--share-id`, `--filename`, `--ip`, `--search`
- `--mode once|keep`
- `--status active|expired|deleted`
- `--reason downloaded|user|expired`
- `--min-size`, `--max-size`
- `--limit` (default 50, max 1000) and `--before-id` cursor paging
- `--format table|json|csv` (CSV fields starting with `=`, `+`, `-`, `@` after
  optional leading whitespace, or tab/CR are prefixed with `'` to reduce
  spreadsheet formula injection risk)

`xtemp audit cleanup` only deletes upload history rows that are logically
deleted (`deleted_at IS NOT NULL`) and whose referenced blob was fully purged by
the cleaner (`blobs.state='purged'` with `purged_at` set). It does not require a
time range, does not delete `blobs` rows and never touches physical storage
objects. Audit CLI commands read the same `XTEMP_DB_*` configuration as the
server, skip storage/S3 initialization and migrations, and fail without creating
files when the SQLite database does not exist. `stats` and `list` open SQLite in
read-only mode; `cleanup` uses a writable connection.

The Docker image keeps `ENTRYPOINT ["/usr/local/bin/xtemp"]` and defaults to
`CMD ["serve"]`, so `docker run <image>` starts the server while
`docker run <image> audit list` runs the CLI:

```sh
docker exec xtemp xtemp audit stats
docker run --rm -v xtemp-data:/var/lib/xtemp docker.io/moechs/xtemp:latest audit list --limit 20
docker run --rm docker.io/moechs/xtemp:latest version
```

## Deployment

### Docker (published image)

The project publishes multi-architecture images under
`docker.io/moechs/xtemp` (see [Image tags](#image-tags) for the tag scheme):

```sh
docker pull docker.io/moechs/xtemp:latest

docker run -d --name xtemp \
  -p 5000:5000 \
  -v xtemp-data:/var/lib/xtemp \
  -e TZ=Asia/Shanghai \
  -e XTEMP_CONFIG_API_PASSWORD='change-me' \
  docker.io/moechs/xtemp:latest
```

The image runs as an unprivileged `xtemp` user (UID 10001) with home and working
directory `/var/lib/xtemp`. It creates `/var/lib/xtemp/store` and
`/var/lib/xtemp/db` owned by that user; mount the volume at `/var/lib/xtemp`
(or the two subdirectories separately). When bind-mounting a host directory,
ensure it is writable by UID 10001.

To build the image locally instead, use `make docker-build` or
`docker build -t docker.io/moechs/xtemp:local .`.

### S3-compatible storage (MinIO / RustFS / R2)

```sh
docker run -d --name xtemp \
  -p 5000:5000 \
  -v xtemp-data:/var/lib/xtemp \
  -e XTEMP_STORAGE_TYPE=s3 \
  -e XTEMP_S3_ENDPOINT=http://rustfs:9000 \
  -e XTEMP_S3_REGION=us-east-1 \
  -e XTEMP_S3_ACCESS_KEY_ID=your-access-key \
  -e XTEMP_S3_SECRET_ACCESS_KEY=your-secret-key \
  -e XTEMP_S3_BUCKET_NAME=xtemp \
  -e XTEMP_S3_PROXY_DOWNLOAD=false \
  docker.io/moechs/xtemp:latest
```

R2 deployments can use `XTEMP_STORAGE_TYPE=r2` with `XTEMP_R2_ACCOUNT_ID`,
`XTEMP_R2_ACCESS_KEY_ID`, `XTEMP_R2_SECRET_ACCESS_KEY` and
`XTEMP_R2_BUCKET_NAME`.

### Image tags

Images are published for `linux/amd64` and `linux/arm64`. Each stable release
pushes three tags to `docker.io/moechs/xtemp`: the full version (`5.1.0`), the
`<major>.<minor>` line (`5.1`) and `latest`; a prerelease pushes only its full
version. Pin a full version in production; `latest` moves on every stable
release.

## Development

Requires Go 1.26 or newer. A `Makefile` wraps the common local workflows
(`make help` lists all targets):

```sh
make build          # build bin/xtemp with git-derived version metadata
make release        # optimized static release binary into dist/xtemp-<os>-<arch>
make run            # build and run locally with explicit `serve` (override XTEMP_PORT=5800 make run)
make test           # run tests
make check          # gofmt check, go vet and race tests
make cover          # coverage profile and total summary
make cover-html     # HTML coverage report at coverage.html
make test-external  # MySQL/PostgreSQL contracts (disposable DBs; set XTEMP_TEST_*_DSN)
make docker-build   # build the container image
make docker-run     # build and run the container with a persistent volume
make clean          # remove build and coverage artifacts
```

`make test-external` recreates the `blobs`/`uploads` tables in the configured
MySQL/PostgreSQL databases; point `XTEMP_TEST_MYSQL_DSN` and
`XTEMP_TEST_POSTGRES_DSN` at disposable test databases only.

Contributions are welcome; [CONTRIBUTING.md](CONTRIBUTING.md) covers the setup,
the pull request flow and the code conventions. [AGENTS.md](AGENTS.md) records
the same conventions for automated contributors, and [SECURITY.md](SECURITY.md)
explains how to report a vulnerability privately. Release history is tracked in
[CHANGELOG.md](CHANGELOG.md); version bumps, release notes, tags and Docker
publishing are automated from Conventional Commits via Release Please.

`make release` uses `CGO_ENABLED=0`, `-trimpath`, `-tags="netgo,osusergo"` and
`-ldflags="-s -w -buildid="` plus the injected version metadata for a stripped,
path-free static binary. Cross
compile with `make release RELEASE_GOOS=linux RELEASE_GOARCH=arm64` (or
`GOOS`/`GOARCH`). Running a built binary from the repository root uses
`./store` and `./db` by default; both directories are git-ignored.

Equivalent manual commands:

```sh
go vet ./...
go test -race ./...
CGO_ENABLED=0 go build -ldflags="\
  -X github.com/moechs/xtemp/internal/version.Version=dev \
  -X github.com/moechs/xtemp/internal/version.Commit=$(git rev-parse --short HEAD) \
  -X github.com/moechs/xtemp/internal/version.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -o bin/xtemp ./cmd/xtemp
./bin/xtemp serve
```

Project layout:

```
cmd/xtemp              executable entry point
internal/config        environment loading and runtime settings
internal/xtemp         identifiers, filename validation, IP resolution
internal/repo          SQL repository, dialect adapters, migrations
internal/store         local and S3 storage backends
internal/cleanup       expiry, blob reclamation and temp cleanup worker
internal/version       build metadata injected at build time
internal/httpapi       HTTP handlers, middleware and tests
web                    embedded HTML, CSS and JavaScript assets
```

## License

MIT
