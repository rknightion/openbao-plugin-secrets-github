package github

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/openbao/openbao/sdk/v2/framework"
)

const (
	githubPublicAPI      = "https://api.github.com"
	envAllowInsecureHTTP = "OPENBAO_GITHUB_ALLOW_INSECURE_HTTP"
)

const (
	errUnableToParsePrvKey  = Error("unable to parse private key")
	errUnableToParseBaseURL = Error("unable to parse base URL")
	errBaseURLMustUseHTTPS  = Error("base URL must use HTTPS")
	errBaseURLMissingHost   = Error("base URL must include a host")
	errBaseURLHasUserInfo   = Error("base URL must not include user information")
	errInsecureBaseURLLocal = Error("insecure base URL must use a loopback host")
	errAppIDMustBePositive  = Error("app_id must be a positive integer")
	errFieldDataNil         = Error("field data passed for updating was nil")
	errKeyNotPEMFormat      = Error("key is not a PEM formatted RSA private key")
	errBaseURLNeedsPrvKey   = Error("prv_key must be provided when changing base_url")
)

// Config holds all configuration for the backend.
type Config struct {
	// PrvKey is the private key for signing GitHub access token requests (JWTs).
	// NOTE: Must be a PEM-encoded RSA private key in PKCS#1 (RSA PRIVATE KEY)
	// or PKCS#8 (PRIVATE KEY) format.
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
func (c *Config) Update(d *framework.FieldData) (bool, error) {
	return c.update(d, false)
}

func (c *Config) update(d *framework.FieldData, allowInsecureHTTP bool) (bool, error) {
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

		nv, err := validateBaseURLUpdate(
			baseURL.(string), next.BaseURL, next.PrvKey, hasPrvKey, allowInsecureHTTP,
		)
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
		nv := appID.(int)
		if nv <= 0 {
			return false, errAppIDMustBePositive
		}

		if next.AppID != nv {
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
	hasPrvKey, allowInsecureHTTP bool,
) (string, error) {
	nv, err := parseBaseURL(rawBaseURL, allowInsecureHTTP)
	if err != nil {
		return "", fmt.Errorf("%w: %w", errUnableToParseBaseURL, err)
	}

	// The client signs JWTs with the stored key and sends them to the base URL.
	// Require the key with a new base URL so that a caller who cannot read the
	// key cannot redirect a valid JWT to a host they control.
	if currentBaseURL != nv.String() && storedPrvKey != "" && !hasPrvKey {
		return "", errBaseURLNeedsPrvKey
	}

	return nv.String(), nil
}

// parseBaseURL returns an absolute URL suitable for credential-bearing GitHub
// API requests. Plaintext HTTP is limited to an explicit development mode.
func parseBaseURL(rawBaseURL string, allowInsecureHTTP bool) (*url.URL, error) {
	baseURL, err := url.ParseRequestURI(rawBaseURL)
	if err != nil {
		// Strip *url.Error.URL so malformed URLs containing userinfo never
		// repeat credentials in error messages.
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			return nil, fmt.Errorf("%s: %w", urlErr.Op, urlErr.Err)
		}

		return nil, err
	}

	if baseURL.User != nil {
		return nil, errBaseURLHasUserInfo
	}

	if baseURL.Hostname() == "" {
		return nil, errBaseURLMissingHost
	}

	secure := strings.EqualFold(baseURL.Scheme, "https")
	if !secure {
		if !allowInsecureHTTP || !strings.EqualFold(baseURL.Scheme, "http") {
			return nil, errBaseURLMustUseHTTPS
		}

		if !isLoopbackHost(baseURL.Hostname()) {
			return nil, errInsecureBaseURLLocal
		}
	}

	// URL schemes are case-insensitive, while net/http expects a canonical
	// lower-case spelling when dispatching a request.
	baseURL.Scheme = strings.ToLower(baseURL.Scheme)

	return baseURL, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}

func insecureHTTPAllowed() bool {
	allowed, err := strconv.ParseBool(os.Getenv(envAllowInsecureHTTP))

	return err == nil && allowed
}

func validatePrvKeyStr(k string) error {
	pemKey, rest := pem.Decode([]byte(k))
	if pemKey == nil || len(bytes.TrimSpace(rest)) != 0 {
		return errKeyNotPEMFormat
	}

	if _, encrypted := pemKey.Headers["Proc-Type"]; encrypted {
		return errKeyNotPEMFormat
	}

	switch pemKey.Type {
	case "RSA PRIVATE KEY":
		if _, err := x509.ParsePKCS1PrivateKey(pemKey.Bytes); err != nil {
			return fmt.Errorf("%w: %w", errUnableToParsePrvKey, err)
		}

		return nil
	case "PRIVATE KEY":
		parsedKey, err := x509.ParsePKCS8PrivateKey(pemKey.Bytes)
		if err != nil {
			return fmt.Errorf("%w: %w", errUnableToParsePrvKey, err)
		}

		if _, ok := parsedKey.(*rsa.PrivateKey); !ok {
			return errKeyNotPEMFormat
		}

		return nil
	default:
		return errKeyNotPEMFormat
	}
}
