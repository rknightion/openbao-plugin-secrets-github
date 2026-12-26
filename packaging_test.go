package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	is "gotest.tools/v3/assert/cmp"
)

func TestReleasePackagingIncludesLegalFiles(t *testing.T) {
	t.Parallel()

	t.Run("root legal files exist and are non-empty", func(t *testing.T) {
		t.Parallel()

		for _, name := range []string{"LICENSE", "NOTICE"} {
			info, err := os.Stat(name)
			assert.NilError(t, err, "expected %s at repository root", name)
			assert.Assert(t, info.Size() > 0, "expected %s to be non-empty", name)
		}
	})

	t.Run("Containerfile copies LICENSE and NOTICE into image root", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile("Containerfile")
		assert.NilError(t, err)

		text := strings.ReplaceAll(string(raw), "\\\n", " ")
		assert.Assert(t, strings.Contains(text, "org.opencontainers.image.licenses=Apache-2.0"),
			"Containerfile must declare Apache-2.0 OCI licence label")

		copied := make(map[string]bool)
		for line := range strings.SplitSeq(text, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			fields := strings.Fields(trimmed)
			if len(fields) < 3 || !strings.EqualFold(fields[0], "COPY") {
				continue
			}
			var args []string
			for _, f := range fields[1:] {
				if !strings.HasPrefix(f, "--") {
					args = append(args, f)
				}
			}
			if len(args) < 2 {
				continue
			}
			dst := args[len(args)-1]
			for _, src := range args[:len(args)-1] {
				base := filepath.Base(src)
				if dst == "/" || dst == "/"+base {
					copied[base] = true
				}
			}
		}

		assert.Assert(t, copied["LICENSE"], "Containerfile must copy LICENSE into image root /")
		assert.Assert(t, copied["NOTICE"], "Containerfile must copy NOTICE into image root /")
	})

	t.Run("publish workflow hashes, verifies, and uploads LICENSE and NOTICE", func(t *testing.T) {
		t.Parallel()

		raw, err := os.ReadFile(filepath.Join(".github", "workflows", "publish.yml"))
		assert.NilError(t, err)

		steps := parseWorkflowSteps(string(raw))

		checksumStep, ok := findStepByName(steps, "Generate checksums")
		assert.Assert(t, ok, "publish.yml must have a 'Generate checksums' step")
		assert.Assert(t, regexp.MustCompile(`(?m)\bcp\b[^\n]*\bLICENSE\b[^\n]*\bNOTICE\b[^\n]*\bdist/`).MatchString(checksumStep.run),
			"Generate checksums must copy LICENSE and NOTICE into dist/")
		for _, target := range []string{
			"openbao-plugin-secrets-github_linux_amd64",
			"openbao-plugin-secrets-github_linux_arm64",
			"LICENSE",
			"NOTICE",
		} {
			assert.Assert(t, is.Contains(checksumStep.run, target),
				"Generate checksums must hash %s into checksums.txt", target)
		}

		verifyStep, ok := findStepByName(steps, "Verify pushed image matches checksums.txt")
		assert.Assert(t, ok, "publish.yml must have a 'Verify pushed image matches checksums.txt' step")
		for _, path := range []string{":/openbao-plugin-secrets-github", ":/LICENSE", ":/NOTICE"} {
			assert.Assert(t, is.Contains(verifyStep.run, path),
				"Verify pushed image matches checksums.txt must extract %s", path)
		}
		for _, name := range []string{"LICENSE", "NOTICE"} {
			assert.Assert(t, regexp.MustCompile(`"`+name+`:`+name+`"`).MatchString(verifyStep.run),
				"Verify pushed image matches checksums.txt must verify %s against dist/checksums.txt", name)
		}

		uploadStep, ok := findStepByRunContains(steps, "gh release upload")
		assert.Assert(t, ok, "publish.yml must have a gh release upload step")
		for _, asset := range []string{
			"dist/openbao-plugin-secrets-github_linux_amd64",
			"dist/openbao-plugin-secrets-github_linux_arm64",
			"dist/checksums.txt",
			"dist/LICENSE",
			"dist/NOTICE",
		} {
			assert.Assert(t, is.Contains(uploadStep.run, asset),
				"gh release upload must attach %s", asset)
		}
	})
}

type workflowStep struct {
	name string
	run  string
}

func parseWorkflowSteps(content string) []workflowStep {
	lines := strings.Split(content, "\n")
	var steps []workflowStep
	var current *workflowStep
	inRun := false
	runIndent := 0

	flush := func() {
		if current != nil {
			steps = append(steps, *current)
			current = nil
		}
		inRun = false
		runIndent = 0
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))

		if inRun {
			if trimmed == "" || indent >= runIndent {
				current.run += strings.TrimPrefix(line, strings.Repeat(" ", runIndent)) + "\n"
				continue
			}
			inRun = false
		}

		if strings.HasPrefix(trimmed, "- ") && indent == 6 {
			flush()
			current = &workflowStep{}
			if after, ok := strings.CutPrefix(trimmed, "- name:"); ok {
				current.name = strings.TrimSpace(after)
			}
			continue
		}

		if current == nil {
			continue
		}
		if indent < 6 && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			flush()
			continue
		}

		if after, ok := strings.CutPrefix(trimmed, "name:"); ok && indent == 8 {
			current.name = strings.TrimSpace(after)
		} else if trimmed == "run: |" && indent == 8 {
			inRun = true
			runIndent = 10
		} else if after, ok := strings.CutPrefix(trimmed, "run:"); ok && indent == 8 {
			current.run += strings.TrimSpace(after) + "\n"
		}
	}
	flush()
	return steps
}

func findStepByName(steps []workflowStep, name string) (workflowStep, bool) {
	for _, s := range steps {
		if s.name == name {
			return s, true
		}
	}
	return workflowStep{}, false
}

func findStepByRunContains(steps []workflowStep, substr string) (workflowStep, bool) {
	for _, s := range steps {
		if strings.Contains(s.run, substr) {
			return s, true
		}
	}
	return workflowStep{}, false
}
