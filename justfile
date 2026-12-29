set shell := ["bash", "-euo", "pipefail", "-c"]

# Reviewed source-gate tool versions shared by every installation path.
# renovate: datasource=github-releases depName=golangci/golangci-lint
golangci_lint_version := "2.16.0"

# renovate: datasource=go depName=golang.org/x/vuln
govulncheck_version := "1.11.0"

# renovate: datasource=go depName=golang.org/x/tools
goimports_version := "0.54.0"

# renovate: datasource=github-releases depName=openbao/openbao
bao_version := "2.7.4"

tools := justfile_directory() / ".tools"
export PATH := tools + ":" + env('PATH')

# show the task surface
default:
    @just --list

# install the Go module dependencies and pinned local task tools into .tools/
setup:
    go mod download
    mkdir -p "{{ tools }}"
    GOBIN="{{ tools }}" go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v{{ golangci_lint_version }}
    GOBIN="{{ tools }}" go install golang.org/x/vuln/cmd/govulncheck@v{{ govulncheck_version }}
    GOBIN="{{ tools }}" go install golang.org/x/tools/cmd/goimports@v{{ goimports_version }}

# Install pinned source-gate tools and warm the Go build cache for Cursor Cloud.
[script('bash')]
cloud-bootstrap:
    set -euo pipefail
    just setup </dev/null
    go build -mod=readonly -o /dev/null ./...
    CGO_ENABLED=1 go test -mod=readonly -race -cover -c -o /dev/null ./...

# format Go source and this justfile in place
[group('check')]
fmt:
    gofmt -l -s -w .
    goimports -w .
    just --fmt

# verify Go source and this justfile are formatted without mutating files
[group('check')]
fmt-check:
    @test -z "$(gofmt -l -s .)" || { gofmt -l -s .; echo "run: just fmt"; exit 1; }
    @test -z "$(goimports -l .)" || { goimports -l .; echo "run: just fmt"; exit 1; }
    just --fmt --check

# run static analysis and compile the integration-test build tag
[group('check')]
[no-exit-message]
lint:
    golangci-lint config verify
    golangci-lint run --build-tags=integration ./...
    go vet ./...
    go vet -tags integration ./...

# verify this fork never re-imports the HashiCorp Vault SDK
[group('check')]
[no-exit-message]
verify-no-vault-sdk:
    ! grep -rn "hashicorp/vault" --include='*.go' .
    ! grep -n "hashicorp/vault" go.mod

# scan dependencies with the module's own Go toolchain, not govulncheck-action
[group('check')]
[no-exit-message]
audit:
    govulncheck ./...

# build a local development binary without release metadata
[group('build')]
build:
    go build -o openbao-plugin-secrets-github .

# run the test suite; pass an optional top-level test filter
[group('check')]
test filter="":
    go build ./...
    CGO_ENABLED=1 go test -race -coverprofile=coverage.out {{ if filter == "" { "./..." } else { "-run " + quote(filter) + " ./..." } }}

