package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
)

type publishJobStep struct {
	name string
	id   string
	cond string
	uses string
	run  string
}

func extractPublishJobSteps(content string) []publishJobStep {
	lines := strings.Split(content, "\n")
	inPublish := false
	inSteps := false
	inRun := false
	runIndent := 0

	var steps []publishJobStep
	var cur *publishJobStep

	finishStep := func() {
		if cur != nil {
			steps = append(steps, *cur)
			cur = nil
		}
		inRun = false
		runIndent = 0
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))

		if !inPublish {
			if indent == 2 && trimmed == "publish:" {
				inPublish = true
			}
			continue
		}

		if inRun {
			if trimmed == "" || indent >= runIndent {
				cur.run += strings.TrimPrefix(line, strings.Repeat(" ", runIndent)) + "\n"
				continue
			}
			inRun = false
		}

		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && indent <= 2 {
			break
		}

		if !inSteps {
			if indent == 4 && trimmed == "steps:" {
				inSteps = true
			}
			continue
		}

		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && indent <= 4 {
			break
		}

		if indent == 6 && strings.HasPrefix(trimmed, "- ") {
			finishStep()
			cur = &publishJobStep{}
			setPublishJobStepAttr(cur, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
			continue
		}

		if cur == nil || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if indent == 8 {
			if trimmed == "run: |" {
				inRun = true
				runIndent = 10
				continue
			}
			setPublishJobStepAttr(cur, trimmed)
		}
	}

	finishStep()
	return steps
}

func setPublishJobStepAttr(step *publishJobStep, line string) {
	switch {
	case strings.HasPrefix(line, "name:"):
		step.name = strings.TrimSpace(strings.TrimPrefix(line, "name:"))
	case strings.HasPrefix(line, "id:"):
		step.id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
	case strings.HasPrefix(line, "if:"):
		step.cond = strings.TrimSpace(strings.TrimPrefix(line, "if:"))
	case strings.HasPrefix(line, "uses:"):
		step.uses = strings.TrimSpace(strings.TrimPrefix(line, "uses:"))
	case strings.HasPrefix(line, "run:"):
		step.run += strings.TrimSpace(strings.TrimPrefix(line, "run:")) + "\n"
	}
}

func lookupPublishStep(steps []publishJobStep, name string) (int, publishJobStep, bool) {
	for i, s := range steps {
		if s.name == name {
			return i, s, true
		}
	}
	return -1, publishJobStep{}, false
}

func TestPublishWorkflowReleaseVersion(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "publish.yml"))
	assert.NilError(t, err)
	steps := extractPublishJobSteps(string(raw))
	build, _, ok := lookupPublishStep(steps, "Build binaries")
	assert.Assert(t, ok, "publish.yml must build the release binaries")
	checksums, _, ok := lookupPublishStep(steps, "Generate checksums")
	assert.Assert(t, ok && build < checksums, "publish.yml must generate checksums after building")

	const tag = "v1.2.3-rc.4"
	const commit = "0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct {
		name    string
		version string
		commit  string
		wantErr bool
	}{
		{name: "leading v and full commit", version: tag, commit: commit},
		{name: "missing leading v", version: "1.2.3-rc.4", commit: commit, wantErr: true},
		{name: "missing commit", version: tag, commit: "unknown", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tmp := t.TempDir()
			dist := filepath.Join(tmp, "dist")
			assert.NilError(t, os.Mkdir(dist, 0o755))
			const stub = `#!/usr/bin/env bash
: <<'STRINGS'
openbao-plugin-secrets-github
STRINGS
[[ "$#" == 1 && "$1" == --version ]] || exit 2
printf 'openbao-plugin-secrets-github %s (commit %s)\n' "$STUB_VERSION" "$STUB_COMMIT"
`
			assert.NilError(t, os.WriteFile(filepath.Join(dist, "openbao-plugin-secrets-github_linux_amd64"), []byte(stub), 0o755))
			var scripts []string
			for _, step := range steps[build+1 : checksums] {
				scripts = append(scripts, step.run)
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-e", "-c", strings.Join(scripts, "\n"))
			cmd.Dir = tmp
			cmd.Env = append(os.Environ(), "RELEASE_TAG="+tag, "BUILD_COMMIT="+commit,
				"STUB_VERSION="+tc.version, "STUB_COMMIT="+tc.commit)
			out, err := cmd.CombinedOutput()
			if tc.wantErr {
				assert.Assert(t, err != nil, "publish accepted incorrect --version output: %s", out)
				assert.Assert(t, strings.Contains(string(out), "unexpected --version output"), "verification failed for the wrong reason: %s", out)
				return
			}
			assert.NilError(t, err, "publish rejected correct --version output: %s", out)
		})
	}
}

