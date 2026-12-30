# Loop: openbao-plugin-secrets-github
tier: guarded
gate: just check
ci-required: ci-success
ci-budget: 10m
grafana-stack: none
tracker: github
landing: pr
guarded-paths: github/backend.go, github/client.go, github/config.go, github/path.go, github/path_config.go, github/path_permission_set.go, github/path_token.go, github/path_token_permission_set.go, github/revocation.go, Containerfile, .github/privacy/**, .github/workflows/arm-automerge.yml, .github/workflows/auto-rc.yml, .github/workflows/broker-connectivity-probe.yml, .github/workflows/ghcr-cleanup.yml, .github/workflows/publish.yml, .github/workflows/release-please.yml, LOOP.md

The tracker working model is `~/repos/agent-docs/docs/github-tracker.md` (maintainers only).

Public repository and a credential broker: issues are public, so no App or installation ID, key
or token material, tailnet address, JWT role name or ACL policy body in any issue, pull request or doc. Run `just`
with stdin from `/dev/null`. Engine layout, the `-X` injections and the two camden seams are in
`AGENTS.md`.

## Focused red proof

Dispatch the pushed comparator and fix SHAs in parallel with the same selector. Check that the
selected test fails as expected on the comparator and passes on the fix. Required PR checks still apply.

```sh
gh workflow run red-proof.yml --repo rknightion/openbao-plugin-secrets-github -f ref="$sha" -f package=./github -f run_pattern='^TestBackend_PathInfoRead$'
```

## Queue

- The queue is open issues labelled `ready`.
  List it with `gh issue list --repo rknightion/openbao-plugin-secrets-github --state open --label ready`.
- A charter selects among ready issues by kind, area, repo-local labels and priority (`p1` to `p3`).
  Never queue a `needs-owner` or
  `needs-triage` issue, nor the Renovate Dependency Dashboard (#21).
- A queue row names the issue as `#N`. A legacy board id (`OBG-0001`) resolves with `just issue <ID>`;
  `.github/tracker/id-map.json` is the map. Issue numbers below #95 are older issues and pull
  requests, not the board.

## Credentials

- The live OpenBao on camden and the real GitHub App belong to the root. The default
  `just test-integration </dev/null` run uses a local OpenBao dev server with a stubbed GitHub API,
  needs no GitHub credentials, and runs in CI's `integration` job. Setting `BASE_URL` points
  `integration_test.go` (`//go:build integration`) at a real API, which stays maintainer-only.

## Traps

- `just check` is not the whole CI: the `test` job also runs the `docs-check` step, and `ci-success`
  needs `test`, `integration`, `image` and `zizmor` (`zizmor` runs on push to `main`; pull requests
  run privacy sweep, actionlint, enforcing Zizmor and dependency review in `pr-metadata.yml`). `govulncheck ./...` and the
  `hashicorp/vault` import check run inside `just check` (there is no separate `vuln` job). A red
  `just audit` or `test` job can be a newly published stdlib CVE with no code change: read the
  finding before assigning it.
- CI's `test` job runs `just check`, whose `lint` recipe runs `golangci-lint run ./...` against
  `.golangci.yml`. Lint findings fail the `test` job.
- `go build -ldflags -X` on an unresolvable symbol path is ignored without error. A task touching
  `publish.yml`, the injected symbols or the module path closes only on `/info` returning non-empty
  values from a real published artefact, never on a green build.
- Two changes that look local: renaming or adding a path that collides with the
  `github-app-broker/token/*` prefix reopens an unrestricted mint through an ACL outside this repo,
  and bumping the `go` directive changes the release hash camden pins. A task touching either says so
  in its return.
- A lane inventing a path name, a `PathsSpecial.Unauthenticated` entry or a permission-set default is
  deciding who can mint tokens: stop and return the question.
- Work that would change nothing in this repo (deployment, ACL policy, CI-onboarding for camden)
  belongs on the camden tracker, not here.
- Never re-run `publish.yml` for a version camden pinned; cut a new one.
- A lane brief forbids destructive git by name (`checkout -- .`, `restore`, `stash`, `clean`,
  `reset --hard`, `worktree remove`) as well as commit and push.

## Mutexes

- One lane per `path_<name>.go` plus its test. `github/backend.go` (the `Paths` registry) is a wiring
  pass: freeze pattern constants and field names first, then register everything once.
- Single owner: `go.mod` and `go.sum`, each `.github/workflows/*` file (`ci.yml` one lane only),
  `AGENTS.md` (root only; `CLAUDE.md` stays a one-line import).
- release-please owns `CHANGELOG.md` and `.release-please-manifest.json`: no lane touches them.
- `broker-connectivity-probe.yml` (manual, exercises live tailnet and OpenBao auth), publishing to
  ghcr and cutting a release: root, one at a time.
