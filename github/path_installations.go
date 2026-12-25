package github

import (
	"context"
	"strconv"
	"time"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/client_golang/prometheus"
)

// pathPatternInstallation is the string used to define the base path of the
// installations endpoint.
const pathPatternInstallations = "installations"

const (
	keyDetailed  = "detailed"
	descDetailed = "Return installation metadata (id, account_type, repository_selection, permissions, suspended_at) instead of installation IDs only."
)

const (
	pathInstallationsHelpSyn = `
List GitHub App installations associated with this plugin's configuration.
`
	pathInstallationsHelpDesc = `
This endpoint returns a mapping of GitHub account or organisation login names to
their corresponding installation IDs for the App associated with this plugin's
configuration. It automatically handles GitHub API pagination, combining results
from all pages into a single response. This ensures complete results even for
GitHub Apps installed on many organisations.

Pass detailed=true to return an object per login containing id, account_type,
repository_selection, permissions, and suspended_at (null when not suspended)
with no extra GitHub API requests. Anyone authorised to read this path can also
read the App's granted permissions (no token or key material is returned).
`
)

func (b *backend) pathInstallations() *framework.Path {
	return &framework.Path{
		Pattern: pathPatternInstallations,
		Fields: map[string]*framework.FieldSchema{
			keyDetailed: {
				Type:        framework.TypeBool,
				Description: descDetailed,
				Required:    false,
				Default:     false,
			},
		},
		Operations: map[logical.Operation]framework.OperationHandler{
			// As per the issue request in https://git.io/JUhRk, allow Vault
			// Reads (i.e. HTTP GET) to also write the GitHub installations.
			logical.ReadOperation: &framework.PathOperation{
				Callback: withFieldValidator(b.pathInstallationsRead),
			},
		},
		HelpSynopsis:    pathInstallationsHelpSyn,
		HelpDescription: pathInstallationsHelpDesc,
	}
}

// pathInstallationsRead corresponds to READ on /github/installations.
func (b *backend) pathInstallationsRead(
	ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (res *logical.Response, err error) {
	rawDetailed, ok, err := d.GetOkErr(keyDetailed)
	if err != nil {
		return nil, logical.CodedError(400, err.Error())
	}

	detailed := false
	if ok {
		detailed = rawDetailed.(bool)
	}

	client, done, err := b.Client(ctx, req.Storage)
	if err != nil {
		return nil, err
	}

	defer done()

	// Instrument and log the installations API call, recording status and duration.
	defer func(begin time.Time) {
		duration := time.Since(begin)
		b.Logger().Debug("attempted to fetch installations",
			"took", duration.String(),
			"err", err,
		)
		installationsDuration.With(prometheus.Labels{
			labelSuccess: strconv.FormatBool(err == nil),
		}).Observe(duration.Seconds())
	}(time.Now())

	// Perform the installations request.
	if detailed {
		return client.ListInstallationsDetailed(ctx)
	}

	return client.ListInstallations(ctx)
}
