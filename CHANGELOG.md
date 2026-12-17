# Changelog

All notable changes to this project are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [5.1.1](https://github.com/moechs/xtemp/compare/v5.1.0...v5.1.1) (2026-12-17)


### Continuous Integration

* unify docker image tags and allow manual republish ([#11](https://github.com/moechs/xtemp/issues/11)) ([a1d32b1](https://github.com/moechs/xtemp/commit/a1d32b14e8882d4b75dda632eb552857895363f4))

## [5.1.0](https://github.com/moechs/xtemp/compare/v5.0.0...v5.1.0) (2026-12-17)


### Features

* **web:** overhaul upload and delete feedback in the web UI ([71c541c](https://github.com/moechs/xtemp/commit/71c541cebdb3b5d8b6f48c2728b2723d56022be1))

## [5.0.0] - 2026-12-17

Initial rewrite release of XTemp File Hub, a fork of
[anonsaber/xtemp](https://github.com/anonsaber/xtemp) rewritten from scratch.

### Added

- Complete rewrite of XTemp as a content-addressed temporary file hub with once and keep share modes.
- Anonymous uploads via raw PUT, multipart POST and the embedded web UI.
- SHA-256 content-addressed blob storage with cross-upload deduplication; local filesystem, S3-compatible (MinIO/RustFS) and Cloudflare R2 backends.
- SQLite, MySQL and PostgreSQL persistence with startup migrations, audit records and logical deletes.
- Background cleanup worker for expiring uploads, reclaiming orphan blobs and removing stale temporary files.
- Local audit CLI (`xtemp audit stats`, `list`, `cleanup`) with filtered listings and CSV/JSON output.
- Proxy and presigned S3 downloads, QR code generation, health/readiness endpoints and build version metadata (`xtemp version`).
- Runtime settings API for retention, upload size, proxy downloads and presign expiry; settings are memory-only and reset on restart.
- Upload protections: size limit, per-read idle timeout, absolute maximum duration and concurrent upload limit.
- Compatibility with upstream environment variable aliases when corresponding `XTEMP_*` variables are unset.
- Single static binary with embedded web assets, graceful shutdown, structured logs and a non-root multi-arch container image.

### Changed

- Downloads are served as `application/octet-stream` with attachment disposition and `nosniff`; generated links always use the XTemp domain.
- Multipart POST uploads consume the complete request body before returning a response; stalled trailing bodies are aborted with `408`.
- Presigned URL lifetimes are capped by share expiry, and issued URL expiry is recorded to prevent premature blob reclamation.

[5.0.0]: https://github.com/moechs/xtemp/releases/tag/v5.0.0
