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
metadata baked in. Running the binary with `--version` or `-version` prints its embedded name,
version, and commit (`openbao-plugin-secrets-github dev (commit unknown)` for a local `just build`
binary). The `/github/info` path (see [Reference: API](reference/api.md#get-githubinfo))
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

OpenBao 2.5 and 2.6 are expected to work based on the plugin protocol, but are not tested.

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

Both declarative examples register the plugin as `github`. After registration,
[enable the secrets engine](getting-started.md#1-enable-the-secrets-engine) using that catalog name.

### Manual registration (any OpenBao/Vault-compatible version)

Place the binary in the configured `plugin_directory`, then register it in the catalog as
`openbao-plugin-secrets-github` with its checksum and release version:

```sh
SHASUM=$(sha256sum /openbao/plugins/openbao-plugin-secrets-github | cut -d ' ' -f1)
bao plugin register \
    -sha256="$SHASUM" \
    -command="openbao-plugin-secrets-github" \
    -version="vX.Y.Z" \
    secret openbao-plugin-secrets-github
```

For release binaries, `-version` must match the tag the binary reports to OpenBao (`openbao-plugin-secrets-github --version` prints it); OpenBao rejects a mismatch. A binary built locally with `just build` carries no version metadata, so omit `-version` when registering a development build.

Then enable it with the same catalog name. The mount path is still `github`:

```sh
bao secrets enable -path=github -plugin-name=openbao-plugin-secrets-github plugin
```

## Upgrading and rolling back

### Upgrade with versioned binaries

If you registered the binary manually, register the new version under the same catalog name.
This example uses `openbao-plugin-secrets-github`. Keep the active binary in place so you can
switch versions or roll back without re-downloading:

1. Place the new binary in `plugin_directory` under a versioned filename such as `openbao-plugin-secrets-github-vX.Y.Z`, leaving the previous binary intact.
2. Register the new version in OpenBao's plugin catalog:

    ```sh
    SHASUM=$(sha256sum /openbao/plugins/openbao-plugin-secrets-github-vX.Y.Z | cut -d ' ' -f1)
    bao plugin register \
        -sha256="$SHASUM" \
        -command="openbao-plugin-secrets-github-vX.Y.Z" \
        -version="vX.Y.Z" \
        secret openbao-plugin-secrets-github
    ```

3. Tune the mount to the target version and reload it:

    ```sh
    bao secrets tune -plugin-version="vX.Y.Z" github
    bao plugin reload -mounts=github/
    ```

4. Confirm the mount is running the expected build:

    ```sh
    bao read github/info
    bao secrets list -detailed
    ```

Stored `github/config`, permission sets, and active leases stay in OpenBao storage across the version switch. When upgrading from a release earlier than `v0.2.0`, review [Security](security.md#token-lifetime-and-revocation) for lease revocation requirements before switching binaries.

### Upgrade with declarative OCI configuration

1. Update the `plugin "secret" "github"` block in `openbao.hcl` with the new release tag and manifest digest (and `version` / `sha256sum` if set).
2. Download the new binary and register it under the same `github` catalog name before tuning the mount:

    - **When `plugin_auto_download = true`**: send `SIGHUP` to OpenBao so it downloads and (when `plugin_auto_register = true`, the default) registers the new version automatically. If `plugin_auto_register = false`, register it manually with `bao plugin register` as shown below.
    - **When `plugin_auto_download = false`**: run `bao plugin init -config=/path/to/openbao.hcl` to download the OCI plugin binary into `plugin_directory`. `bao plugin init` only downloads the binary and does **not** register it in OpenBao's plugin catalog, so next either send `SIGHUP` to OpenBao to register it automatically (when `plugin_auto_register = true`) or explicitly register the new version with `bao plugin register`:

        ```sh
        SHASUM=$(sha256sum /openbao/plugins/<downloaded-binary> | cut -d ' ' -f1)
        bao plugin register \
            -sha256="$SHASUM" \
            -command="<downloaded-binary>" \
            -version="vX.Y.Z" \
            secret github
        ```

3. Existing mounts continue running their current plugin version until you tune and reload them:

    ```sh
    bao secrets tune -plugin-version="vX.Y.Z" github
    bao plugin reload -mounts=github/
    ```

### Cluster reload order

On a multi-node cluster, apply the steps in order:

1. Stage the new binary (or updated declarative configuration and downloaded binary) on **every** node before running `bao secrets tune`. Any node that does not yet hold the binary for the tuned version loses the mount and returns `404` until the binary is present and reloaded there.
2. Reload all cluster nodes together by adding `-scope=global`:

    ```sh
    bao plugin reload -mounts=github/ -scope=global
    ```

    Without `-scope=global`, only the node receiving the request reloads while other nodes continue serving the earlier version.
3. Check `bao read github/info` against each node directly, because `github/info` reports the build running on the node that answers the request.

### Rolling back

With the previous binary still in `plugin_directory` and registered under its release version, switch the mount back and reload it:

```sh
bao secrets tune -plugin-version="v<previous>" github
bao plugin reload -mounts=github/
```

Add `-scope=global` on a cluster, then confirm the active version on each node with `bao read github/info`.

## OpenBao version compatibility

The plugin is built against the OpenBao Go SDK (`github.com/openbao/openbao/sdk/v2`) and served
with `plugin.ServeMultiplex`, OpenBao's multiplexing plugin protocol. The self-managed
`sys/plugins/catalog` registration path works against any OpenBao (or HashiCorp Vault) release
that speaks the same plugin protocol; the `plugin "secret" "github"` declarative block in
`openbao.hcl` - which fetches and verifies the image for you - requires **OpenBao 2.5 or later**
(and **OpenBao 2.7 or later** for manifest digest pinning without `version`, `binary_name`, or
`sha256sum`).

OpenBao 2.5 and 2.6 are expected to work based on the plugin protocol, but neither is tested.
The CI integration job uses the OpenBao version pinned in
[`justfile`](https://github.com/rknightion/openbao-plugin-secrets-github/blob/main/justfile).

CI verifies the source tree carries no `hashicorp/vault` SDK import, so the plugin only ever
depends on the OpenBao SDK — a stray Vault SDK import would be a regression toward the pre-fork
codebase, not a compatibility feature.
