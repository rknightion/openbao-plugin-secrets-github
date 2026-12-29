# openbao-plugin-secrets-github - GitHub App secrets engine for OpenBao

[![Documentation](https://img.shields.io/badge/docs-m7kni.io-003f40?style=flat)](https://m7kni.io/openbao-plugin-secrets-github/)
[![Latest Release](https://img.shields.io/github/v/release/rknightion/openbao-plugin-secrets-github?style=flat)](https://github.com/rknightion/openbao-plugin-secrets-github/releases/latest)
[![CI](https://github.com/rknightion/openbao-plugin-secrets-github/actions/workflows/ci.yml/badge.svg)](https://github.com/rknightion/openbao-plugin-secrets-github/actions/workflows/ci.yml)
[![Container Image](https://img.shields.io/badge/ghcr.io-linux%2Famd64%20%7C%20arm64-003f40?style=flat)](https://github.com/rknightion/openbao-plugin-secrets-github/pkgs/container/openbao-plugin-secrets-github)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/rknightion/openbao-plugin-secrets-github/badge)](https://scorecard.dev/viewer/?uri=github.com/rknightion/openbao-plugin-secrets-github)
[![Licence](https://img.shields.io/github/license/rknightion/openbao-plugin-secrets-github?style=flat)](LICENSE)

An [OpenBao](https://openbao.org) secrets engine that mints short-lived,
permission-scoped GitHub App installation tokens for CI jobs and services.
It supports GitHub.com and [GitHub Enterprise Server](docs/configuration.md#githubconfig).
The App's private key stays inside OpenBao's seal-wrapped storage.

[Mint your first token](#quick-start) or see the [installation guide](docs/installation.md)
for supported OpenBao versions and registration options.

This is an independently maintained fork of
[`martinbaillie/vault-plugin-secrets-github`](https://github.com/martinbaillie/vault-plugin-secrets-github)
(Apache-2.0) ported natively to the OpenBao SDK (`github.com/openbao/openbao/sdk/v2`)
and packaged as a multi-architecture `scratch` OCI image. OpenBao 2.5 and 2.6
are expected to work based on the plugin protocol, but are not tested. The
plugin is not validated against HashiCorp Vault; CI enforces that no
`hashicorp/vault` SDK import remains in the codebase.

## Why

A GitHub App private key stored as a CI secret can be read by any code running
in that workflow, used from anywhere, and stays valid until rotated. Brokering
token issuance through OpenBao means a workflow authenticates by OIDC (or
another OpenBao auth method) and receives a `ghs_` installation token that
expires in about an hour, carries only the repositories and permissions allowed
by policy, and can be revoked immediately through its OpenBao lease.

## How it works

```mermaid
sequenceDiagram
    participant Caller as Caller (CI / Service)
    participant OpenBao as OpenBao (github secrets engine)
    participant GitHub as GitHub API

    Caller->>OpenBao: Authenticate and read github/token/ci-release
    Note over OpenBao: Private key stays in seal-wrapped storage
    OpenBao->>GitHub: POST /app/installations/{id}/access_tokens (App JWT + stored scope)
    GitHub-->>OpenBao: Short-lived ghs_ token + expiry
    OpenBao-->>Caller: ghs_ token + OpenBao lease
    Note over OpenBao,GitHub: bao lease revoke calls DELETE /installation/token
```

## Key capabilities

- **Write-once App private key** - Stored in OpenBao's seal-wrapped storage at
  `github/config`; reads return `<configured>` and never expose key material.
- **Server-side permission sets** - Fix `installation_id` or `org_name`,
  `repositories`, `repository_ids`, and `permissions` under
  `github/permissionset/<name>`, then grant callers access only to
  `github/token/<name>` so they cannot widen their own scope.
- **Lease-backed revocation** - Every minted token carries an OpenBao lease
  matching GitHub's `expires_at`; revoking the lease immediately revokes the
  token at GitHub.
- **GitHub Enterprise Server support** - Point `base_url` on `github/config` at
  a self-hosted GitHub Enterprise Server API endpoint.
- **Declarative OCI distribution** - Published to GHCR as a `scratch` image for
  `linux/amd64` and `linux/arm64`, alongside release binaries and SHA-256
  checksums.
- **Prometheus metrics and Grafana dashboard** - Exposes bounded-cardinality
  metrics on `github/metrics` and ships a ready-to-import
  [`dashboard.json`](dashboard.json).

## Quick start

You need an OpenBao server you can administer and a GitHub App installed on the
repositories you want to access. Check the [prerequisites](docs/getting-started.md#prerequisites)
for the App credentials and installation details to have on hand.

### 1. Register the plugin (OpenBao 2.7+)

Pin the plugin by OCI manifest digest in `openbao.hcl` (replace `vX.Y.Z` and
`<digest>` with a published release tag and image manifest digest):

```hcl
plugin_directory     = "/openbao/plugins"
plugin_auto_download = true

plugin "secret" "github" {
  image = "ghcr.io/rknightion/openbao-plugin-secrets-github:vX.Y.Z@sha256:<digest>"
}
```

OpenBao defaults `plugin_auto_download` to `false`. Set `plugin_auto_download = true`
to download plugins on startup and `SIGHUP`, or leave it `false` and run
`bao plugin init -config=openbao.hcl` manually before starting OpenBao.

Because `Containerfile` sets `ENTRYPOINT ["/openbao-plugin-secrets-github"]` and the
`image` carries both tag and manifest digest, `version`, `binary_name`, and
`sha256sum` can all be omitted on OpenBao 2.7+. When pinned by OCI digest,
`sha256sum` (the checksum of the extracted binary from the release's
`checksums.txt`, not the image digest) is optional defence-in-depth; it is
required only when using an unpinned tag.

On ARM64 hosts, OpenBao 2.7.x cannot resolve the image index of `v0.2.0` and earlier releases
(`no child with platform linux/arm64/v8 in index`), because those indexes list `linux/arm64`
without the `v8` variant. For those releases, pin the digest of the `linux/arm64` platform
manifest, which `docker buildx imagetools inspect <image>` lists, instead of the index digest.
Images built with the current release workflow publish the variant, so the index digest works on
ARM64.

`plugin_directory` must be writable by the OpenBao process. If you run OpenBao
with a read-only root filesystem, mount a writable volume there.

See [Installation](https://m7kni.io/openbao-plugin-secrets-github/installation/)
([`docs/installation.md`](docs/installation.md)) for OpenBao 2.5 and 2.6
configuration, standalone image extraction, and manual catalog registration.

### 2. Enable, configure, and mint a scoped token

The declarative block registers the plugin as `github`. If you enabled the mount
using the manual registration instructions, skip `bao secrets enable` below.
Store the GitHub App credentials as a PEM-encoded RSA private key in PKCS#1
`RSA PRIVATE KEY` or PKCS#8 `PRIVATE KEY` format:

```sh
bao secrets enable -path=github -plugin-name=github plugin

bao write github/config \
    app_id=123456 \
    prv_key=@path/to/app-private-key.pem
```

Create a server-side permission set so callers cannot widen their scope, then
mint an installation token against it:

```sh
bao write github/permissionset/ci-release \
    installation_id=87654321 \
    repositories=my-repo \
    permissions=contents=write,pull_requests=write

bao read github/token/ci-release
```

For direct ad-hoc token requests (`github/token`) and policy hardening guidance,
see [Getting started](https://m7kni.io/openbao-plugin-secrets-github/getting-started/)
and [Security](https://m7kni.io/openbao-plugin-secrets-github/security/).

## Documentation

Full documentation is published at
[m7kni.io/openbao-plugin-secrets-github](https://m7kni.io/openbao-plugin-secrets-github/)
and sourced from [`docs/`](docs/):

| Guide | Covers |
| --- | --- |
| [Getting started](https://m7kni.io/openbao-plugin-secrets-github/getting-started/) | Enabling the mount, configuring the GitHub App, and minting a first token |
| [Installation](https://m7kni.io/openbao-plugin-secrets-github/installation/) | OpenBao version compatibility, plugin registration, OCI images, and building from source |
| [Configuration](https://m7kni.io/openbao-plugin-secrets-github/configuration/) | Engine configuration fields, defaults, and GitHub Enterprise Server setup |
| [Permission sets](https://m7kni.io/openbao-plugin-secrets-github/permission-sets/) | Pinning installation, repositories, and permissions server-side |
| [API reference](https://m7kni.io/openbao-plugin-secrets-github/reference/api/) | Every exposed path, request field, and response shape |
| [Observability](https://m7kni.io/openbao-plugin-secrets-github/observability/) | Prometheus metrics on `github/metrics` and importing `dashboard.json` |
| [Security](https://m7kni.io/openbao-plugin-secrets-github/security/) | Threat model, ACL policy boundaries, and lease revocation |
| [Troubleshooting](https://m7kni.io/openbao-plugin-secrets-github/troubleshooting/) and [FAQ](https://m7kni.io/openbao-plugin-secrets-github/faq/) | Common errors, compatibility questions, and operational notes |

## Build

```sh
just setup
just check
```

See `just --list` for the full task surface, including formatting, linting,
vulnerability scanning, integration tests against a local OpenBao server, and
the `Containerfile` image build.

## Licence

Apache-2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
