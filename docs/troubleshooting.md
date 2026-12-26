---
title: Troubleshooting
description: Common openbao-plugin-secrets-github failure modes and how to diagnose them.
kind: guide
reader: operator
---

# Troubleshooting

## Config write rejected: "unable to parse private key" / "key is not a PEM formatted RSA private key"

**Cause.** `github/config`'s `prv_key` field must decode as a single PEM block of type
`RSA PRIVATE KEY` (PKCS#1) or `PRIVATE KEY` (PKCS#8), and that block must parse as an unencrypted
RSA private key. Non-RSA keys (such as ECDSA or Ed25519), password-protected keys, trailing data
after the PEM block, stray whitespace or line-ending corruption from copy-paste, or a non-key file
will fail this check.

**Fix.** Supply an unencrypted PEM-encoded RSA private key in PKCS#1 (`RSA PRIVATE KEY`) or
PKCS#8 (`PRIVATE KEY`) format, such as the key GitHub generates when you download it from the
App's settings page. When passing it on the CLI, use `prv_key=@path/to/key.pem` so the file's
bytes are read directly rather than retyped or re-escaped.

## Config write rejected: "app_id must be a positive integer"

**Cause.** `github/config` received an explicit `app_id` of `0` or a negative integer. The write
returns HTTP 400 and leaves the stored configuration unchanged.

**Fix.** Supply your GitHub App's positive numeric Application ID, or omit `app_id` when performing
a partial update of other fields.

## Config write rejected: "unable to parse base URL"

**Cause.** `base_url` must be an absolute HTTPS URL with a non-empty host and no user information.
Plaintext HTTP, a bare hostname, a relative path, a hostless URL, embedded userinfo
(`base URL must not include user information`), or a malformed scheme is rejected with HTTP 400
before persistence. Embedded credentials are never repeated in the error message.

**Fix.** Supply a full HTTPS base URL without embedded userinfo, e.g.
`https://github.example.com/api/v3` for GitHub Enterprise Server, or omit the field entirely to use
the public GitHub API default.

## Request fails with 400: "github/config is not configured"

**Cause.** `github/token`, `github/token/:permissionset`, or `github/installations` was called
while `app_id`, `prv_key`, or both were missing from `github/config` (for example on a new mount,
after `bao delete github/config`, or halfway through a staged configuration). The HTTP 400 error
starts with `failed to create an authenticated GitHub client` and names the missing fields.

**Fix.** Write the missing `app_id` and `prv_key` fields to `github/config` and retry. Check
`bao read github/config` to confirm `app_id` is positive and `prv_key` shows `<configured>`.

## Request rejected: "installation_id must not be negative"

**Cause.** A request to `github/token` or `github/permissionset/:name` supplied a negative
`installation_id`. Negative values are rejected with HTTP 400 even when `org_name` is also set, and
nothing is stored or sent to GitHub.

**Fix.** Supply a positive numeric installation ID, or omit `installation_id` and supply
`org_name` instead. Use `GET /github/installations` to look up valid installation IDs for the
configured App.

## Write rejected: "unknown field" / "unknown fields"

**Cause.** Every write-capable path on this engine validates the request body against its schema
before doing anything else. A typo'd field name, or a field valid on one path but not another
(`prv_key` on `github/token`, say), is rejected outright rather than silently ignored.

**Fix.** The error names the offending field(s) — check the field name against
[Reference: API](reference/api.md) for the path you're calling.

## Token request fails: "app not installed in GitHub organization"

**Cause.** You supplied `org_name` (on `github/token` or a permission set) and this engine's
lookup against the App's installations found no case-insensitive match for that name. This means
either the name is wrong, or the App genuinely isn't installed on that organization/account.

**Fix.** Confirm the organization name, and confirm the App is actually installed there — check
`GET /github/installations` (see [Reference: API](reference/api.md#get-githubinstallations)) for the authoritative mapping
of organization names this App knows about to their installation IDs. Prefer `installation_id`
over `org_name` where you can, both because it's faster (no extra API round trip) and because it
sidesteps name-matching entirely.

## Token request fails with a GitHub API error (4xx/5xx)

**Cause.** The engine forwards GitHub's own response when an access-token, installations or
revocation call fails - a revoked App installation, an App with insufficient granted permissions
for what was requested, a rate limit, clock skew on App JWT authentication, or a GitHub outage all
surface this way. The error includes GitHub's HTTP status, a sanitised, bounded response body,
`request_id` when GitHub sends `X-GitHub-Request-Id`, and `retry_after` or `ratelimit_reset` when
GitHub signals a rate limit (`Retry-After` or `X-RateLimit-Reset` on HTTP 429, or HTTP 403 with
`X-RateLimit-Remaining: 0` or `Retry-After`). The `vault_github_token_upstream_errors_total`
counter in [Observability](observability.md#metrics) tracks these failures by `operation` and
`reason`. The engine may retry some failures before returning the final error; see
[GitHub request retries](reference/api.md#github-request-retries).

**Fix.** Read the embedded GitHub response body and headers to isolate the cause:

- **Request ID (`request_id`).** Quote this `X-GitHub-Request-Id` value when contacting GitHub
  Support or correlating failures with GitHub's logs.
- **Rate limits (`rate_limited`, `retry_after`, `ratelimit_reset`).** Wait until the `retry_after`
  delay (seconds or HTTP date) or the `ratelimit_reset` Unix epoch timestamp passes before retrying.
  Prefer `installation_id` over `org_name` on token requests so the engine avoids extra
  `GET /app/installations` calls.
- **Authentication errors (HTTP 401, `auth`).** On `token` or `installations` calls, check the
  OpenBao host clock against NTP, because GitHub rejects App JWTs whose `iat` or `exp` falls
  outside its clock-skew window, and verify `app_id` and `prv_key` match the GitHub App. On lease
  revocation, HTTP 401 means the token is already expired or revoked and is treated as a success.
- **Permissions or scope (`422` / `invalid`, `403` / `forbidden`).** Run
  `bao read github/installations detailed=true` (see
  [Reference: API](reference/api.md#get-githubinstallations)) to inspect each installation's
  granted `permissions`, `repository_selection`, and `suspended_at` status, then check them against
  what was requested in `permissions` or `repositories` (or whether the installation is
  suspended).

## Request fails: "certificate signed by unknown authority"

**Cause.** The plugin verifies HTTPS connections to `base_url` using the host's system root
certificates. When `base_url` points to a GitHub Enterprise Server instance whose TLS certificate
is signed by a private certificate authority (CA) that is not trusted on the OpenBao host,
requests such as `github/installations` and `github/token` fail with
`x509: certificate signed by unknown authority`.

**Fix.** Add the private CA certificate to the OpenBao host's system trust store or set
`SSL_CERT_FILE` for the OpenBao process, then restart OpenBao. See
[Private CA trust for GitHub Enterprise Server](configuration.md#private-ca-trust-for-github-enterprise-server).

## Config appears wrong after a write, but the write "succeeded"

**Cause.** A `github/config` write is a no-op if it doesn't actually change any value — nothing is
re-persisted and the cached GitHub client is not invalidated. If you intended to force a client
rebuild (for example, after an out-of-band change to something the client depends on) but every
field you wrote matched the existing stored value, nothing happened.

**Fix.** Confirm the stored values with `bao read github/config` first, or change at least one
field to something different (then set it back if needed) to force the client to rebuild.

## A CI job authenticating to OpenBao fails with 400 before it ever reaches this engine

**Cause.** This is not a failure in `openbao-plugin-secrets-github` itself — it happens one step
earlier, when a workflow logs into OpenBao (for example via an OIDC-based auth backend such as
`auth/gha` or `auth/jwt`) before it can call `github/token` at all. OpenBao's JWT-based auth
backends return a 400 at login when the named **role does not exist** — a typo in the role name, a
role that was never created, or a role created under a different auth mount path than the one the
workflow is targeting all produce the same generic 400.

**Fix.** Confirm the role exists on the exact auth mount the workflow logs into
(`bao read auth/<mount>/role/<name>`), and confirm the workflow's login call references that same
mount and role name. This engine's own paths are never reached while this failure is happening —
if you're chasing a token-minting problem and the failure is actually at login, `github/config`,
`github/token`, and permission sets are all irrelevant to the fix. See
`.github/workflows/broker-connectivity-probe.yml` in the repository for a worked example of
separating an auth-layer failure like this from a genuine engine or network problem.

## Verifying an engine build's provenance

**Cause.** `GET /github/info` (see [Reference: API](reference/api.md#get-githubinfo)) reports
empty version/build fields if the running binary wasn't built with the release `-ldflags`
injections.

**Fix.** This is expected for a plain `go build` — see
[Installation](installation.md#option-a-build-from-source). Released binaries and container images
carry real values; if a production deployment shows empty fields, it was likely built from source
locally rather than from a tagged release.