func TestCIWorkflowPushResults(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "ci.yml"))
	assert.NilError(t, err)
	step, ok := findStepByName(parseWorkflowSteps(string(raw)), "Check results")
	assert.Assert(t, ok, "ci.yml must check required job results")

	for _, skipped := range []string{"", "test", "integration", "image", "zizmor"} {
		name := "all core jobs passed"
		if skipped != "" {
			name = skipped + " skipped"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), "bash", "-e", "-c", step.run)
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "GITHUB_EVENT_NAME=push", "PRIVACY_SWEEP=skipped", "BACKLOG_FREEZE=skipped")
			needs := map[string]map[string]string{"privacy-sweep": {"result": "skipped"}}
			for _, job := range []string{"test", "integration", "image", "zizmor"} {
				result := "success"
				if job == skipped {
					result = "skipped"
				}
				needs[job] = map[string]string{"result": result}
				cmd.Env = append(cmd.Env, strings.ToUpper(job)+"="+result)
			}
			payload, err := json.Marshal(needs)
			assert.NilError(t, err)
			cmd.Env = append(cmd.Env, "NEEDS="+string(payload))
			out, err := cmd.CombinedOutput()
			if skipped != "" {
				assert.Assert(t, err != nil, "ci-success accepted skipped %s on push: %s", skipped, out)
				assert.Assert(t, strings.Contains(string(out), skipped+": skipped"), "check failed for the wrong reason: %s", out)
				return
			}
			assert.NilError(t, err, "ci-success rejected successful core jobs on push: %s", out)
		})
	}
}

