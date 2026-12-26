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
const pathPatternToken = "token"

const (
	// NOTE: keys match official GitHub access tokens API[1] payload attribute
	// names for ease of marshalling.
	//
	// [1]: https://git.io/JsQ7n
	keyRepos           = "repositories"
	descRepos          = "The repository names that the token should have access to."
	keyRepoIDs         = "repository_ids"
	descRepoIDs        = "The IDs of the repositories that the token can access."
	keyOrgName         = "org_name" // NOTE: Not a real API attribute.
	descOrgName        = "The organization name with App installation."
	keyPerms           = "permissions"
	descPerms          = "The permissions granted to the token."
	keyInstallationID  = "installation_id"
	descInstallationID = "The ID of the App installation that the token should have access to."
)

//nolint:gosec // false positive.
const pathTokenHelpSyn = `
Create and return a token using the GitHub secrets plugin.
`

var pathTokenHelpDesc = fmt.Sprintf(`
Create and return a token using the GitHub secrets plugin.

Provide %q or %q. If you provide both, the installation ID takes precedence.
Use an installation ID to avoid a GitHub API lookup by organisation name.

To narrow the token's scope, you can supply:

* %q: a list of short repository names within the installation (not owner/repo).
* %q: a list of repository IDs within the installation.
* %q: a map of permission names to access levels (read, write or admin,
  depending on the permission).

GitHub App permissions: https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps
`, keyInstallationID, keyOrgName, keyRepos, keyRepoIDs, keyPerms)

func (b *backend) pathToken() *framework.Path {
	return &framework.Path{
		Pattern:        pathPatternToken,
		Fields:         tokenRequestFields(),
		ExistenceCheck: b.pathTokenExistenceCheck,
		Operations: map[logical.Operation]framework.OperationHandler{
			// As per the issue request in https://git.io/JUhRk, allow Vault
			// Reads (i.e. HTTP GET) to also write the GitHub tokens.
			logical.ReadOperation: &framework.PathOperation{
				Callback:                  withFieldValidator(b.pathTokenWrite),
				ForwardPerformanceStandby: true,
			},
			logical.CreateOperation: &framework.PathOperation{
				Callback:                  withFieldValidator(b.pathTokenWrite),
				ForwardPerformanceStandby: true,
			},
			logical.UpdateOperation: &framework.PathOperation{
				Callback:                  withFieldValidator(b.pathTokenWrite),
				ForwardPerformanceStandby: true,
			},
		},
		HelpSynopsis:    pathTokenHelpSyn,
		HelpDescription: pathTokenHelpDesc,
	}
}

// pathTokenWrite corresponds to READ, CREATE and UPDATE on /github/token.
func (b *backend) pathTokenWrite(
	ctx context.Context,
	req *logical.Request,
	d *framework.FieldData,
) (*logical.Response, error) {
	tokReq, err := parseTokenRequest(d)
	if err != nil {
		return logical.ErrorResponse(err.Error()), nil
	}

	client, done, err := b.Client(ctx, req.Storage)
	if err != nil {
		return nil, err
	}

	defer done()

	return b.mintToken(ctx, client, tokReq)
}

func (b *backend) mintToken(
	ctx context.Context,
	client *Client,
	tokReq *tokenRequest,
) (res *logical.Response, err error) {
	hasInstallationID := tokReq.InstallationID != 0
	hasOrgName := tokReq.OrgName != ""

	// Instrument and log the token API call, recording status, duration and
	// whether any parameters or constraints were requested.
	defer func(begin time.Time) {
		duration := time.Since(begin)
		b.Logger().Debug("attempted to create a new installation token",
			"took", duration.String(),
			"err", err,
			"permissions", tokReq.Permissions,
			"org_name", tokReq.OrgName,
			"installation_id", fmt.Sprint(tokReq.InstallationID),
			"repository_ids", fmt.Sprint(tokReq.RepositoryIDs),
			"repositories", fmt.Sprint(tokReq.Repositories),
		)
		observeTokenRequest(
			err == nil && (res == nil || !res.IsError()),
			hasInstallationID,
			hasOrgName,
			tokReq.tokenConstraints,
			duration,
		)
	}(time.Now())

	// Perform the token request.
	return client.Token(ctx, tokReq)
}

// pathTokenExistenceCheck always returns false to force the Create path. This
// plugin predates the framework's 'ExistenceCheck' features and we wish to
// avoid changing any contracts with the user at this stage. Tokens are created
// regardless of whether the request is a CREATE, UPDATE or even READ (per a
// user's request (https://git.io/JUhRk).
func (b *backend) pathTokenExistenceCheck(
	context.Context, *logical.Request, *framework.FieldData,
) (bool, error) {
	return false, nil
}
