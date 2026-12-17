# Repository Guide

XTemp is a self-hosted temporary file sharing service: a fork of
anonsaber/xtemp rewritten from scratch in Go with an embedded web UI.
Read README.md for usage/configuration, ACCEPTANCE.md for behavior checks,
CHANGELOG.md for release history, CONTRIBUTING.md for the contributor-facing
guide and SECURITY.md for vulnerability reporting.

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
- The web UI never renders server-supplied `message` or `error` text; it maps status codes to its own `MESSAGES` table, which must define the same keys for `en` and `zh`. Tests enforce both rules.
- The global reset in `web/static/styles.css` clears `margin`, so any `<dialog>` needs its own `margin: auto` to stay centered.
- Preserve upstream env aliases documented in README; update README.md and ACCEPTANCE.md when HTTP, CLI or environment behavior changes.
- Dependabot updates Go modules, pinned GitHub Actions and Docker base images weekly with `chore(deps)` commits. Review major updates manually; the Go minimum version remains manual and must stay in sync with `go.mod` and docs.
- Keep changes minimal; add behavior tests for fixes and behavior changes. Use Conventional Commits in English; do not push commits or tags unless asked.
- Report vulnerabilities privately as described in SECURITY.md; never in an issue, pull request or commit message.

## Change workflow

Every change reaches `main` through a pull request.

1. Branch from an up-to-date `main` as `<type>/<slug>` (`feat/`, `fix/`, `ci/`,
   `docs/`, `refactor/`).
2. Run `make check`, plus `node --check web/static/app.js` after JS edits, before
   pushing.
3. Push the branch and open a PR against `main` (`gh pr create --base main
   --head <branch>`). CI must pass: `test` on the minimum and builder Go versions,
   `database-integration` against MySQL 8.4 and PostgreSQL 17, and both image
   builds. A PR touching only README, ACCEPTANCE, CHANGELOG, AGENTS, CONTRIBUTING,
   SECURITY or `.release-please-manifest.json` runs no CI, because those paths are
   in the workflow's `paths-ignore` list. The release PR is therefore not
   re-tested; the `main` push after merging it still runs the full workflow.
4. Squash-merge the PR (`gh pr merge <n> --squash`) and delete the branch. `main`
   keeps one commit per change, and the PR title becomes the commit subject
   Release Please parses.
5. Release Please opens a `chore(main): release X.Y.Z` PR. Review and merge it;
   this creates the tag, the GitHub Release and the multi-arch Docker image.

Releases are automated with Release Please from Conventional Commits (`feat` bumps
minor, `fix` bumps patch, breaking changes bump major). Review the generated release
PR (it updates `CHANGELOG.md` and `.release-please-manifest.json`). Do not bump
versions, edit released CHANGELOG sections or create release tags by hand;
manually pushed tags do not publish images.

Docker image tags are the SemVer without the `v`: a stable release publishes
`X.Y.Z`, `X.Y` and `latest`, a prerelease only `X.Y.Z-pre`. To republish an
existing release's image, dispatch the workflow with its release tag
(`gh workflow run ci.yml -f tag=v5.1.0`); the run checks out that tag, re-runs
the full test suite and publishes its image tags.

Commit messages and PR text are English and describe the change and how it was
verified.
