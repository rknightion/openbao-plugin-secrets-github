package main

import (
	"bytes"
	"errors"
	"testing"

	"github.com/openbao/openbao/sdk/v2/plugin"
	"gotest.tools/v3/assert"

	"github.com/rknightion/openbao-plugin-secrets-github/github"
)

func TestRun(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		args      []string
		wantOut   string
		wantServe bool
	}{
		{
			name:      "DoubleDashVersion",
			args:      []string{"--version"},
			wantOut:   github.VersionString() + "\n",
			wantServe: false,
		},
		{
			name:      "SingleDashVersion",
			args:      []string{"-version"},
			wantOut:   github.VersionString() + "\n",
			wantServe: false,
		},
		{
			name:      "ServeDefault",
			args:      nil,
			wantOut:   "",
			wantServe: true,
		},
		{
			name:      "ServeWithPluginFlags",
			args:      []string{"--tls-skip-verify"},
			wantOut:   "",
			wantServe: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			served := false
			serveErr := errors.New("serve sentinel")

			err := run(tc.args, &out, func(opts *plugin.ServeOpts) error {
				served = true
				assert.Assert(t, opts != nil)
				assert.Assert(t, opts.BackendFactoryFunc != nil)

				return serveErr
			})

			assert.Equal(t, served, tc.wantServe)
			assert.Equal(t, out.String(), tc.wantOut)
			if tc.wantServe {
				assert.ErrorIs(t, err, serveErr)
			} else {
				assert.NilError(t, err)
			}
		})
	}
}
