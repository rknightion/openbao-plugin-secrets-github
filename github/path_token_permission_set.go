package github

import (
	"context"
	"fmt"
	"time"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
)

// pathPatternToken is the string used to define the base path of the token
// endpoint.
//
//nolint:gosec // false positive.
const pathTokenPermissionSetHelpSyn = `
Create and return a token using a stored permission set.
`

//nolint:gosec // false positive.
const pathTokenPermissionSetHelpDesc = `
Create and return a GitHub installation access token using a stored permission
set.

The token's installation, repositories and permissions come from the stored
permission set. This request takes no scope parameters, only the permission set
name in the path. Passing scope fields in the request returns an error.

Use github/permissionset/<name> to configure or change the stored scope.
`

func (b *backend) pathTokenPermissionSet() *framework.Path {
	return &framework.Path{
		Pattern: fmt.Sprintf("%s/%s", pathPatternToken, framework.GenericNameRegex("permissionset")),
		Fields: map[string]*framework.FieldSchema{
			"permissionset": {
				Type:        framework.TypeString,
				Description: "Required. Name of the permission set.",
			},
		},
		ExistenceCheck: b.pathTokenPermissionSetExistenceCheck,
		Operations: map[logical.Operation]framework.OperationHandler{
			// As per the issue request in https://git.io/JUhRk, allow Vault
			// Reads (i.e. HTTP GET) to also write the GitHub tokens.
			logical.ReadOperation: &framework.PathOperation{
				Callback:                  withFieldValidator(b.pathTokenPermissionSetWrite),
				ForwardPerformanceStandby: true,
			},
			logical.CreateOperation: &framework.PathOperation{
				Callback:                  withFieldValidator(b.pathTokenPermissionSetWrite),
				ForwardPerformanceStandby: true,
			},
			logical.UpdateOperation: &framework.PathOperation{
				Callback:                  withFieldValidator(b.pathTokenPermissionSetWrite),
				ForwardPerformanceStandby: true,
			},
		},
		HelpSynopsis:    pathTokenPermissionSetHelpSyn,
		HelpDescription: pathTokenPermissionSetHelpDesc,
	}
}

// pathTokenWrite corresponds to READ, CREATE and UPDATE on /github/token.
func (b *backend) pathTokenPermissionSetWrite(
	ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (res *logical.Response, err error) {
	client, done, err := b.Client(ctx, req.Storage)
	if err != nil {
		return nil, err
	}

	defer done()

	psName := d.Get("permissionset").(string)

	ps, err := getPermissionSet(ctx, psName, req.Storage)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", errUnableToGetPermissionSet, psName, err)
	}

	if ps == nil {
		return logical.ErrorResponse("permission set '%s' does not exist", psName), nil
	}

	opts := ps.TokenRequest
	hasInstallationID := opts.InstallationID != 0
	hasOrgName := opts.OrgName != ""

	// Instrument and log the token API call, recording status, duration and
	// whether any parameters or constraints were requested.
	defer func(begin time.Time) {
		duration := time.Since(begin)
		b.Logger().Debug("attempted to create a new installation token",
			"took", duration.String(),
			"err", err,
			"permissions", opts.Permissions,
			"org_name", opts.OrgName,
			"installation_id", fmt.Sprint(opts.InstallationID),
			"repository_ids", fmt.Sprint(opts.RepositoryIDs),
			"repositories", fmt.Sprint(opts.Repositories),
		)
		observeTokenRequest(
			err == nil && (res == nil || !res.IsError()),
			hasInstallationID,
			hasOrgName,
			opts.tokenConstraints,
			duration,
		)
	}(time.Now())

	// Perform the token request.
	return client.Token(ctx, opts)
}

// pathTokenPermissionSetExistenceCheck always returns false to force the Create
// path. This plugin predates the framework's 'ExistenceCheck' features and we
// wish to avoid changing any contracts with the user at this stage. Tokens are
// created regardless of whether the request is a CREATE, UPDATE or even READ
// (per a user's request (https://git.io/JUhRk).
func (b *backend) pathTokenPermissionSetExistenceCheck(
	context.Context, *logical.Request, *framework.FieldData,
) (bool, error) {
	return false, nil
}
