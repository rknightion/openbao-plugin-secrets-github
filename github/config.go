package github

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/url"
	"strings"

	"github.com/openbao/openbao/sdk/v2/framework"
)

const githubPublicAPI = "https://api.github.com"

const (
	errUnableToParsePrvKey  = Error("unable to parse private key")
	errUnableToParseBaseURL = Error("unable to parse base URL")
	errFieldDataNil         = Error("field data passed for updating was nil")
	errKeyNotPEMFormat      = Error("key is not a PEM formatted RSA private key")
	errBaseURLNeedsPrvKey   = Error("prv_key must be provided when changing base_url")
)

// Config holds all configuration for the backend.
type Config struct {
	// PrvKey is the private for signing GitHub access token requests (JWTs).
	// NOTE: Should be in a PEM PKCS#1 RSAPrivateKey format.
	PrvKey string `json:"prv_key"`

	// BaseURL is the base URL for API requests.
	// Defaults to GitHub's public API.
	BaseURL string `json:"base_url"`

	// AppID is the application identifier of the GitHub App.
	AppID int `json:"app_id"`

	// ExcludeRepositoryMetadata controls filtering of the 'repositories' key
	// returned on repository-filtered tokens. It defaults to returning full
	// repository metadata but will return a minimised list of repository names
	// if set.
	ExcludeRepositoryMetadata bool `json:"exclude_repository_metadata"`
}

// NewConfig returns a pre-configured Config struct with defaults.
func NewConfig() *Config {
	return &Config{BaseURL: githubPublicAPI}
}

// Update updates the configuration from the given field data only when the data
// is different.
func (c *Config) Update(d *framework.FieldData) (bool, error) { //nolint:cyclop
	if d == nil {
		// NOTE: Use of the path framework ensures `d` is never nil.
		return false, errFieldDataNil
	}

	// Work on a copy so a failed update never leaves c partially mutated.
	next := *c

	// Track changes to the configuration.
	var changed bool

	if baseURL, ok := d.GetOk(keyBaseURL); ok {
		_, hasPrvKey := d.GetOk(keyPrvKey)

		nv, err := validateBaseURLUpdate(baseURL.(string), next.BaseURL, next.PrvKey, hasPrvKey)
		if err != nil {
			return false, err
		}

		if next.BaseURL != nv {
			next.BaseURL = nv
			changed = true
		}
	}

	if prvKey, ok := d.GetOk(keyPrvKey); ok {
		if nv := strings.TrimSpace(prvKey.(string)); next.PrvKey != nv {
			if err := validatePrvKeyStr(nv); err != nil {
				return false, err
			}

			next.PrvKey = nv
			changed = true
		}
	}

	if appID, ok := d.GetOk(keyAppID); ok {
		if nv := appID.(int); next.AppID != nv {
			next.AppID = nv
			changed = true
		}
	}

	if irm, ok := d.GetOk(keyExcludeRepositoryMetadata); ok {
		if nv := irm.(bool); next.ExcludeRepositoryMetadata != nv {
			next.ExcludeRepositoryMetadata = nv
			changed = true
		}
	}

	if changed {
		*c = next
	}

	return changed, nil
}

// validateBaseURLUpdate parses a requested base_url and rejects changing it
// without supplying prv_key when a private key is already configured.
func validateBaseURLUpdate(
	rawBaseURL, currentBaseURL, storedPrvKey string,
	hasPrvKey bool,
) (string, error) {
	nv, err := url.ParseRequestURI(rawBaseURL)
	if err != nil {
		return "", fmt.Errorf("%s: %w", errUnableToParseBaseURL, err)
	}

	// The client signs JWTs with the stored key and sends them to the base URL.
	// Require the key with a new base URL so that a caller who cannot read the
	// key cannot redirect a valid JWT to a host they control.
	if currentBaseURL != nv.String() && storedPrvKey != "" && !hasPrvKey {
		return "", errBaseURLNeedsPrvKey
	}

	return nv.String(), nil
}

func validatePrvKeyStr(k string) error {
	pemKey, _ := pem.Decode([]byte(k))
	if pemKey == nil || pemKey.Type != "RSA PRIVATE KEY" {
		return errKeyNotPEMFormat
	}

	if _, err := x509.ParsePKCS1PrivateKey(pemKey.Bytes); err != nil {
		return fmt.Errorf("%s: %w", errUnableToParsePrvKey, err)
	}

	return nil
}
