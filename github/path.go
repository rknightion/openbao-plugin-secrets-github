package github

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
)

const (
	errUnknownField      = Error("unknown field")
	errUnknownFields     = Error("unknown fields")
	errEmptyConstraint   = Error("cannot be empty")
	errInvalidPerms      = Error("permissions must contain valid key=value pairs with distinct names")
	errNegativeInstallID = Error("installation_id must not be negative")
)

// withFieldValidator wraps an OperationFunc and validates the user-supplied
// fields match the schema.
func withFieldValidator(f framework.OperationFunc) framework.OperationFunc {
	return func(ctx context.Context, req *logical.Request, d *framework.FieldData) (*logical.Response, error) {
		if err := validateFields(req, d); err != nil {
			return nil, logical.CodedError(400, err.Error())
		}

		return f(ctx, req, d)
	}
}

// validateFields verifies that no bad arguments were given to the request.
func validateFields(req *logical.Request, data *framework.FieldData) error {
	var unknownFields []string

	for k := range req.Data {
		if _, ok := data.Schema[k]; !ok {
			unknownFields = append(unknownFields, k)
		}
	}

	switch len(unknownFields) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("%w: %s", errUnknownField, unknownFields[0])
	default:
		sort.Strings(unknownFields)

		return fmt.Errorf("%w: %s", errUnknownFields, strings.Join(unknownFields, ", "))
	}
}

// setConstraints copies the token constraints sent in d to c. Constraints that
// are not sent are left as they are.
//
// It rejects constraints that are sent but empty. GitHub treats a missing
// constraint as no constraint, and the plugin drops empty constraints from its
// request to GitHub. An empty value would therefore mint a token with all of
// the installation's access. OpenBao policy 'allowed_parameters' accepts an
// empty list, so policy does not stop this.
func setConstraints(d *framework.FieldData, c *tokenConstraints) error {
	next := *c

	if v, ok := d.GetOk(keyPerms); ok {
		perms := v.(map[string]string)
		if len(perms) == 0 {
			return fmt.Errorf("%s %w", keyPerms, errEmptyConstraint)
		}

		parsed, err := parsePermissions(perms, isPermissionPairInput(d.Raw[keyPerms]))
		if err != nil {
			return err
		}

		next.Permissions = parsed
	}

	if v, ok := d.GetOk(keyRepoIDs); ok {
		repoIDs := v.([]int)
		if len(repoIDs) == 0 {
			return fmt.Errorf("%s %w", keyRepoIDs, errEmptyConstraint)
		}

		next.RepositoryIDs = repoIDs
	}

	if v, ok := d.GetOk(keyRepos); ok {
		repos := v.([]string)
		if len(repos) == 0 {
			return fmt.Errorf("%s %w", keyRepos, errEmptyConstraint)
		}

		next.Repositories = repos
	}

	*c = next

	return nil
}

// isPermissionPairInput separates CLI pair lists from maps, whose values must
// remain individual access levels.
func isPermissionPairInput(raw any) bool {
	switch v := raw.(type) {
	case string, []string:
		return true
	case []any:
		for _, item := range v {
			if _, ok := item.(string); !ok {
				return false
			}
		}

		return true
	default:
		return false
	}
}

func parsePermissions(perms map[string]string, pairInput bool) (map[string]string, error) {
	parsed := make(map[string]string, len(perms))
	for name, level := range perms {
		if strings.ContainsAny(name, ",=") || (!pairInput && strings.Contains(level, ",")) {
			return nil, errInvalidPerms
		}

		// TypeKVPairs splits each CLI argument at its first equals sign only.
		for pair := range strings.SplitSeq(name+"="+level, ",") {
			key, value, ok := strings.Cut(pair, "=")
			if !ok || strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" || strings.Contains(value, "=") {
				return nil, errInvalidPerms
			}

			if _, exists := parsed[key]; exists {
				return nil, errInvalidPerms
			}

			parsed[key] = value
		}
	}

	return parsed, nil
}

// tokenRequestFields returns a fresh field schema map for endpoints that accept
// GitHub installation token scope parameters.
func tokenRequestFields() map[string]*framework.FieldSchema {
	return map[string]*framework.FieldSchema{
		keyInstallationID: {
			Type:        framework.TypeInt,
			Description: descInstallationID,
		},
		keyOrgName: {
			Type:        framework.TypeString,
			Description: descOrgName,
		},
		keyRepos: {
			Type:        framework.TypeCommaStringSlice,
			Description: descRepos,
		},
		keyRepoIDs: {
			Type:        framework.TypeCommaIntSlice,
			Description: descRepoIDs,
		},
		keyPerms: {
			Type:        framework.TypeKVPairs,
			Description: descPerms,
		},
	}
}

// parseTokenRequest extracts and validates a tokenRequest from d.
func parseTokenRequest(d *framework.FieldData) (*tokenRequest, error) {
	tokReq := &tokenRequest{
		InstallationID: d.Get(keyInstallationID).(int),
		OrgName:        d.Get(keyOrgName).(string),
	}

	if tokReq.InstallationID < 0 {
		return nil, errNegativeInstallID
	}

	if tokReq.InstallationID == 0 && tokReq.OrgName == "" {
		return nil, fmt.Errorf(
			"%s or %s is a required parameter",
			keyInstallationID,
			keyOrgName,
		)
	}

	if err := setConstraints(d, &tokReq.tokenConstraints); err != nil {
		return nil, err
	}

	return tokReq, nil
}