func TestPublishWorkflowOverwriteGuard(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join(".github", "workflows", "publish.yml"))
	assert.NilError(t, err)

	steps := extractPublishJobSteps(string(raw))
	assert.Assert(t, len(steps) > 0, "publish.yml must have steps in publish job")

	guardIdx, guardStep, ok := lookupPublishStep(steps, "Check existing release and image artifacts")
	assert.Assert(t, ok, "publish.yml publish job must define 'Check existing release and image artifacts' step")
	assert.Equal(t, guardStep.id, "guard")
	assert.Assert(t, strings.TrimSpace(guardStep.run) != "", "guard step must define a run script")

	loginIdx := -1
	for i, s := range steps {
		if strings.HasPrefix(s.uses, "docker/login-action@") {
			loginIdx = i
			break
		}
	}
	assert.Assert(t, loginIdx >= 0 && guardIdx > loginIdx, "guard step must run after docker/login-action")

	pushIdx, pushStep, ok := lookupPublishStep(steps, "Build and push image")
	assert.Assert(t, ok, "publish.yml missing Build and push image step")
	assert.Assert(t, guardIdx < pushIdx, "guard step must run before Build and push image")
	assert.Equal(t, pushStep.cond, "steps.guard.outputs.publish_image == 'true'")

	indexIdx, indexStep, ok := lookupPublishStep(steps, "Tag the image index with the arm64 variant")
	assert.Assert(t, ok, "publish.yml missing Tag step")
	assert.Assert(t, indexIdx > pushIdx)
	assert.Equal(t, indexStep.cond, "steps.guard.outputs.publish_image == 'true'")

	verifyIdx, verifyStep, ok := lookupPublishStep(steps, "Verify pushed image matches checksums.txt")
	assert.Assert(t, ok, "publish.yml missing Verify pushed image matches checksums.txt step")
	assert.Equal(t, verifyStep.cond, "", "Verify step must run unconditionally to validate existing GHCR images during partial recovery")

	imgAttestIdx, imgAttestStep, ok := lookupPublishStep(steps, "Attest image build provenance")
	assert.Assert(t, ok)
	assert.Assert(t, strings.Contains(imgAttestStep.cond, "steps.guard.outputs.publish_image == 'true'"))

	binAttestIdx, binAttestStep, ok := lookupPublishStep(steps, "Attest binary build provenance")
	assert.Assert(t, ok)
	assert.Assert(t, strings.Contains(binAttestStep.cond, "steps.guard.outputs.upload_assets == 'true'"))
	assert.Assert(t, verifyIdx < imgAttestIdx && verifyIdx < binAttestIdx, "Verify step must run before attestations")

	uploadIdx, uploadStep, ok := lookupPublishStep(steps, "Attach binaries, licence files and checksums to the release")
	assert.Assert(t, ok, "publish.yml missing release upload step")
	assert.Assert(t, uploadIdx > verifyIdx)
	assert.Equal(t, uploadStep.cond, "steps.guard.outputs.upload_assets == 'true'")
	assert.Assert(t, !strings.Contains(uploadStep.run, "--clobber"), "release upload step must not pass --clobber")
	assert.Assert(t, strings.Contains(uploadStep.run, "gh release upload"))

	autoRC, err := os.ReadFile(filepath.Join(".github", "workflows", "auto-rc.yml"))
	assert.NilError(t, err)
	for _, want := range []string{
		"uses: ./.github/workflows/publish.yml",
		"contents: write",
		"packages: write",
		"id-token: write",
		"attestations: write",
	} {
		assert.Assert(t, strings.Contains(string(autoRC), want), "auto-rc.yml missing %s", want)
	}

	allAssets := []string{
		"openbao-plugin-secrets-github_linux_amd64",
		"openbao-plugin-secrets-github_linux_arm64",
		"checksums.txt",
		"LICENSE",
		"NOTICE",
	}

	cases := []struct {
		name              string
		tag               string
		isDraft           bool
		existingAssets    map[string]string
		ghViewExit        int
		ghViewErr         string
		dockerInspectExit int
		dockerInspectErr  string
		wantGuardErr      bool
		wantPublishImage  string
		wantUploadAssets  string
		wantUploaded      []string
	}{
		{
			name:              "fresh stable release publishes image and all assets",
			tag:               "v0.5.0",
			isDraft:           false,
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: ghcr.io/rknightion/openbao-plugin-secrets-github:v0.5.0: not found",
			wantPublishImage:  "true",
			wantUploadAssets:  "true",
			wantUploaded:      allAssets,
		},
		{
			name:              "fresh auto-rc prerelease publishes image and all assets",
			tag:               "v0.5.0-rc.1",
			isDraft:           false,
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: ghcr.io/rknightion/openbao-plugin-secrets-github:v0.5.0-rc.1: not found",
			wantPublishImage:  "true",
			wantUploadAssets:  "true",
			wantUploaded:      allAssets,
		},
		{
			name:              "already published stable release is refused",
			tag:               "v0.5.0",
			isDraft:           false,
			existingAssets:    buildSyntheticAssets(allAssets),
			dockerInspectExit: 0,
			wantGuardErr:      true,
		},
		{
			name:              "already published RC release is refused",
			tag:               "v0.5.0-rc.1",
			isDraft:           false,
			existingAssets:    buildSyntheticAssets(allAssets),
			dockerInspectExit: 0,
			wantGuardErr:      true,
		},
		{
			name:              "partial recovery with existing GHCR tag and zero release assets",
			tag:               "v0.5.0",
			isDraft:           false,
			dockerInspectExit: 0,
			wantPublishImage:  "false",
			wantUploadAssets:  "true",
			wantUploaded:      allAssets,
		},
		{
			name:    "partial recovery with existing GHCR tag and subset of matching release assets",
			tag:     "v0.5.0",
			isDraft: false,
			existingAssets: buildSyntheticAssets([]string{
				"openbao-plugin-secrets-github_linux_amd64",
				"openbao-plugin-secrets-github_linux_arm64",
			}),
			dockerInspectExit: 0,
			wantPublishImage:  "false",
			wantUploadAssets:  "true",
			wantUploaded:      []string{"checksums.txt", "LICENSE", "NOTICE"},
		},
		{
			name:              "partial recovery with all matching release assets and missing GHCR tag",
			tag:               "v0.5.0",
			isDraft:           false,
			existingAssets:    buildSyntheticAssets(allAssets),
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: failed to resolve source metadata: manifest unknown",
			wantPublishImage:  "true",
			wantUploadAssets:  "false",
		},
		{
			name:    "partial recovery fails when existing release asset differs from build",
			tag:     "v0.5.0",
			isDraft: false,
			existingAssets: map[string]string{
				"checksums.txt": "different-content\n",
			},
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: not found",
			wantGuardErr:      true,
		},
		{
			name:              "draft release with no artifacts is allowed",
			tag:               "v0.5.0",
			isDraft:           true,
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: not found",
			wantPublishImage:  "true",
			wantUploadAssets:  "true",
			wantUploaded:      allAssets,
		},
		{
			name:              "draft release with existing GHCR tag and all assets is refused",
			tag:               "v0.5.0",
			isDraft:           true,
			existingAssets:    buildSyntheticAssets(allAssets),
			dockerInspectExit: 0,
			wantGuardErr:      true,
		},
		{
			name:              "transient registry error fails closed",
			tag:               "v0.5.0",
			isDraft:           false,
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: unexpected status 503 Service Unavailable",
			wantGuardErr:      true,
		},
		{
			name:              "missing GitHub release fails closed",
			tag:               "v0.5.0",
			ghViewExit:        1,
			ghViewErr:         "release not found",
			dockerInspectExit: 1,
			dockerInspectErr:  "ERROR: not found",
			wantGuardErr:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tmp := t.TempDir()
			distDir := filepath.Join(tmp, "dist")
			assert.NilError(t, os.MkdirAll(distDir, 0o755))
			for name, body := range buildSyntheticAssets(allAssets) {
				assert.NilError(t, os.WriteFile(filepath.Join(distDir, name), []byte(body), 0o600))
			}

			releaseDir := filepath.Join(tmp, "release-assets")
			assert.NilError(t, os.MkdirAll(releaseDir, 0o755))
			type assetInfo struct {
				Name string `json:"name"`
			}
			assetsJSON := make([]assetInfo, 0, len(tc.existingAssets))
			for name, body := range tc.existingAssets {
				assert.NilError(t, os.WriteFile(filepath.Join(releaseDir, name), []byte(body), 0o600))
				assetsJSON = append(assetsJSON, assetInfo{Name: name})
			}
			viewPayload, err := json.Marshal(struct {
				IsDraft bool        `json:"isDraft"`
				Assets  []assetInfo `json:"assets"`
			}{
				IsDraft: tc.isDraft,
				Assets:  assetsJSON,
			})
			assert.NilError(t, err)

			fakeBin := filepath.Join(tmp, "bin")
			assert.NilError(t, os.MkdirAll(fakeBin, 0o755))
			installStubPublishCLIs(t, fakeBin)

			uploadedLog := filepath.Join(tmp, "uploaded.log")
			ghOutput := filepath.Join(tmp, "github_output")
			assert.NilError(t, os.WriteFile(ghOutput, nil, 0o600))
			runnerTemp := filepath.Join(tmp, "runner_temp")
			assert.NilError(t, os.MkdirAll(runnerTemp, 0o755))

			baseEnv := append(os.Environ(),
				"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GITHUB_OUTPUT="+ghOutput,
				"RUNNER_TEMP="+runnerTemp,
				"GH_TOKEN=example-test-token",
				"REPO=rknightion/openbao-plugin-secrets-github",
				"IMAGE=ghcr.io/rknightion/openbao-plugin-secrets-github",
				"RELEASE_TAG="+tc.tag,
				"FAKE_RELEASE_ASSETS_DIR="+releaseDir,
				"FAKE_UPLOADED_LOG="+uploadedLog,
				"FAKE_GH_VIEW_EXIT="+strconv.Itoa(tc.ghViewExit),
				"FAKE_GH_VIEW_JSON="+string(viewPayload),
				"FAKE_GH_VIEW_STDERR="+tc.ghViewErr,
				"FAKE_DOCKER_INSPECT_EXIT="+strconv.Itoa(tc.dockerInspectExit),
				"FAKE_DOCKER_INSPECT_STDERR="+tc.dockerInspectErr,
			)

			guardCmd := exec.CommandContext(t.Context(), "bash", "-c", guardStep.run)
			guardCmd.Dir = tmp
			guardCmd.Env = baseEnv
			guardOut, err := guardCmd.CombinedOutput()
			if tc.wantGuardErr {
				assert.Assert(t, err != nil, "expected guard step to fail; output:\n%s", string(guardOut))
				return
			}
			assert.NilError(t, err, "guard step failed:\n%s", string(guardOut))

			outputs := readStepOutputs(t, ghOutput)
			assert.Equal(t, outputs["publish_image"], tc.wantPublishImage, "output:\n%s", string(guardOut))
			assert.Equal(t, outputs["upload_assets"], tc.wantUploadAssets, "output:\n%s", string(guardOut))

			if outputs["upload_assets"] == "true" {
				uploadCmd := exec.CommandContext(t.Context(), "bash", "-c", uploadStep.run)
				uploadCmd.Dir = tmp
				uploadCmd.Env = append(baseEnv, "MISSING_ASSETS="+outputs["missing_assets"])
				uploadOut, err := uploadCmd.CombinedOutput()
				assert.NilError(t, err, "upload step failed:\n%s", string(uploadOut))

				rawUploaded, err := os.ReadFile(uploadedLog)
				assert.NilError(t, err)
				assert.DeepEqual(t, strings.Fields(string(rawUploaded)), tc.wantUploaded)
			}
		})
	}
}

