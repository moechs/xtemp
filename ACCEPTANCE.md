# XTemp Acceptance Checklist

Use a temporary data directory and a short retention window.

```sh
export BASE=http://127.0.0.1:5800
export DATA=$(mktemp -d)
XTEMP_PORT=5800 XTEMP_STORAGE_PATH="$DATA" XTEMP_DB_PATH="$DATA/xtemp.db" \
  XTEMP_RETENTION_SECONDS=60 XTEMP_CLEANUP_INTERVAL_SECONDS=10 XTEMP_MAX_UPLOAD_SIZE=1048576 \
  XTEMP_CONFIG_API_PASSWORD='acceptance-secret' ./bin/xtemp serve
```

## A. One-time upload (default path)

1. `printf 'hello-once' > once.txt && curl -sS -T once.txt "$BASE"` returns a plain-text summary with expiry, download commands, QR Code URL and leading/trailing blank lines, or JSON with `download_mode=once` and `qr_url`.
2. Capture the share URL and download it:
   ```sh
   URL=$(curl -sS -H 'Accept: application/json' -T once.txt "$BASE" \
     | sed -n 's/.*"url":"\([^"]*\)".*/\1/p')
   curl -sS -o out.txt "$URL"   # 200, matches once.txt
   ```
3. A second `curl -sS -o /dev/null -w '%{http_code}' "$URL"` returns `404`.
4. Database audit row has `delete_reason=downloaded`, `download_count=1`, upload IP and delete IP.

## B. Keep upload (repeatable)

1. `printf 'hello-keep' > keep.txt && curl -sS -T keep.txt "$BASE/upload/"` returns download commands, QR Code URL, a `Delete:` block with `curl -f -X DELETE` and an `Expires on` line with timezone offset. Capture the URL the same way as A.2 with `-T keep.txt "$BASE/upload/"`.
2. Download twice: both return `200` with identical content.
3. `Range: bytes=0-4` returns `206` with `Content-Range`; `If-None-Match` with the ETag returns `304`.
4. `DELETE "$URL"` returns `200`; subsequent download and delete return `404`.
5. Audit row has `delete_reason=user` and `delete_client_ip`.

## C. Multipart and keep paths

1. `curl -sS -X POST -F 'file=@keep.txt' "$BASE/"` creates a once share.
2. `POST $BASE/upload` and `POST $BASE/keep` create keep shares; `PUT $BASE/upload/<name>` and `PUT $BASE/keep/<name>` work identically.
3. `PUT $BASE/upload` or `PUT $BASE/keep` without filename returns `400`; nested paths return `400`.
4. Multipart POST responses are sent only after the entire request body has been consumed; a trailing part that stalls is aborted with `408` after `XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS` or `XTEMP_UPLOAD_MAX_DURATION_SECONDS`.

## D. Deduplication and content headers

1. Upload identical content twice with different filenames in keep mode.
2. Both share IDs work, point to one blob hash, and only one physical blob file exists under `$DATA/blobs/`.
3. Deleting one share leaves the other downloadable.
4. Downloads always return `Content-Type: application/octet-stream` and an attachment `Content-Disposition`, even for an uploaded `.html` or a multipart part declaring `text/html`.

## E. Limits and configuration API

1. Upload larger than `XTEMP_MAX_UPLOAD_SIZE` returns `413` for PUT, chunked PUT and multipart POST.
2. `GET /config/settings` returns `401` without the bearer password and `404` when the password variable is unset.
3. `PATCH /config/settings` with `{"max_upload_size":4}` causes a 5-byte upload to return `413`; a new keep upload reports an expiry based on the current retention value.
4. Restarting resets runtime changes to environment/default values.
5. A stalled upload body (headers with a `Content-Length` larger than the bytes sent) receives `408` after `XTEMP_UPLOAD_IDLE_TIMEOUT_SECONDS`; a slow-drip upload that keeps sending bytes is still aborted with `408` after `XTEMP_UPLOAD_MAX_DURATION_SECONDS`; early rejections such as an oversized upload return `413`/`400` promptly without waiting for the rest of the body.
6. With `XTEMP_MAX_CONCURRENT_UPLOADS=1`, a second upload while the first is stalled returns `503` with `Retry-After`.