# run integration tests against a real local OpenBao server with zero silent skips
[group('check')]
[script('bash')]
test-integration:
    set -euo pipefail
    os="$(uname -s | tr '[:upper:]' '[:lower:]')"
    case "$os" in
      linux|darwin) ;;
      *) echo "error: unsupported OS: $os" >&2; exit 1 ;;
    esac
    arch="$(uname -m)"
    case "$arch" in
      x86_64|amd64) arch=amd64 ;;
      aarch64|arm64) arch=arm64 ;;
      *) echo "error: unsupported arch: $arch" >&2; exit 1 ;;
    esac

    version="{{ bao_version }}"
    tools_dir="{{ tools }}/openbao-${version}"
    bao_bin="${tools_dir}/bao"
    tarball="openbao_${version}_${os}_${arch}.tar.gz"
    base_url="https://github.com/openbao/openbao/releases/download/v${version}"

    if [[ ! -x "$bao_bin" ]]; then
      mkdir -p "$tools_dir"
      curl -fsSL "${base_url}/${tarball}" -o "${tools_dir}/${tarball}"
      curl -fsSL "${base_url}/checksums.txt" -o "${tools_dir}/checksums.txt"
      expected="$(grep -E "^[0-9a-f]{64}[[:space:]]+${tarball//./\\.}$" "${tools_dir}/checksums.txt" || true)"
      if [[ -z "$expected" ]]; then
        echo "error: checksum entry not found for ${tarball}" >&2
        exit 1
      fi
      if command -v sha256sum >/dev/null 2>&1; then
        (cd "$tools_dir" && printf '%s\n' "$expected" | sha256sum -c -)
      else
        (cd "$tools_dir" && printf '%s\n' "$expected" | shasum -a 256 -c -)
      fi
      tar -xzf "${tools_dir}/${tarball}" -C "$tools_dir" bao
      chmod +x "$bao_bin"
    fi
    export PATH="${tools_dir}:${PATH}"

    tmpdir="$(mktemp -d)"
    # OpenBao checks the physical plugin path, including on macOS where /var is a symlink.
    tmpdir="$(cd "$tmpdir" && pwd -P)"
    bao_pid=""
    cleanup() {
      if [[ -n "$bao_pid" ]]; then
        kill "$bao_pid" 2>/dev/null || true
        wait "$bao_pid" 2>/dev/null || true
      fi
      rm -rf "$tmpdir"
    }
    trap cleanup EXIT

    mkdir -p "$tmpdir/plugins"
    plugin_bin="$tmpdir/plugins/openbao-plugin-secrets-github"
    go build -o "$plugin_bin" .

    if command -v sha256sum >/dev/null; then
      sha="$(sha256sum "$plugin_bin" | awk '{print $1}')"
    else
      sha="$(shasum -a 256 "$plugin_bin" | awk '{print $1}')"
    fi

    # Find a free consecutive port pair on 127.0.0.1 (bao -dev binds port and port+1).
    port="$(python3 -c '
    import socket
    for _ in range(50):
        s1 = socket.socket()
        s1.bind(("127.0.0.1", 0))
        p = s1.getsockname()[1]
        s2 = socket.socket()
        try:
            s2.bind(("127.0.0.1", p + 1))
            s2.close()
            s1.close()
            print(p)
            raise SystemExit(0)
        except OSError:
            s2.close()
            s1.close()
    raise SystemExit(1)
    ')"

    export OPENBAO_GITHUB_ALLOW_INSECURE_HTTP=true
    "$bao_bin" server -dev \
      -dev-root-token-id=root \
      -dev-listen-address="127.0.0.1:${port}" \
      -dev-plugin-dir="$tmpdir/plugins" >"$tmpdir/bao.log" 2>&1 &
    bao_pid=$!

    export VAULT_ADDR="http://127.0.0.1:${port}"
    export VAULT_TOKEN="root"
    export BAO_ADDR="$VAULT_ADDR"
    export BAO_TOKEN="$VAULT_TOKEN"

    ready=0
    for _ in $(seq 1 150); do
      if ! kill -0 "$bao_pid" 2>/dev/null; then
        echo "error: bao server exited unexpectedly" >&2
        cat "$tmpdir/bao.log" >&2
        exit 1
      fi
      if curl -sf "${VAULT_ADDR}/v1/sys/health" >/dev/null 2>&1; then
        ready=1
        break
      fi
      sleep 0.1
    done
    if [[ "$ready" -ne 1 ]]; then
      echo "error: timed out waiting for bao server readiness" >&2
      cat "$tmpdir/bao.log" >&2
      exit 1
    fi

    "$bao_bin" plugin register -sha256="$sha" secret openbao-plugin-secrets-github
    "$bao_bin" secrets enable -path=github openbao-plugin-secrets-github

    if ! go test -tags integration -count=1 -v -run TestIntegration ./github 2>&1 | tee "$tmpdir/test.log"; then
      echo "=== bao server log ===" >&2
      cat "$tmpdir/bao.log" >&2
      exit 1
    fi

    if grep -q -- '--- SKIP:' "$tmpdir/test.log"; then
      echo "error: integration test suite skipped one or more subtests" >&2
      grep -- '--- SKIP:' "$tmpdir/test.log" >&2
      exit 1
    fi

# run the full local pull-request gate
[group('check')]
check: fmt-check lint verify-no-vault-sdk audit test

# build the linux/amd64 binary and Containerfile image without pushing
[group('build')]
image tag="openbao-plugin-secrets-github:dev":
    mkdir -p dist
    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/openbao-plugin-secrets-github_linux_amd64 .
    docker buildx build --load --platform linux/amd64 -t {{ quote(tag) }} -f Containerfile .

# run check plus image, which needs a Docker daemon for docker buildx
[group('check')]
ci: check image

# GitHub issues and the rknightion Project; maintainers only (needs the tracker tools and credentials)
[group('tracker')]
[positional-arguments]
tracker *args:
    #!/usr/bin/env bash
    set -euo pipefail
    export TRACKER_REPO=rknightion/openbao-plugin-secrets-github TRACKER_PROJECT_OWNER=rknightion TRACKER_PROJECT=7
    export TRACKER_ISSUE_IDENTITY=app TRACKER_PROJECT_IDENTITY=user
    exec tracker-with-token "$@"

# print the issue a legacy board id (OBG-0001) became
[group('tracker')]
issue id:
    TRACKER_REPO=rknightion/openbao-plugin-secrets-github tracker legacy {{ quote(id) }}
