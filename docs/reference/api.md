---
title: API Reference
description: Every path openbao-plugin-secrets-github exposes, its parameters, and its response shape.
kind: reference
reader: operator
---

# API Reference

All paths are relative to the engine's mount point. Every example below assumes the conventional
`github/` mount used elsewhere in this documentation. `bao read`/`bao write` map to OpenBao's
`GET`/`POST` HTTP API the same way they do for any other secrets engine.

Two paths are marked **unauthenticated** below: OpenBao serves them without requiring the caller
to present a valid OpenBao token. Every other path requires normal OpenBao authentication and
policy authorization.

## `GET /github/info`

**Unauthenticated.** Returns build and project information about the running plugin.

**Parameters:** none.

**Response fields:**

| Field | Description |
|---|---|
| `project_name` | The plugin's project name, injected at build time. |
| `project_docs` | A link to the project's documentation, injected at build time. |
| `build_version` | The built version string. |
| `build_revision` | The VCS revision (commit SHA) the binary was built from. |
| `build_branch` | The branch the binary was built from. |
| `build_date` | The build timestamp. |
| `build_user` | The user/system that produced the build. |

A binary built without the release `-ldflags` injections (a plain `go build`, for example) returns
empty strings for these fields — see [Installation](../installation.md#option-a-build-from-source).

## `GET /github/metrics`

**Unauthenticated.** Returns Prometheus exposition-format metrics for this engine instance. See
[Observability](../observability.md) for what's in it and how to visualize it.

**Parameters:** none.

**Response:** `text/plain` Prometheus exposition format, not a JSON logical response.

## `github/config`

Engine configuration. See [Configuration](../configuration.md) for the full field reference,
defaults, and validation rules.

### `POST /github/config` (create/update)

**Parameters:**

| Field | Type | Required |
|---|---|---|
| `app_id` | int | yes |
| `prv_key` | string | yes |
| `base_url` | string | no |
| `exclude_repository_metadata` | bool | no |

Returns no response body on success. `CREATE` and `UPDATE` are equivalent. Writing `app_id` of
`0` or less, or a `base_url` containing user information, returns HTTP 400 and leaves the stored
configuration unchanged (see [Validation](../configuration.md#validation)).

### `GET /github/config` (read)

**Response fields:** `app_id`, `base_url`, `exclude_repository_metadata`, and `prv_key` (returned
as the literal string `<configured>` if a key is set, or `""` otherwise — the raw key is never
returned).

### `DELETE /github/config`

Removes the stored configuration and invalidates the cached GitHub client. No response body.

## `GET /github/installations`

Lists GitHub App installations associated with the configured App. Requires normal OpenBao
authentication and policy authorization (unlike `github/info` and `github/metrics`, it is not
unauthenticated). Only `GET` (`bao read`) is supported.

**Parameters:**

| Field | Type | Required | Default | Description |
|---|---|---|---|---|
| `detailed` | bool | no | `false` | When `true`, returns installation metadata (`id`, `account_type`, `repository_selection`, `permissions`, `suspended_at`) for each login instead of installation IDs only. |

For HTTP requests, pass `detailed` as a query parameter.

Any other supplied field is rejected with HTTP 400 (`unknown field` / `unknown fields`).

**Response:**

By default (`detailed=false` or omitted), returns a map of GitHub account or organisation login
names (`account.login`, string) to their numeric App installation IDs (`id`, int).

When `detailed=true`, keeps the account login as the map key and returns an object for each
installation with these fields:

| Field | Type | Description |
|---|---|---|
| `id` | int | Numeric App installation ID. |
| `account_type` | string | GitHub account type (`Organization` or `User`). |
| `repository_selection` | string | Repository scope granted to the installation (`all` or `selected`). |
| `permissions` | map[string]string | Granted GitHub App permissions mapped to access level (`read`, `write`, or `admin`). |
| `suspended_at` | string or `null` | Suspension timestamp if the installation is suspended, or `null` otherwise. |

Anyone whose OpenBao policy allows reading `github/installations` can also read the App's
granted permissions with `detailed=true` (no token or key material is returned).

The engine follows GitHub `Link` (`rel="next"`) pagination headers automatically and combines the
pages into a single response for both default and detailed reads. Detailed reads do not themselves
require extra GitHub API requests. The first request asks for `per_page=100`. The lookup also runs
when you request a token using `org_name`, stopping after the first page that holds a match.

The lookup fails if it exceeds 100 pages, 10000 installations, 4194304 bytes per page,
33554432 bytes in total, or 30s. A page URL is limited to 8192 bytes and a `Link` header to
16384 bytes. Repeated page URLs are rejected. Pagination links and redirects must stay on the
configured API origin and within its base path. An omitted HTTPS port and port `443` count as the
same origin.

**Errors:** returns HTTP 400 naming the missing fields if `github/config` is not configured
(missing `app_id`, `prv_key`, or both). Returns an error if client initialisation fails, if reading
config from storage fails, or if GitHub's `GET /app/installations` API call fails, returns
undecodable JSON, or returns a non-2xx status. For a non-2xx response, the error includes the HTTP
status and a sanitised response body, limited to 16384 bytes and marked `[truncated]` if longer.

## GitHub request retries

The engine makes up to three attempts per GitHub request, including the initial attempt. This limit
applies separately to each installation page and to token creation or revocation. Redirects can
make additional HTTP requests.

Installation reads and token revocations can retry transport errors and HTTP 5xx responses. Token
creation does not retry those failures because GitHub may already have minted a token. All three
operations can retry HTTP 429, or HTTP 403 with `X-RateLimit-Remaining: 0` or `Retry-After`.
Token creation does not retry a rate limit received after a redirect.

Retries use exponential backoff with jitter. A `Retry-After` delay takes precedence when longer
than the backoff. For a rate limit without `Retry-After`, a retry requires
`X-RateLimit-Remaining: 0` and a valid `X-RateLimit-Reset`. The engine does not retry when the
specified wait is invalid or exceeds 10s, or when the wait would reach the request deadline.
Installation pagination has a 30s overall limit, including retries.

## `POST /github/token`

Mint a GitHub App installation token with a caller-specified scope. `GET`, `POST` and the
equivalent `UPDATE` operation all behave identically on this path — a plain `bao read` mints a
fresh token just as a write does, regardless of HTTP verb.

**Parameters:**

| Field | Type | Required | Description |
|---|---|---|---|
| `installation_id` | int | one of `installation_id`/`org_name` | The App installation ID to mint against. Takes precedence over `org_name` if both are set. |
| `org_name` | string | one of `installation_id`/`org_name` | Organisation name the App is installed into. Resolved to an installation ID via the paginated installations lookup (case-insensitive match, stopping at the first matching page). |
| `repositories` | comma-separated string list | no | Repository names (short names, not `owner/repo`) to scope the token to, within the resolved installation. |
| `repository_ids` | comma-separated int list | no | Repository IDs to scope the token to, within the resolved installation. |
| `permissions` | JSON object or CLI `key=value` pairs | no | Permission names mapped to access levels. GitHub defines the allowed levels for each permission: for example, `contents` supports `read` and `write`, while `organization_custom_properties` also supports `admin`. See [GitHub's installation token request parameters](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app). |

On the CLI, separate pairs with commas in one `permissions=` argument or repeat the argument
with one pair each. Each permission name and access level must be non-empty; malformed pairs and
comma-separated pairs embedded in a JSON object value return HTTP 400.

At least one of `installation_id` or `org_name` is required; omitting both returns an HTTP 400
error response (`installation_id or org_name is a required parameter`). A negative
`installation_id` is rejected with HTTP 400 (`installation_id must not be negative`), even when
`org_name` is also set, and nothing is sent to GitHub.

`repositories`, `repository_ids`, and `permissions` are optional: omit a field to leave that
dimension unconstrained. Passing an explicit empty value (`[]`, `{}`, `""`, or `null`) returns an
HTTP 400 error response rather than minting an unconstrained token, because GitHub treats a missing
constraint as full installation access and OpenBao policy `allowed_parameters` permits empty lists.

Input validation runs before the GitHub client is initialised, so invalid requests return the same
HTTP 400 error even when `github/config` is not configured. Once input is valid, calling this
endpoint while `app_id` or `prv_key` is missing from `github/config` returns HTTP 400 naming the
missing fields.

**Response fields:** the GitHub installation access token API response (`token`, `expires_at`,
`permissions`, `repositories`, etc. — see
[GitHub's create-an-installation-access-token docs](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app)
for the full upstream shape), plus:

| Field | Description |
|---|---|
| `installation_id` | The installation ID the token was minted against (always present, even if you supplied `org_name`). |
| `org_name` | Echoed back only if you supplied it in the request. |
| `hashed_token` | SHA-256 digest of the token, base64-encoded — for correlating with GitHub audit-log entries without storing the raw token. |

If `exclude_repository_metadata` is set on the engine config, `repositories` in the response is
reduced to bare names rather than full repository objects.

A token response exceeding 8388608 bytes is rejected. GitHub may have created a token, but no
OpenBao lease is issued for the rejected response. A response with a missing, invalid or expired
`expires_at` is also rejected; the engine attempts to revoke the token. GitHub API errors use the
same sanitised, bounded response body described under [`github/installations`](#get-githubinstallations).

**Lease:** the response carries an OpenBao lease whose TTL is computed from GitHub's `expires_at`
(time remaining until expiry at the moment of the call). Revoking the lease
(`bao lease revoke <lease_id>`) calls GitHub's token revocation endpoint immediately — see
[Revocation](#revocation-secret-type-github_token) below.

## `github/permissionset/:name`

Store, inspect, or remove a named, fixed token request. See
[Permission Sets](../permission-sets.md) for the concept and why you'd use it.

### `POST /github/permissionset/:name` (create/update)

Same field set as `github/token` above (`installation_id`, `org_name`, `repositories`,
`repository_ids`, `permissions`), stored under `:name` rather than used immediately. `CREATE` and
`UPDATE` are equivalent — writing an existing name overwrites the stored request.

Passing a negative `installation_id` returns HTTP 400 (`installation_id must not be negative`)
without saving the permission set, even when `org_name` is also set. Passing an explicit empty
value (`[]`, `{}`, `""`, or `null`) for `repositories`, `repository_ids`, or `permissions` returns
an HTTP 400 error response without saving the permission set; omit a constraint field to leave it
unconstrained.

### `GET /github/permissionset/:name` (read)

Returns the stored token-request fields for `:name`: `installation_id`, `org_name`, `repositories`,
`repository_ids`, `permissions`. Reading a name that doesn't exist returns an empty response, not
an error.

### `DELETE /github/permissionset/:name`

Removes the stored permission set.

## `LIST /github/permissionsets`

Lists the names of every stored permission set (`bao list github/permissionsets`).

**Parameters:** optional query fields `after` (list entries after this name, which need not exist)
and `limit` (maximum number of entries to return).

**Response:** a `keys` array of permission set names.

## `POST /github/token/:permissionset` (also readable via `GET`)

Mint a token using a stored [permission set](../permission-sets.md)'s fixed request — no scope
parameters accepted; the request always comes from what was stored under `:permissionset`.

**Parameters:**

| Field | Type | Required |
|---|---|---|
| `permissionset` | string (path segment) | yes |

Requesting a `:permissionset` that does not exist returns HTTP 400 naming the missing set. The
permission set lookup runs before client initialisation, so an unknown permission set returns the
same HTTP 400 even when `github/config` is not configured. When the permission set exists but
`app_id` or `prv_key` is missing from `github/config`, the endpoint returns HTTP 400 naming the
missing fields. Response shape is identical to `github/token` above.

## Revocation (secret type `github_token`)

Every token minted by this engine is registered as an OpenBao secret of internal type
`github_token`. Revoking the corresponding lease sends a `DELETE` to GitHub's installation-token
revocation endpoint with the token as a bearer credential. GitHub has no token *renewal*
mechanism, so this secret type supports revoke only — there is no renew callback.

A revocation is treated as successful both when GitHub returns 2xx and when it returns 401 (which
GitHub returns for a token that no longer exists — already revoked or already expired), since both
outcomes mean the token is no longer usable.