## F. Client IP

1. Default: sending `X-Forwarded-For` does not change the recorded `client_ip` (connection IP is used).
2. With `XTEMP_CLIENT_IP_HEADER=X-Forwarded-For`, requests from a loopback peer (the default trusted proxies) resolve the client IP from the header chain right-to-left, skipping trusted proxy entries and returning the first untrusted valid IP (or the leftmost IP if all entries are trusted); invalid entries are skipped and an empty or invalid header falls back to the connection IP.
3. With `XTEMP_TRUSTED_PROXIES=10.0.0.0/8`, a connection from that range honors the configured header; a non-trusted peer's header is ignored and its connection IP is recorded.

## G. Auto cleanup and safety

1. Upload a keep file, wait past retention (60s) plus cleanup interval (10s); download returns `404`.
2. Audit row remains with `delete_reason=expired`; cleanup log reports expired and purged counts.
3. Create an unrelated file `$DATA/unrelated.txt`; run cleanup; the file must remain.
4. Once a share is consumed, the physical blob is removed by the next cleanup run when no other active share references it.

## H. S3-compatible backend (optional)

1. Run with `XTEMP_STORAGE_TYPE=s3`, endpoint/bucket/credentials, `XTEMP_S3_PROXY_DOWNLOAD=true`: PUT/POST download/delete work through XTemp.
2. Run with `XTEMP_S3_PROXY_DOWNLOAD=false`: upload response URL is still the XTemp URL; `GET` returns `302` to an S3 URL with `X-Amz-Signature`, `X-Amz-Expires`, `response-content-type=application/octet-stream` and `response-content-disposition`.
3. Once mode presigned: first request redirects and second request to XTemp returns `404`.

## I. Health and web UI

1. `GET /healthz` returns `200`; `GET /readyz` returns `200` when DB and storage are available and `503` otherwise.
2. `GET /` serves the embedded UI with a `CSP` that has no `unsafe-inline`; `/static/app.js`, `/static/styles.css` and `/static/github.svg` load. Every response carries `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer` and `X-Content-Type-Options: nosniff`.
3. Browser flow: accept terms, drop or pick a file, watch the progress ring move through transfer, server-side processing and completion, then copy the link, download, delete and view the expiry time.
4. The result view shows the filename, the uploaded size and the expiry time formatted for the interface language.
5. The upload button reads **Choose File** before a file is selected and **Start Upload** afterwards; clicking it with no selection opens the file picker instead of showing an error.
6. Switch the header language between English and Chinese; labels, toasts, error messages and dates change, and the choice survives a reload.
7. Deleting asks for confirmation in a dialog, which closes on Escape or a backdrop click; after cancelling, focus returns to the delete button.
8. With `XTEMP_MAX_CONCURRENT_UPLOADS=1`, start one upload and hold it open, then upload a second file in another tab: the second reports a busy message with a retry button that counts down from `Retry-After`, and retrying after the first finishes succeeds. No retry happens automatically.
9. Upload a file larger than `XTEMP_MAX_UPLOAD_SIZE` from the browser: the error names the limit in the interface language and offers a retry.

## J. CLI, version and audit

1. `./bin/xtemp` prints help with `serve`, `audit` and `version` and exits `0`; it does not start the HTTP server.
2. `./bin/xtemp version` shows version metadata; `./bin/xtemp version --format json` is valid JSON; the built binary reports the injected tag/commit.
3. `XTEMP_DB_PATH=/tmp/missing/xtemp.db ./bin/xtemp audit stats` exits non-zero with `database not found` and does not create the file or directory.
4. `./bin/xtemp audit stats` prints upload and blob counts; `./bin/xtemp audit list --format csv` writes a CSV header and rows; `--search`, `--status`, `--mode`, `--since` filter results.
5. After a share expires and its blob is purged by the cleaner, `./bin/xtemp audit cleanup` removes the corresponding `uploads` row, leaves `blobs` rows and active uploads untouched, and is idempotent on a second run.
