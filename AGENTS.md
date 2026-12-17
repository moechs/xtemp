# Repository Guide

XTemp is a self-hosted temporary file sharing service: a fork of
anonsaber/xtemp rewritten from scratch in Go with an embedded web UI.
Read README.md for usage/configuration, ACCEPTANCE.md for behavior checks,
and CHANGELOG.md for release history.

## Toolchain and commands

- Minimum Go version is read from `go.mod` (currently 1.26.0); Docker builds use the `golang` image tag in `Dockerfile` (currently 1.27.5); CI tests both plus MySQL 8.4 and PostgreSQL 17.
- Run `make check` before finishing; run `make test-external` only against disposable databases; run `node --check web/static/app.js` after JS edits.
- Never commit `bin/`, `dist/`, `store/`, `db/`, coverage output or `.env`.
- `make help` lists build, run, release and container targets.

## Layout

- `cmd/xtemp`: serve, audit and version commands.
- `internal/httpapi`: routes, middleware, upload/download/config handlers.
- `internal/repo`: SQL repository, dialects, migrations and audit queries.
- `internal/store`: local filesystem and S3-compatible storage.
- `internal/cleanup`: expiry, orphan reclamation and temp cleanup.
- `internal/config`: environment loading and runtime settings.
- `web`: embedded HTML, CSS and JavaScript.

## Main constraints

- Blobs are SHA-256 content-addressed with states `creating -> active -> purging -> purged`. Never purge referenced blobs or ones with an unexpired recorded presigned URL; once consumption is atomic; failed uploads are compensated.
- Presigned TTL is `min(PresignExpirySeconds, ExpiresAt-now)`; generated response URLs stay on the XTemp domain.
- Upload limits cover size, idle timeout, absolute duration and concurrency; multipart POST consumes the full request body before responding.
- SQL must work on SQLite, MySQL and PostgreSQL; schema changes update all three migration directories and MySQL migrations must remain idempotent/resumable. Filename matching is exact, including MySQL `utf8mb4_bin`.
- Runtime `/config/settings` are memory-only and reset on restart. Frontend follows server config instead of hardcoding limits.
- Preserve upstream env aliases documented in README; update README.md and ACCEPTANCE.md when HTTP, CLI or environment behavior changes.
- Dependabot updates Go modules, pinned GitHub Actions and Docker base images weekly with `chore(deps)` commits. Review major updates manually; the Go minimum version remains manual and must stay in sync with `go.mod` and docs.
- Keep changes minimal; add behavior tests for fixes and behavior changes. Use Conventional Commits in English; do not push commits or tags unless asked.
- Releases are automated with Release Please from Conventional Commits (`feat` bumps minor, `fix` bumps patch, breaking changes bump major). Merge changes into `main`, review the generated release PR (it updates `CHANGELOG.md`), and merge that PR to create the tag, GitHub Release and Docker image. Do not bump versions, edit released CHANGELOG sections or create release tags by hand.
