# Contributing

Thanks for taking the time to contribute. This project is a small, focused
service; the fastest way to get a change merged is to keep it small and
verifiable.

## Before you start

- **Bugs:** open an issue with the version or commit, what you expected, what
  happened, and how to reproduce it. A failing test or a minimal reproduction is
  the most useful thing you can attach.
- **Features:** open an issue describing the use case before writing code. This
  project prefers a narrow surface, so a feature that needs a new endpoint,
  environment variable or configuration key needs agreement on the approach
  first.
- **Security:** never report a suspected vulnerability in a public issue. Follow
  [SECURITY.md](SECURITY.md).

## Development setup

Go 1.26 or newer is required; the `Makefile` wraps the common workflows
(`make help` lists every target).

```sh
make build     # bin/xtemp with git-derived version metadata
make check     # gofmt, go vet and race tests
make test      # tests without the race detector
make run       # build and serve locally
```

Run `make check` before opening a pull request. It is the same set of checks CI
runs: formatting, `go vet` and `go test -race`. After editing
`web/static/app.js`, also run `node --check web/static/app.js`.

MySQL and PostgreSQL contract tests are opt-in because they recreate tables:

```sh
XTEMP_TEST_MYSQL_DSN='xtemp:pass@tcp(127.0.0.1:3306)/xtemp?parseTime=false&charset=utf8mb4' \
XTEMP_TEST_POSTGRES_DSN='postgres://xtemp:pass@127.0.0.1:5432/xtemp?sslmode=disable' \
  make test-external
```

Point those DSNs at disposable databases only.

## Pull requests

1. Branch from an up-to-date `main` as `<type>/<slug>`, for example
   `fix/expired-share-404` or `feat/retention-policy-endpoint`.
2. Keep one logical change per pull request, and add a test that fails without
   it. Behavior changes and bug fixes need a test; documentation and
   dependency updates do not.
3. Use [Conventional Commits](https://www.conventionalcommits.org/) in English.
   Releases are automated from these messages, so the type and scope decide the
   next version number.
4. Make sure CI passes. The workflow runs the test suite on both the minimum Go
   version and the version in `Dockerfile`, runs the MySQL/PostgreSQL contract
   tests, and builds both container architectures.
5. Pull requests are squash-merged, so the pull request title becomes the commit
   message. Write it in the Conventional Commits form.

A change that alters HTTP, CLI or environment variable behavior also updates
`README.md`, and `ACCEPTANCE.md` when it adds a step a maintainer would verify
by hand.

## Code conventions

- Formatting is `gofmt`; `make check` fails on unformatted files.
- Keep the existing package boundaries: `internal/httpapi` handles HTTP,
  `internal/repo` owns SQL, `internal/store` owns blobs, `internal/cleanup` owns
  the background worker.
- SQL must work on SQLite, MySQL and PostgreSQL. A schema change updates all
  three migration directories.
- The web interface ships no inline scripts or styles, because the Content
  Security Policy forbids them. All user-facing text comes from the message
  table in `web/static/app.js`, which defines the same keys for English and
  Chinese.
- The web interface never renders a server-supplied `message` or `error`
  string; it maps status codes to its own text.

`AGENTS.md` records the same conventions for automated contributors, plus the
release workflow.
