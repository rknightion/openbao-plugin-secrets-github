package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	is "gotest.tools/v3/assert/cmp"
)

func TestDocsPluginEnableCatalogName(t *testing.T) {
	t.Parallel()

	enable := regexp.MustCompile(`(?m)^[ \t]*bao[ \t]+secrets[ \t]+enable\b[^\n]*[ \t]-plugin-name(?:=|[ \t]+)["']?([\w-]+)`)
	for _, tc := range []struct {
		file string
		want string
	}{
		{"README.md", "github"},
		{"docs/getting-started.md", "github"},
		{"docs/index.md", "github"},
		{"docs/installation.md", "openbao-plugin-secrets-github"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()

			raw, err := os.ReadFile(tc.file)
			assert.NilError(t, err)
			matches := enable.FindAllStringSubmatch(strings.ReplaceAll(string(raw), "\\\n", " "), -1)
			assert.Assert(t, len(matches) > 0, "expected a bao secrets enable example with -plugin-name")
			for _, match := range matches {
				assert.Check(t, is.Equal(match[1], tc.want), "bao secrets enable must use catalog name %q", tc.want)
			}
		})
	}
}
