package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/openbao/openbao/sdk/v2/logical"
)

const (
	errBody                           = Error("error body")
	errClientConfigNil                = Error("client configuration was nil")
	errExpiredAccessToken             = Error("access token expires_at is not in the future")
	errInvalidTokenExpiry             = Error("access token response missing valid expires_at")
	errMissingRevokeToken             = Error("missing access token to revoke")
	errMissingTokenReq                = Error("missing access token request")
	errParsingBaseURL                 = Error("parsing base URL")
	errUnableToBuildAccessTokenReq    = Error("unable to build access token request")
	errUnableToBuildAccessTokenRevReq = Error("unable to build access token revocation request")
	errUnableToBuildAccessTokenURL    = Error("unable to build access token URL")
	errUnableToCreateAccessToken      = Error("unable to create access token")
	errUnableToDecodeAccessTokenRes   = Error("unable to decode access token response")
	errUnableToDecodeInstallationsRes = Error("unable to decode installations list response")
	errUnableToGetInstallations       = Error("unable to get installations")
	errUnableToRevokeAccessToken      = Error("unable to revoke access token")
	errAppNotInstalled                = Error("app not installed in GitHub organization")
)

const (
	maxResponseBodyBytes  = 1 << 20
	bestEffortRevokeLimit = 5 * time.Second
)

// Client encapsulates an HTTP client for talking to the configured GitHub App.
type Client struct {
	*Config

	// RevocationURL is the access token revocation URL for this client.
	revocationURL *url.URL

	// revocationClient is an HTTP client used for unauthenticated GitHub App
	// installation token revocation requests.
	revocationClient *http.Client

	// installationsClient is an HTTP client used for authenticated GitHub App
	// installation token requests.
	installationsClient *http.Client

	// installationsTransport is the underlying HTTP transport wrapped by
	// ghinstallation.AppsTransport, which does not expose CloseIdleConnections.
	installationsTransport *http.Transport

	// InstallationsURL is the installations operations URL for this client.
	installationsURL *url.URL

	// URL is the access token URL template for this client.
	accessTokenURLTemplate string
}

// NewClient returns a newly constructed client from the provided config and
// with sensible default transport settings. It will error if it fails to
// validate necessary configuration formats like URIs and PEM encoded private
// keys.
func NewClient(config *Config) (*Client, error) {
	if config == nil {
		return nil, errClientConfigNil
	}

	// A sensible request timeout.
	reqTimeout := time.Millisecond * 10000

	// Initialise a new transport instead of using Go's default. This transport
	// has explicit timeouts and sensible defaults for max connections per host
	// (i.e. their zero values—unlimited—since the plugin typically only deals
	// with one host).
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: reqTimeout / 4,
		}).DialContext,
		TLSHandshakeTimeout: reqTimeout / 4,
		Proxy:               http.ProxyFromEnvironment,
	}

	// Create an GitHub App installation authenticated clone of transport.
	installationsTransport := transport.Clone()

	authenticatedTransport, err := ghinstallation.NewAppsTransport(
		installationsTransport,
		int64(config.AppID),
		[]byte(config.PrvKey),
	)
	if err != nil {
		return nil, err
	}

	baseURL, err := url.ParseRequestURI(config.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errParsingBaseURL, err)
	}

	// Ensure baseURL has a trailing slash so ResolveReference preserves any
	// configured path prefix (such as /api/v3 on GitHub Enterprise Server).
	resolvedBaseURL := *baseURL
	resolvedBaseURL.Path = strings.TrimRight(resolvedBaseURL.Path, "/") + "/"

	if resolvedBaseURL.RawPath != "" {
		resolvedBaseURL.RawPath = strings.TrimRight(resolvedBaseURL.RawPath, "/") + "/"
	}

	installationsURL := resolvedBaseURL.ResolveReference(&url.URL{Path: "app/installations"})

	return &Client{
		Config:        config,
		revocationURL: resolvedBaseURL.ResolveReference(&url.URL{Path: "installation/token"}),
		revocationClient: &http.Client{
			Timeout:   reqTimeout,
			Transport: transport,
		},
		installationsURL: installationsURL,
		installationsClient: &http.Client{
			Timeout:   reqTimeout,
			Transport: authenticatedTransport,
		},
		installationsTransport: installationsTransport,
		accessTokenURLTemplate: fmt.Sprintf(
			"%s/%%v/access_tokens",
			strings.TrimSuffix(installationsURL.String(), "/"),
		),
	}, nil
}

