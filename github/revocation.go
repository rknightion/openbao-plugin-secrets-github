package github

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/client_golang/prometheus"
)

// Revoke will handle Vault lease revocations for GitHub tokens by sending a
// token revocation request upstream to the configured GitHub.
func (b *backend) Revoke(
	ctx context.Context, req *logical.Request, d *framework.FieldData,
) (resp *logical.Response, retErr error) {
	// Instrument and log every revocation attempt, including client setup and
	// token extraction failures.
	defer func(begin time.Time) {
		duration := time.Since(begin)
		b.Logger().Debug("attempted to revoke an installation token",
			"took", duration.String(),
			"err", retErr,
		)
		revokeDuration.With(prometheus.Labels{
			labelSuccess: strconv.FormatBool(retErr == nil),
		}).Observe(duration.Seconds())
	}(time.Now())

	client, done, err := b.Client(ctx, req.Storage)
	if err != nil {
		return nil, err
	}

	defer done()

	token, err := extractRevokeToken(req, d)
	if err != nil {
		return nil, err
	}

	return client.RevokeToken(ctx, token)
}

func extractRevokeToken(req *logical.Request, d *framework.FieldData) (string, error) {
	if req != nil && req.Secret != nil {
		if raw, exists := req.Secret.InternalData["token"]; exists {
			return nonEmptyTokenString(raw)
		}
	}

	if d == nil {
		return "", errMissingRevokeToken
	}

	tokenIface, ok, err := d.GetOkErr("token")
	if err != nil {
		return "", err
	}

	if !ok {
		return "", errMissingRevokeToken
	}

	return nonEmptyTokenString(tokenIface)
}

func nonEmptyTokenString(raw any) (string, error) {
	token, ok := raw.(string)
	if !ok || strings.TrimSpace(token) == "" {
		return "", errMissingRevokeToken
	}

	return token, nil
}
