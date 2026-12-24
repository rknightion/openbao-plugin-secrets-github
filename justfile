set shell := ["bash", "-euo", "pipefail", "-c"]

# Reviewed source-gate tool versions shared by every installation path.
golangci_lint_version := "v2.15.0"
govulncheck_version := "v1.10.0"
goimports_version := "v0.53.0"

# show the task surface
default:
    @just --list

# install the Go module dependencies and local task tools idempotently
setup:
    go mod download
    command -v golangci-lint >/dev/null || go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@{{ golangci_lint_version }}
    command -v govulncheck >/dev/null || go install golang.org/x/vuln/cmd/govulncheck@{{ govulncheck_version }}
    command -v goimports >/dev/null || go install golang.org/x/tools/cmd/goimports@{{ goimports_version }}

# Install pinned source-gate tools and warm the Go build cache for Cursor Cloud.
[script('bash')]
cloud-bootstrap:
    set -euo pipefail
    export GOBIN="$(go env GOPATH)/bin"
    export PATH="$GOBIN:$PATH"
    go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@{{ golangci_lint_version }}
    go install golang.org/x/vuln/cmd/govulncheck@{{ govulncheck_version }}
    go install golang.org/x/tools/cmd/goimports@{{ goimports_version }}
    just setup </dev/null
    go build -mod=readonly -o /dev/null ./...
    go test -mod=readonly -race -cover -c -o /dev/null ./...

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
    go test -race -coverprofile=coverage.out {{ if filter == "" { "./..." } else { "-run " + quote(filter) + " ./..." } }}

# run integration tests against a real local OpenBao server with zero silent skips
[group('check')]
[script('bash')]
test-integration:
    set -euo pipefail
    command -v bao >/dev/null || { echo "error: bao binary not found on PATH" >&2; exit 1; }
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
    bao server -dev \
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

    bao plugin register -sha256="$sha" secret openbao-plugin-secrets-github
    bao secrets enable -path=github openbao-plugin-secrets-github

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
    docker buildx build --platform linux/amd64 -t {{ tag }} -f Containerfile .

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