// CloseIdleConnections closes any idle connections held by the client's
// underlying HTTP transports.
func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}

	if c.revocationClient != nil {
		c.revocationClient.CloseIdleConnections()
	}

	if c.installationsClient != nil {
		c.installationsClient.CloseIdleConnections()
		closeAppsTransportClient(c.installationsClient.Transport)
	}

	if c.installationsTransport != nil {
		c.installationsTransport.CloseIdleConnections()
	}
}

func closeAppsTransportClient(tr http.RoundTripper) {
	appTr, ok := tr.(*ghinstallation.AppsTransport)
	if !ok || appTr == nil {
		return
	}

	if inner, innerOK := appTr.Client.(*http.Client); innerOK {
		if inner != nil {
			inner.CloseIdleConnections()
		}

		return
	}

	if closer, closerOK := appTr.Client.(interface{ CloseIdleConnections() }); closerOK && closer != nil {
		closer.CloseIdleConnections()
	}
}

type tokenRequest struct {
	// OrgName is the organization name of where the GitHub app is installed.
	//
	// NOTE: OrgName is not actually part of the GitHub access tokens API[1]
	// payload. If set, we use it to indirectly lookup a real installation ID.
	//
	// [1]: https://git.io/JsQ7n
	OrgName string `json:"org_name"`

	// tokenRequest embeds tokenConstraints.
	tokenConstraints

	// InstallationID is the installation identifier of the GitHub App.
	InstallationID int `json:"installation_id"`
}

// tokenConstraints allows for constraining the access scope of a token to
// specific repositories and permissions.
type tokenConstraints struct {
	// Permissions are the permissions granted to the access token, including
	// their access type.
	Permissions map[string]string `json:"permissions,omitempty"`
	// RepositoryIDs are the repository IDs that the token can access.
	RepositoryIDs []int `json:"repository_ids,omitempty"`
	// Repositories are the repository names that the token can access.
	Repositories []string `json:"repositories,omitempty"`
}

// statusCode models an HTTP response code.
type statusCode int

// Successful is true if the HTTP response code was between 200 and 300.
func (s statusCode) Successful() bool { return s >= 200 && s < 300 }

// Unsuccessful is true if the HTTP response code was not between 200 and 300.
func (s statusCode) Unsuccessful() bool { return !s.Successful() }

// Revoked is true if the HTTP response code was between 200 and 300, or was a
// 401 (Bad credentials).
func (s statusCode) Revoked() bool { return s.Successful() || s == 401 }

// Token returns a valid access token. If there are any failures on the wire or
// parsing request and response object, an error is returned.
func (c *Client) Token(ctx context.Context, tokReq *tokenRequest) (*logical.Response, error) {
	if tokReq == nil {
		return nil, errMissingTokenReq
	}

	// If installation ID is the default value, look up installation ID by
	// organization name first.
	if tokReq.InstallationID == 0 {
		var err error
		if tokReq.InstallationID, err = c.installationID(ctx, tokReq.OrgName); err != nil {
			return nil, err
		}
	}

	return c.token(ctx, tokReq)
}

