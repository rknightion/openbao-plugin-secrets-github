---
title: Installation
description: Build the plugin binary or pull the container image, and register it with OpenBao.
kind: guide
reader: operator
---

# Installation

There are two ways to get an `openbao-plugin-secrets-github` binary, and one final step -
registering it with OpenBao - that every route ends with.

## Option A: build from source

```sh
just setup
just check
just build
```

Requires the Go version pinned in `go.mod`; `just build` produces an unstripped binary with no build
metadata baked in. The `/github/info` path (see [Reference: API](reference/api.md#get-githubinfo))
will report empty version fields unless you inject them yourself with `-ldflags`, matching what the
release build does (see `.github/workflows/publish.yml` in the repository for the exact `-X`
injections against `github.projectName`, `github.projectVersion`, `github.projectDocs`, and the
`prometheus/common/version` package).

## Option B: prebuilt container image

Released versions publish a `scratch`-based container image (replace `vX.Y.Z` with a published
release tag):

```sh
docker pull ghcr.io/rknightion/openbao-plugin-secrets-github:vX.Y.Z
```

The image contains only the statically linked binary at `/openbao-plugin-secrets-github` plus
`/LICENSE` and `/NOTICE` - no shell, no package manager. Pull the binary back out if you need it
standalone:

```sh
docker create --platform linux/amd64 --name extract ghcr.io/rknightion/openbao-plugin-secrets-github:vX.Y.Z
docker cp extract:/openbao-plugin-secrets-github ./openbao-plugin-secrets-github
docker rm extract
```

Images are built for `linux/amd64` and `linux/arm64`.

## Registering the plugin with OpenBao

### OpenBao 2.7+: declarative OCI download (recommended)

OpenBao 2.7+ supports OCI manifest digest pinning and automatic `binary_name` detection from
the image's `ENTRYPOINT`. Because `Containerfile` sets
`ENTRYPOINT ["/openbao-plugin-secrets-github"]`, you can pin the image by tag and digest in
`openbao.hcl` without specifying `version`, `binary_name`, or `sha256sum` (replace `vX.Y.Z` and
`<digest>` with the release tag and image manifest digest):

```hcl
plugin_directory     = "/openbao/plugins"
plugin_auto_download = true

plugin "secret" "github" {
  image = "ghcr.io/rknightion/openbao-plugin-secrets-github:vX.Y.Z@sha256:<digest>"
}
```

OpenBao defaults `plugin_auto_download` to `false`. Setting `plugin_auto_download = true` downloads
plugins on server startup and `SIGHUP`; if you leave it `false`, run
`bao plugin init -config=/path/to/openbao.hcl` before starting OpenBao to download the plugin into
`plugin_directory`. (`plugin_auto_register` defaults to `true`, so OpenBao registers downloaded
plugins on startup automatically.)

When `image` is pinned by OCI manifest digest (`@sha256:<digest>`), `sha256sum` is **optional**:
you can still set it as defence-in-depth to revalidate the extracted binary on disk before
execution, but it is required only when using an unpinned tag.

On ARM64 hosts, OpenBao 2.7.x cannot resolve the image index of `v0.2.0` and earlier releases
(`no child with platform linux/arm64/v8 in index`), because those indexes list `linux/arm64`
without the `v8` variant. For those releases, pin the digest of the `linux/arm64` platform
manifest, which `docker buildx imagetools inspect <image>` lists, instead of the index digest.
Images built with the current release workflow publish the variant, so the index digest works on
ARM64.

`plugin_directory` must be writable by the OpenBao process. If OpenBao runs with a read-only root
filesystem, mount a writable volume at that path.

### Unpinned tags or OpenBao 2.5 and 2.6

If you use an unpinned image tag, or run OpenBao 2.5 or 2.6, `sha256sum` is **required** (and
OpenBao 2.5 and 2.6 also require `version` and `binary_name`):

```hcl
plugin_directory     = "/openbao/plugins"
plugin_auto_download = true

plugin "secret" "github" {
  image       = "ghcr.io/rknightion/openbao-plugin-secrets-github"
  version     = "vX.Y.Z"
  binary_name = "openbao-plugin-secrets-github"
  sha256sum   = "<binary sha256 from the release checksums file>"
}
```

`sha256sum` is the checksum of the extracted **binary**, not the container image's digest - take
it from the release's `checksums.txt` on GitHub, matching your platform
(`openbao-plugin-secrets-github_linux_amd64` or `_linux_arm64`).

### Manual registration (any OpenBao/Vault-compatible version)

Place the binary in the configured `plugin_directory`, then register it in the catalog with its
checksum:

```sh
sha256sum /openbao/plugins/openbao-plugin-secrets-github
bao write sys/plugins/catalog/secret/openbao-plugin-secrets-github \
    sha_256=<sha256 from the command above> \
    command=openbao-plugin-secrets-github
```

Then enable it as a secrets engine:

```sh
bao secrets enable -path=github -plugin-name=openbao-plugin-secrets-github plugin
```

## OpenBao version compatibility

The plugin is built against the OpenBao Go SDK (`github.com/openbao/openbao/sdk/v2`) and served
with `plugin.ServeMultiplex`, OpenBao's multiplexing plugin protocol. The self-managed
`sys/plugins/catalog` registration path works against any OpenBao (or HashiCorp Vault) release
that speaks the same plugin protocol; the `plugin "secret" "github"` declarative block in
`openbao.hcl` - which fetches and verifies the image for you - requires **OpenBao 2.5 or later**
(and **OpenBao 2.7 or later** for manifest digest pinning without `version`, `binary_name`, or
`sha256sum`).

CI verifies the source tree carries no `hashicorp/vault` SDK import, so the plugin only ever
depends on the OpenBao SDK — a stray Vault SDK import would be a regression toward the pre-fork
codebase, not a compatibility feature.
