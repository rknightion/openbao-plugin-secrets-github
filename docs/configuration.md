---
title: Configuration
description: Every field on the openbao-plugin-secrets-github config endpoint, its type, default, and validation behaviour.
kind: reference
reader: operator
---

# Configuration

The engine has exactly one piece of configuration state, written and read at `github/config`
(adjust the path prefix if you mounted the engine somewhere other than `github`). There is no
separate config file. A process-level development override is described in
[Security](security.md#configuration-write-validation).

## `github/config`

| Field | Type | Required | Default | Description |
|---|---|---|---|---|
| `app_id` | integer | yes | — | The GitHub App's numeric Application ID. |
| `prv_key` | string | yes | none | The App's private key for signing GitHub access token requests (JWTs). Must be a PEM-encoded RSA private key in PKCS#1 (`RSA PRIVATE KEY`) or PKCS#8 (`PRIVATE KEY`) format - anything else is rejected at write time. |
| `base_url` | string | no | `https://api.github.com` | HTTPS base URL for GitHub API requests. Set this to a GitHub Enterprise Server instance's API base to target GHES instead of github.com. The URL must be absolute and include a host. |
| `exclude_repository_metadata` | boolean | no | `false` | When `true`, trims a token response's `repositories` list down to bare repository names instead of full repository metadata objects, reducing response size and memory use for installations with many repositories. |

There is **no `installation_id` field on this config path**. Installation ID is supplied per
request — either directly on [`github/token`](reference/api.md#post-githubtoken), resolved from
`org_name` on the same path, or fixed inside a [permission set](permission-sets.md). One App
configuration can mint tokens for any installation of that App; which installation is a per-call
decision, not a global setting.

### Write behaviour

- A write only persists to storage if it actually changes a value — writing the same config twice
  is a no-op on the second call, and does not invalidate the cached GitHub client.
- Any successful write (that does change something) invalidates the engine's cached GitHub client,
  so the next token request builds a fresh client from the new configuration.
- `CREATE` and `UPDATE` behave identically — this predates the OpenBao framework's existence-check
  support, so use either interchangeably.
- Deleting the config (`bao delete github/config`) removes the stored configuration entirely and
  also invalidates the cached client. Reading config afterward returns an engine still bound to the
  default `base_url`, but with no `app_id` or `prv_key` - token and installations requests return
  HTTP 400 naming the missing fields until it is reconfigured.
- Partial and staged writes are supported, and concurrent config writes and deletes are serialised
  so overlapping partial updates do not overwrite each other. Until both `app_id` and `prv_key`
  are stored, `github/token`, `github/token/:permissionset`, and `github/installations` return
  HTTP 400 naming the missing fields.

### Read behaviour

`bao read github/config` never returns the private key's value. If one is configured, the
`prv_key` field in the response reads as the literal string `<configured>`; if none is configured,
it reads as an empty string.

### Validation

- `app_id`, when supplied, must be a positive integer (`> 0`). Writing `0` or a negative value is
  rejected with HTTP 400 (`app_id must be a positive integer`) and leaves the stored configuration
  unchanged. Partial updates that omit `app_id` are allowed.
- `prv_key` is parsed as PEM and then as a PKCS#1 (`RSA PRIVATE KEY`) or PKCS#8 (`PRIVATE KEY`)
  RSA private key at write time. A key that fails the PEM or RSA private key check, or uses any
  other key type, is rejected with HTTP 400 before it is ever persisted.
- `base_url` must be an absolute HTTPS URL with a non-empty host and no user information.
  Plaintext HTTP, relative, hostless, userinfo-bearing, and malformed values are rejected with
  HTTP 400 before credentials can use them, leaving the stored configuration unchanged. Errors
  never repeat userinfo or credentials from the supplied URL.
- Local HTTP is available only through the disabled-by-default, loopback-only development
  override described in [Security](security.md#configuration-write-validation).
- Changing `base_url` when a private key (`prv_key`) is already configured requires supplying
  `prv_key` in the same request; otherwise the write is rejected with HTTP 400 and leaves the
  stored configuration unchanged (see [Security](security.md#configuration-write-validation)).
  Updating `github/config` with the same `base_url` does not require `prv_key`.
- An unrecognized field name in the request body is rejected outright (400, naming the unknown
  field(s)) — every write path on this engine validates the request against its schema before
  doing anything else.

## Private CA trust for GitHub Enterprise Server

The engine has no CA certificate field in `github/config` and verifies `base_url` TLS certificates against the system root certificates. If your GitHub Enterprise Server instance uses a certificate signed by a private certificate authority (CA), make the CA certificate trusted using either option:

- Add the CA certificate to the OpenBao host's system trust store.
- Set `SSL_CERT_FILE` to the CA certificate file path in the OpenBao server environment.

OpenBao launches the plugin binary on the OpenBao host and passes its environment to the plugin process. Either option applies to the entire OpenBao process, not a single engine mount, and requires an OpenBao restart to take effect.

## GitHub API connections

The engine attempts HTTP/2 for HTTPS connections and closes idle connections after `90s`.
Lease revocations reuse a shared transport; each lease retains its own revocation URL.
GitHub requests use the build's project name as their `User-Agent`, or
`openbao-plugin-secrets-github` when that name was not injected at build time.

## Example

```sh
bao write github/config \
    app_id=123456 \
    prv_key=@app-private-key.pem \
    base_url=https://github.example.com/api/v3 \
    exclude_repository_metadata=true
```

Omit `base_url` to use the public GitHub API.