func buildSyntheticAssets(names []string) map[string]string {
	res := make(map[string]string, len(names))
	for _, name := range names {
		res[name] = "synthetic-content-for-" + name + "\n"
	}
	return res
}

func readStepOutputs(t *testing.T, path string) map[string]string {
	t.Helper()

	raw, err := os.ReadFile(path)
	assert.NilError(t, err)
	out := make(map[string]string)
	for line := range strings.SplitSeq(string(raw), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = v
		}
	}
	return out
}

func installStubPublishCLIs(t *testing.T, dir string) {
	t.Helper()

	ghStub := `#!/usr/bin/env bash
set -euo pipefail
sub1="${1:-}"
sub2="${2:-}"
shift 2 || true
if [ "$sub1" != "release" ]; then
  echo "unexpected gh command: $sub1 $sub2" >&2
  exit 2
fi
case "$sub2" in
  view)
    if [ "${FAKE_GH_VIEW_EXIT:-0}" -ne 0 ]; then
      printf '%s\n' "${FAKE_GH_VIEW_STDERR:-}" >&2
      exit "${FAKE_GH_VIEW_EXIT}"
    fi
    printf '%s\n' "${FAKE_GH_VIEW_JSON}"
    ;;
  download)
    pattern=""
    output=""
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --pattern) pattern="$2"; shift 2 ;;
        --output) output="$2"; shift 2 ;;
        --repo) shift 2 ;;
        *) shift ;;
      esac
    done
    cp "${FAKE_RELEASE_ASSETS_DIR}/${pattern}" "$output"
    ;;
  upload)
    shift # tag
    files=()
    while [ "$#" -gt 0 ]; do
      case "$1" in
        --clobber)
          echo "refused --clobber in test fake" >&2
          exit 99
          ;;
        --repo) shift 2 ;;
        *) files+=("$1"); shift ;;
      esac
    done
    for f in "${files[@]}"; do
      base="$(basename "$f")"
      if [ -e "${FAKE_RELEASE_ASSETS_DIR}/${base}" ]; then
        echo "asset ${base} already exists" >&2
        exit 98
      fi
      cp "$f" "${FAKE_RELEASE_ASSETS_DIR}/${base}"
      printf '%s\n' "$base" >> "${FAKE_UPLOADED_LOG}"
    done
    ;;
  *)
    echo "unexpected gh release subcommand: $sub2" >&2
    exit 2
    ;;
esac
`
	assert.NilError(t, os.WriteFile(filepath.Join(dir, "gh"), []byte(ghStub), 0o755))

	dockerStub := `#!/usr/bin/env bash
set -euo pipefail
if [ "${1:-}" = "buildx" ] && [ "${2:-}" = "imagetools" ] && [ "${3:-}" = "inspect" ]; then
  if [ "${FAKE_DOCKER_INSPECT_EXIT:-0}" -ne 0 ]; then
    printf '%s\n' "${FAKE_DOCKER_INSPECT_STDERR:-}" >&2
    exit "${FAKE_DOCKER_INSPECT_EXIT}"
  fi
  printf '{}\n'
  exit 0
fi
echo "unexpected docker command: $*" >&2
exit 2
`
	assert.NilError(t, os.WriteFile(filepath.Join(dir, "docker"), []byte(dockerStub), 0o755))
}
