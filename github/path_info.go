package github

import (
	"context"
	"fmt"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/common/version"
)

// Linker-provided project/build information.
var (
	projectName string
	projectDocs string
)

func projectNameOrDefault() string {
	if projectName != "" {
		return projectName
	}

	return "openbao-plugin-secrets-github"
}

// VersionString formats the plugin's embedded version and commit metadata for CLI output.
func VersionString() string {
	ver := projectVersion
	if ver == "" {
		ver = version.Version
	}

	if ver == "" {
		ver = "dev"
	}

	rev := version.Revision
	if rev == "" {
		rev = "unknown"
	}

	return fmt.Sprintf("%s %s (commit %s)", projectNameOrDefault(), ver, rev)
}

const pathPatternInfo = "info"

const pathInfoHelpSyn = `
Display information about the GitHub secrets plugin.
`

const pathInfoHelpDesc = `
Display information about the GitHub secrets plugin, such as the plugin version,
VCS detail and where to get help.
`

func (b *backend) pathInfo() *framework.Path {
	return &framework.Path{
		Pattern: pathPatternInfo,
		Operations: map[logical.Operation]framework.OperationHandler{
			logical.ReadOperation: &framework.PathOperation{
				Callback: b.pathInfoRead,
			},
		},
		HelpSynopsis:    pathInfoHelpSyn,
		HelpDescription: pathInfoHelpDesc,
	}
}

func (b *backend) pathInfoRead(
	_ context.Context,
	_ *logical.Request,
	_ *framework.FieldData,
) (*logical.Response, error) {
	return &logical.Response{
		Data: map[string]any{
			"project_name":   projectName,
			"project_docs":   projectDocs,
			"build_version":  version.Version,
			"build_revision": version.Revision,
			"build_branch":   version.Branch,
			"build_date":     version.BuildDate,
			"build_user":     version.BuildUser,
		},
	}, nil
}
