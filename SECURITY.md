# Security Policy

## Supported versions

Security fixes land on `main` and ship in the next release. Only the latest
release receives fixes; older versions are not patched.

## Reporting a vulnerability

Report suspected vulnerabilities privately through
[GitHub Security Advisories](https://github.com/moechs/xtemp/security/advisories/new)
for this repository. Do not open a public issue, pull request or discussion for
a suspected vulnerability.

Please include the affected version or commit, a description of the issue and
the impact you believe it has, and steps to reproduce it. A proof of concept
helps. Expect an initial response within a few days.

## Scope

In scope:

- Bypassing the access controls of the runtime settings API
  (`/config/settings`).
- Reading, deleting or enumerating shares without knowing the share ID.
- Path traversal, or writing outside the configured storage and temporary
  directories.
- Cross-site scripting in the web interface, or a Content Security Policy
  bypass.
- Client IP spoofing that defeats the trusted proxy rules and corrupts audit
  records.
- Remote crashes, unbounded resource use, or denial of service that does not
  require an authenticated administrative action.
- Leaking secrets through logs, error responses or build artifacts.

Out of scope:

- **Anyone with a share URL can download or delete that share.** This is the
  design: share IDs are unguessable bearer tokens (80 bits of entropy) and the
  service is anonymous by nature. A leaked link is a leaked share, not a
  vulnerability.
- Missing features, and behavior that only occurs with a deliberately
  misconfigured deployment (for example, trusting a proxy range that includes
  untrusted clients).
- Reports produced solely by an automated scanner without a demonstrated
  impact.
- Vulnerabilities in dependencies that have no reachable path through this
  code. Report those upstream as well; we track them through Dependabot.

## Hardening already in place

The [security model](README.md#security-model) section of the README documents
the current posture: content-addressed storage keys derived only from recorded
hashes, `application/octet-stream` with attachment disposition and `nosniff` on
every download, a strict Content Security Policy with no inline scripts or
styles, constant-time comparison for the settings API password, and share-ID
plus exact-filename verification on every delete.