func (c *Client) token(ctx context.Context, tokReq *tokenRequest) (*logical.Response, error) { //nolint:cyclop,funlen
	accessTokenURL, err := c.accessTokenURLForInstallationID(tokReq.InstallationID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errUnableToBuildAccessTokenURL, err)
	}

	// Marshal a request body of token constraints, if any.
	body := new(bytes.Buffer)
	if err = json.NewEncoder(body).Encode(tokReq.tokenConstraints); err != nil {
		return nil, err
	}

	// Build the token HTTP request.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, accessTokenURL.String(), body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errUnableToBuildAccessTokenReq, err)
	}

	req.Header.Set("User-Agent", projectName)

	if body.Len() > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	// Perform the request, re-using the shared transport.
	res, err := c.installationsClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errUnableToCreateAccessToken, err)
	}

	defer res.Body.Close() //nolint:errcheck

	if statusCode(res.StatusCode).Unsuccessful() {
		var bodyBytes []byte

		if bodyBytes, err = io.ReadAll(io.LimitReader(res.Body, maxResponseBodyBytes)); err != nil {
			return nil, fmt.Errorf("%s: %w", errUnableToCreateAccessToken, err)
		}

		bodyErr := fmt.Errorf("%s: %s", res.Status, string(bodyBytes))

		return nil, fmt.Errorf("%s: %w", errUnableToCreateAccessToken, bodyErr)
	}

	var resData map[string]any
	if err = json.NewDecoder(res.Body).Decode(&resData); err != nil {
		return nil, fmt.Errorf("%w: %v", errUnableToDecodeAccessTokenRes, err)
	}

	tokenStr, ok := resData["token"].(string)
	if !ok || strings.TrimSpace(tokenStr) == "" {
		return nil, fmt.Errorf("%w: missing token in response", errUnableToDecodeAccessTokenRes)
	}

	ttl, err := parseTokenTTL(resData["expires_at"])
	if err != nil {
		c.revokeBestEffort(ctx, tokenStr)

		return nil, err
	}

	// If excluding repository metadata, reduce memory consumption by trimming
	// it to a simple list of repository names.
	if c.ExcludeRepositoryMetadata {
		if repos, hasRepos := resData["repositories"].([]any); hasRepos {
			resData["repositories"] = trimRepositoryMetadata(repos)
		}
	}

	if hashedToken, hasHash := hashedTokenFromValue(tokenStr); hasHash {
		resData["hashed_token"] = hashedToken
	}

	// Enrich the response with what we know about the installation.
	tokRes := &logical.Response{Data: resData}
	tokRes.Data["installation_id"] = tokReq.InstallationID

	if tokReq.OrgName != "" {
		tokRes.Data["org_name"] = tokReq.OrgName
	}

	// Attach a non-renewable lease aligned to GitHub's `expires_at` field and
	// persist the token in Secret.InternalData so revocation does not depend on
	// client response data alone.
	tokRes.Secret = &logical.Secret{
		InternalData: map[string]any{
			"secret_type": backendSecretType,
			"token":       tokenStr,
		},
		LeaseOptions: logical.LeaseOptions{
			TTL:       ttl,
			MaxTTL:    ttl,
			Renewable: false,
		},
	}

	return tokRes, nil
}

func parseTokenTTL(rawExpiresAt any) (time.Duration, error) {
	expiresAtStr, ok := rawExpiresAt.(string)
	if !ok || strings.TrimSpace(expiresAtStr) == "" {
		return 0, errInvalidTokenExpiry
	}

	expiresAtTime, err := time.Parse(time.RFC3339, expiresAtStr)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", errInvalidTokenExpiry, err)
	}

	ttl := time.Until(expiresAtTime)
	if ttl <= 0 {
		return 0, errExpiredAccessToken
	}

	// OpenBao rounds lease durations to whole seconds and substitutes the mount's
	// default TTL (32 days) when TTL is <= 0. Clamp sub-second positive lifetimes
	// up to one second so a valid short-lived token never falls back to the mount
	// default.
	if ttl < time.Second {
		ttl = time.Second
	}

	return ttl, nil
}

func (c *Client) revokeBestEffort(ctx context.Context, token string) {
	if c == nil || c.revocationURL == nil || c.revocationClient == nil {
		return
	}

	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bestEffortRevokeLimit)
	defer cancel()

	_, _ = c.RevokeToken(revokeCtx, token)
}

func trimRepositoryMetadata(repos []any) []any {
	repoNames := make([]any, 0, len(repos))

	for _, repo := range repos {
		repoMap, ok := repo.(map[string]any)
		if !ok {
			continue
		}

		if name, hasName := repoMap["name"]; hasName {
			repoNames = append(repoNames, name)
		}
	}

	return repoNames
}

func (c *Client) accessTokenURLForInstallationID(installationID int) (*url.URL, error) {
	return url.ParseRequestURI(fmt.Sprintf(c.accessTokenURLTemplate, installationID))
}

func hashedTokenFromValue(token any) (string, bool) {
	tokenStr, ok := token.(string)
	if !ok || tokenStr == "" {
		return "", false
	}

	hash := sha256.Sum256([]byte(tokenStr))

	return base64.StdEncoding.EncodeToString(hash[:]), true
}

// ListInstallations retrieves a list of App installations associated with the
// client. It returns a logical.Response containing a map where the keys are
// account names and the values are corresponding installation IDs. In case of
// an error during the fetch operation, it returns nil and the error.
func (c *Client) ListInstallations(ctx context.Context) (*logical.Response, error) {
	instResult, err := c.fetchInstallations(ctx)
	if err != nil {
		return nil, err
	}

	installations := make(map[string]any, len(instResult))
	for _, v := range instResult {
		installations[v.Account.Login] = v.ID
	}

	return &logical.Response{Data: installations}, nil
}

