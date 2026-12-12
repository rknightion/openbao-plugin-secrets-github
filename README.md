# openbao-plugin-secrets-github

An [OpenBao](https://openbao.org) secrets engine that mints short-lived,
permission-scoped GitHub App installation tokens. The App's private key stays
inside OpenBao and is never handed to a client.

This is a fork of
[`martinbaillie/vault-plugin-secrets-github`](https://github.com/martinbaillie/vault-plugin-secrets-github)
(Apache-2.0) ported to the OpenBao SDK. The engine's API is unchanged from
upstream — see upstream's README for the full path reference. Track upstream
via the `upstream` git remote.

## Why

A GitHub App private key stored as a CI secret can be read by any code running
in that workflow, used from anywhere, and stays valid until rotated. Brokering
it means a workflow authenticates by OIDC and receives a token that expires in
about an hour and carries only the permissions that workflow declared.

## Install

On OpenBao 2.7+, pin the plugin by OCI manifest digest in `openbao.hcl` (replace
`vX.Y.Z` and `<digest>` with a published release tag and image manifest digest):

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

On ARM64 hosts, OpenBao 2.7.x cannot resolve the image index of `v0.1.7` and earlier releases
(`no child with platform linux/arm64/v8 in index`), because those indexes list `linux/arm64`
without the `v8` variant. For those releases, pin the digest of the `linux/arm64` platform
manifest, which `docker buildx imagetools inspect <image>` lists, instead of the index digest.
Later releases publish the variant, so the index digest works on ARM64.

`plugin_directory` must be writable by the OpenBao process. If you run OpenBao
with a read-only root filesystem, mount a writable volume there.

See [docs/installation.md](docs/installation.md) for OpenBao 2.5 and 2.6
configuration, standalone image extraction, and manual catalog registration.

## Build

```bash
just setup
just check
```

See `just --list` for the full task surface, including formatting, linting, the vulnerability scan,
and the Containerfile image build.

## Licence

Apache-2.0. See `LICENSE` and `NOTICE`.