// installationID makes a round trip to the configured GitHub API in an attempt
// to get the installation ID of the App.
func (c *Client) installationID(ctx context.Context, orgName string) (int, error) {
	instResult, err := c.fetchInstallations(ctx)
	if err != nil {
		return 0, err
	}

	for _, v := range instResult {
		if strings.EqualFold(v.Account.Login, orgName) {
			return v.ID, nil
		}
	}

	return 0, errAppNotInstalled
}

// fetchInstallations makes a request to the GitHub API to fetch the installations.
func (c *Client) fetchInstallations(ctx context.Context) ([]installation, error) {
	var allInstallations []installation

	pageURL := c.installationsURL.String()
	for pageURL != "" {
		instResult, nextPageURL, err := c.fetchInstallationsPage(ctx, pageURL)
		if err != nil {
			return nil, err
		}

		allInstallations = append(allInstallations, instResult...)
		pageURL = nextPageURL
	}

	return allInstallations, nil
}

func (c *Client) fetchInstallationsPage(ctx context.Context, pageURL string) ([]installation, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, "", err
	}

	req.Header.Set("User-Agent", projectName)

	// Perform the request, re-using the client's shared transport.
	res, err := c.installationsClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", errUnableToGetInstallations, err)
	}

	defer res.Body.Close() //nolint:errcheck

	if statusCode(res.StatusCode).Unsuccessful() {
		var bodyBytes []byte

		if bodyBytes, err = io.ReadAll(res.Body); err != nil {
			return nil, "", fmt.Errorf("%s: %w", errUnableToGetInstallations, err)
		}

		bodyErr := fmt.Errorf("%s: %s", res.Status, string(bodyBytes))

		return nil, "", fmt.Errorf("%s: %w", errUnableToGetInstallations, bodyErr)
	}

	var instResult []installation
	if err = json.NewDecoder(res.Body).Decode(&instResult); err != nil {
		return nil, "", fmt.Errorf("%s: %w", errUnableToDecodeInstallationsRes, err)
	}

	return instResult, getNextPageURL(res.Header.Get("Link")), nil
}

// getNextPageURL parses the Link header to find the URL for the next page.
func getNextPageURL(linkHeader string) string {
	if linkHeader == "" {
		return ""
	}

	links := strings.Split(linkHeader, ",")
	for _, link := range links {
		parts := strings.Split(strings.TrimSpace(link), ";")
		if len(parts) < 2 {
			continue
		}

		urlPart := strings.Trim(parts[0], "<>")
		relPart := strings.TrimSpace(parts[1])

		if relPart == `rel="next"` {
			return urlPart
		}
	}

	return ""
}

// Model the parts of a installations list response that we care about.
type (
	account struct {
		Login string `json:"login"`
	}
	installation struct {
		Account account `json:"account"`
		ID      int     `json:"id"`
	}
)

// RevokeToken takes a valid access token and performs a revocation against
// GitHub's APIs. If there are any failures on the wire or parsing request
// and response object, an error is returned.
func (c *Client) RevokeToken(ctx context.Context, token string) (*logical.Response, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errMissingRevokeToken
	}

	// Build the revocation request.
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.revocationURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errUnableToBuildAccessTokenRevReq, err)
	}

	req.Header.Set("User-Agent", projectName)
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", token))

	// Perform the request, re-using the shared transport.
	res, err := c.revocationClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errUnableToRevokeAccessToken, err)
	}

	defer res.Body.Close() //nolint:errcheck

	if !statusCode(res.StatusCode).Revoked() {
		var bodyBytes []byte

		if bodyBytes, err = io.ReadAll(io.LimitReader(res.Body, maxResponseBodyBytes)); err != nil {
			return nil, fmt.Errorf("%s: %w", errUnableToRevokeAccessToken, err)
		}

		bodyErr := fmt.Errorf("%s: %s", res.Status, string(bodyBytes))

		return nil, fmt.Errorf("%s: %w", errUnableToRevokeAccessToken, bodyErr)
	}

	// Drain small response bodies (such as GitHub's 401 JSON body) so the HTTP
	// transport can reuse the underlying connection.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxResponseBodyBytes))

	return &logical.Response{}, nil
}
