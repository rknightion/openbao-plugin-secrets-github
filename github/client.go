package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/openbao/openbao/sdk/v2/logical"
)

const (
	errClientConfigNil                = Error("client configuration was nil")
	errExpiredAccessToken             = Error("access token expires_at is not in the future")
	errInvalidTokenExpiry             = Error("access token response missing valid expires_at")
	errMissingRevokeToken             = Error("missing access token to revoke")
	errInvalidRevocationURL           = Error("invalid token revocation URL")
	errInvalidAPIURL                  = Error("invalid GitHub API URL")
	errRevocationRedirect             = Error("token revocation redirect refused")
	errInstallationAggregateBodyLimit = Error("installation aggregate response body limit exceeded")
	errInstallationEntryLimit         = Error("installation entry limit exceeded")
	errInstallationLinkHeaderLimit    = Error("installation link header limit exceeded")
	errInstallationPageLimit          = Error("installation page limit exceeded")
	errInstallationPageURLLimit       = Error("installation page URL limit exceeded")
	errInstallationPaginationCycle    = Error("installation pagination cycle detected")
	errInstallationPaginationTimeout  = Error("installation pagination duration limit exceeded")
	errMissingTokenReq                = Error("missing access token request")
	errParsingBaseURL                 = Error("parsing base URL")
	errResponseBodyTooLarge           = Error("response body limit exceeded")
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
	bestEffortRevokeLimit                  = 5 * time.Second
	maxAccessTokenResponseBytes      int64 = 8 << 20
	maxErrorHeaderBytes                    = 128
	maxErrorResponseBytes            int64 = 16 << 10
	maxInstallationLinkHeaderBytes         = 16 << 10
	maxInstallationPageResponseBytes int64 = 4 << 20
	maxInstallationPageURLBytes            = 8 << 10
	maxInstallationResponseBytes     int64 = 32 << 20
	maxInstallationEntries                 = 10_000
	maxInstallationPages                   = 100
	maxInstallationFetchDuration           = 30 * time.Second
	maxRequestAttempts                     = 3
	maxRetryWait                           = 10 * time.Second
)

// Client encapsulates an HTTP client for talking to the configured GitHub App.
type Client struct {
	*Config

	// apiBaseURL is the configured API origin and path prefix that every
	// response-directed request must remain within.
	apiBaseURL *url.URL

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

const requestTimeout = 10 * time.Second

// NewClient returns a newly constructed client from the provided config and
// with sensible default transport settings. It will error if it fails to
// validate necessary configuration formats like URIs and PEM encoded private
// keys.
func NewClient(config *Config) (*Client, error) {
	return newClient(config, false)
}

func newClient(config *Config, allowInsecureHTTP bool) (*Client, error) {
	if config == nil {
		return nil, errClientConfigNil
	}

	// Initialise a new transport instead of using Go's default. This transport
	// has explicit timeouts and sensible defaults for max connections per host
	// (i.e. their zero values—unlimited—since the plugin typically only deals
	// with one host).
	transport := newHTTPTransport()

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

	baseURL, err := parseBaseURL(config.BaseURL, allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errParsingBaseURL, err)
	}

	// Ensure baseURL has a trailing slash so ResolveReference preserves any
	// configured path prefix (such as /api/v3 on GitHub Enterprise Server).
	resolvedBaseURL := *baseURL
	resolvedBaseURL.Path = strings.TrimRight(resolvedBaseURL.Path, "/") + "/"

	if resolvedBaseURL.RawPath != "" {
		resolvedBaseURL.RawPath = strings.TrimRight(resolvedBaseURL.RawPath, "/") + "/"
	}

	installationsURL := resolvedBaseURL.ResolveReference(&url.URL{Path: "app/installations"})

	revocationURL, err := parseRevocationURL(
		allowInsecureHTTP, resolvedBaseURL.ResolveReference(&url.URL{Path: "installation/token"}).String(),
	)
	if err != nil {
		return nil, err
	}

	client := &Client{Config: config,
		revocationURL:    revocationURL,
		revocationClient: newHTTPRevocationClient(transport, revocationURL),
		apiBaseURL:       &resolvedBaseURL,
		installationsURL: installationsURL,
		installationsClient: &http.Client{
			Timeout:   requestTimeout,
			Transport: authenticatedTransport,
		},
		installationsTransport: installationsTransport,
		accessTokenURLTemplate: fmt.Sprintf(
			"%s/%%v/access_tokens",
			strings.TrimSuffix(installationsURL.String(), "/"),
		),
	}

	// AppsTransport signs each request, including any redirect followed by this client.
	client.installationsClient.CheckRedirect = client.checkRedirect

	return client, nil
}

func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errInvalidAPIURL
	}

	return c.validateAPIURL(req.URL)
}

func (c *Client) validateAPIURL(target *url.URL) error {
	if target == nil || c.apiBaseURL == nil || target.User != nil || target.Opaque != "" {
		return errInvalidAPIURL
	}

	if !strings.EqualFold(target.Scheme, c.apiBaseURL.Scheme) ||
		!strings.EqualFold(target.Hostname(), c.apiBaseURL.Hostname()) ||
		target.Port() != c.apiBaseURL.Port() ||
		!urlPathWithinPrefix(target.Path, c.apiBaseURL.Path) {
		return errInvalidAPIURL
	}

	return nil
}

func urlPathWithinPrefix(targetPath, prefixPath string) bool {
	if strings.Contains(targetPath, `\`) {
		return false
	}

	targetPath = canonicalURLPath(targetPath)
	prefixPath = canonicalURLPath(prefixPath)

	return prefixPath == "/" || targetPath == prefixPath || strings.HasPrefix(targetPath, prefixPath+"/")
}

func canonicalURLPath(urlPath string) string {
	if urlPath == "" {
		return "/"
	}

	return path.Clean("/" + strings.TrimPrefix(urlPath, "/"))
}

// newRevocationClient constructs a client that can revoke a leased token
// without consulting mutable backend configuration.
func newRevocationClient(
	rawRevocationURL string,
	allowInsecureHTTP bool,
	transport *http.Transport,
) (*Client, error) {
	revocationURL, err := parseRevocationURL(allowInsecureHTTP, rawRevocationURL)
	if err != nil {
		return nil, err
	}

	if transport == nil {
		transport = newHTTPTransport()
	}

	return &Client{
		revocationURL:    revocationURL,
		revocationClient: newHTTPRevocationClient(transport, revocationURL),
	}, nil
}

func newHTTPTransport() *http.Transport {
	return &http.Transport{
		DialContext: (&net.Dialer{
			Timeout: requestTimeout / 4,
		}).DialContext,
		TLSHandshakeTimeout: requestTimeout / 4,
		Proxy:               http.ProxyFromEnvironment,
		ForceAttemptHTTP2:   true,
		IdleConnTimeout:     90 * time.Second,
	}
}

func newHTTPRevocationClient(transport http.RoundTripper, revocationURL *url.URL) *http.Client {
	return &http.Client{
		Timeout:   requestTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || !sameOrigin(req.URL, revocationURL) {
				return errRevocationRedirect
			}

			return nil
		},
	}
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) &&
		originPort(a) == originPort(b)
}

func originPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}

	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}

	return "80"
}

// parseRevocationURL accepts HTTPS destinations and loopback HTTP destinations
// used by local development and tests. Credentials, queries, and fragments are
// never valid parts of the GitHub token revocation endpoint.
func parseRevocationURL(allowInsecureHTTP bool, rawRevocationURL string) (*url.URL, error) {
	revocationURL, err := parseBaseURL(rawRevocationURL, allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidRevocationURL, err)
	}

	if revocationURL.User != nil || revocationURL.RawQuery != "" ||
		revocationURL.Fragment != "" || strings.Contains(rawRevocationURL, "#") {
		return nil, errInvalidRevocationURL
	}

	return revocationURL, nil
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

func (c *Client) token(ctx context.Context, tokReq *tokenRequest) (*logical.Response, error) {
	accessTokenURL, err := c.accessTokenURLForInstallationID(tokReq.InstallationID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToBuildAccessTokenURL, err)
	}

	// Marshal a request body of token constraints, if any.
	body := new(bytes.Buffer)
	if err = json.NewEncoder(body).Encode(tokReq.tokenConstraints); err != nil {
		return nil, err
	}

	// Build the token HTTP request.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, accessTokenURL.String(), body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToBuildAccessTokenReq, err)
	}

	req.Header.Set("User-Agent", projectNameOrDefault())

	if body.Len() > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := doWithRetry(c.installationsClient, req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToCreateAccessToken, err)
	}

	defer res.Body.Close()

	if statusCode(res.StatusCode).Unsuccessful() {
		observeUpstreamError(upstreamOpToken, upstreamErrorReason(res))

		return nil, fmt.Errorf(
			"%w: %w",
			errUnableToCreateAccessToken,
			boundedUpstreamError(res),
		)
	}

	var resData map[string]any
	if _, err = decodeBoundedJSON(res.Body, maxAccessTokenResponseBytes, &resData); err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToDecodeAccessTokenRes, err)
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
			"token":       tokenStr, keyRevocationURL: c.revocationURL.String(),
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
		return 0, fmt.Errorf("%w: %w", errInvalidTokenExpiry, err)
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
	return c.listInstallations(ctx, false)
}

// ListInstallationsDetailed retrieves a list of App installations associated
// with the client, returning metadata (id, account_type, repository_selection,
// permissions, and suspended_at) keyed by account login.
func (c *Client) ListInstallationsDetailed(ctx context.Context) (*logical.Response, error) {
	return c.listInstallations(ctx, true)
}

func (c *Client) listInstallations(ctx context.Context, detailed bool) (*logical.Response, error) {
	instResult, err := c.fetchInstallations(ctx)
	if err != nil {
		return nil, err
	}

	installations := make(map[string]any, len(instResult))
	for _, v := range instResult {
		if !detailed {
			installations[v.Account.Login] = v.ID
			continue
		}

		permissions := map[string]string{}
		if v.Permissions != nil {
			permissions = maps.Clone(v.Permissions)
		}

		var suspendedAt any
		if v.SuspendedAt != nil {
			suspendedAt = *v.SuspendedAt
		}

		installations[v.Account.Login] = map[string]any{
			"id":                   v.ID,
			"account_type":         v.Account.Type,
			"repository_selection": v.RepositorySelection,
			"permissions":          permissions,
			"suspended_at":         suspendedAt,
		}
	}

	return &logical.Response{Data: installations}, nil
}

// installationID makes a round trip to the configured GitHub API in an attempt
// to get the installation ID of the App, stopping once a page holds a match.
func (c *Client) installationID(ctx context.Context, orgName string) (int, error) {
	var (
		matchedID int
		found     bool
	)

	_, err := c.fetchInstallationsWithLimitsUntil(
		ctx,
		defaultInstallationFetchLimits(),
		func(page []installation) bool {
			for _, v := range page {
				if strings.EqualFold(v.Account.Login, orgName) {
					matchedID = v.ID
					found = true

					return true
				}
			}

			return false
		},
	)
	if err != nil {
		return 0, err
	}

	if found {
		return matchedID, nil
	}

	return 0, errAppNotInstalled
}

func defaultInstallationFetchLimits() installationFetchLimits {
	return installationFetchLimits{
		maxPages:      maxInstallationPages,
		maxEntries:    maxInstallationEntries,
		maxLinkBytes:  maxInstallationLinkHeaderBytes,
		maxPageBytes:  maxInstallationPageResponseBytes,
		maxPageURL:    maxInstallationPageURLBytes,
		maxTotalBytes: maxInstallationResponseBytes,
		timeout:       maxInstallationFetchDuration,
	}
}

// fetchInstallations makes a request to the GitHub API to fetch the installations.
func (c *Client) fetchInstallations(ctx context.Context) ([]installation, error) {
	return c.fetchInstallationsWithLimits(ctx, defaultInstallationFetchLimits())
}

type installationFetchLimits struct {
	maxPages      int
	maxEntries    int
	maxLinkBytes  int
	maxPageBytes  int64
	maxPageURL    int
	maxTotalBytes int64
	timeout       time.Duration
}

func (c *Client) firstInstallationsPageURL() (string, error) {
	if c.installationsURL == nil {
		return "", errInvalidAPIURL
	}

	firstPageURL, err := url.Parse(c.installationsURL.String())
	if err != nil {
		return "", err
	}

	query := firstPageURL.Query()
	query.Set("per_page", "100")
	firstPageURL.RawQuery = query.Encode()

	return firstPageURL.String(), nil
}

func (c *Client) fetchInstallationsWithLimits(
	ctx context.Context,
	limits installationFetchLimits,
) ([]installation, error) {
	return c.fetchInstallationsWithLimitsUntil(ctx, limits, nil)
}

func (c *Client) fetchInstallationsWithLimitsUntil(
	ctx context.Context,
	limits installationFetchLimits,
	stop func([]installation) bool,
) ([]installation, error) {
	var allInstallations []installation

	seenPageURLs := make(map[[sha256.Size]byte]struct{}, limits.maxPages)

	var responseBytes int64

	fetchCtx, cancel := installationFetchContext(ctx, limits.timeout)
	defer cancel()

	pageURL, err := c.firstInstallationsPageURL()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToGetInstallations, err)
	}

	for pageURL != "" {
		if err := checkInstallationFetchLimits(
			fetchCtx,
			pageURL,
			seenPageURLs,
			len(allInstallations),
			responseBytes,
			limits,
		); err != nil {
			return nil, fmt.Errorf("%w: %w", errUnableToGetInstallations, err)
		}

		seenPageURLs[installationPageKey(pageURL)] = struct{}{}
		pageBodyLimit := min(limits.maxPageBytes, limits.maxTotalBytes-responseBytes)
		entryLimit := limits.maxEntries - len(allInstallations)

		instResult, nextPageURL, pageBytes, err := c.fetchInstallationsPage(
			fetchCtx,
			pageURL,
			pageBodyLimit,
			entryLimit,
			limits.maxLinkBytes,
		)
		responseBytes += pageBytes

		if err != nil {
			if errors.Is(err, errResponseBodyTooLarge) && pageBodyLimit < limits.maxPageBytes {
				return nil, fmt.Errorf(
					"%w: %w: maximum is %d bytes",
					errUnableToGetInstallations,
					errInstallationAggregateBodyLimit,
					limits.maxTotalBytes,
				)
			}

			if cause := contextCause(fetchCtx); errors.Is(cause, errInstallationPaginationTimeout) {
				return nil, fmt.Errorf("%w: %w", errUnableToGetInstallations, cause)
			}

			return nil, err
		}

		allInstallations = append(allInstallations, instResult...)
		if stop != nil && stop(instResult) {
			break
		}

		pageURL = nextPageURL
	}

	return allInstallations, nil
}

func (c *Client) fetchInstallationsPage(
	ctx context.Context,
	pageURL string,
	bodyLimit int64,
	entryLimit int,
	linkHeaderLimit int,
) ([]installation, string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err == nil {
		err = c.validateAPIURL(req.URL)
	}

	if err != nil {
		return nil, "", 0, err
	}

	req.Header.Set("User-Agent", projectNameOrDefault())

	res, err := doWithRetry(c.installationsClient, req)
	if err != nil {
		return nil, "", 0, fmt.Errorf("%w: %w", errUnableToGetInstallations, err)
	}

	defer res.Body.Close()

	if statusCode(res.StatusCode).Unsuccessful() {
		observeUpstreamError(upstreamOpInstallations, upstreamErrorReason(res))

		return nil, "", 0, fmt.Errorf(
			"%w: %w",
			errUnableToGetInstallations,
			boundedUpstreamError(res),
		)
	}

	instResult, responseBytes, err := decodeInstallations(
		res.Body,
		bodyLimit,
		entryLimit,
	)
	if err != nil {
		return nil, "", responseBytes, fmt.Errorf("%w: %w", errUnableToDecodeInstallationsRes, err)
	}

	nextPageURL, err := getNextPageURL(res.Header.Get("Link"), linkHeaderLimit)
	if err != nil {
		return nil, "", responseBytes, fmt.Errorf("%w: %w", errUnableToGetInstallations, err)
	}

	if nextPageURL != "" {
		base := responseURL(res, req.URL)

		next, err := c.resolveAPIURL(base, nextPageURL)
		if err != nil {
			return nil, "", responseBytes, fmt.Errorf("%w: %w", errUnableToGetInstallations, err)
		}

		nextPageURL = next.String()
	}

	return instResult, nextPageURL, responseBytes, nil
}

func responseURL(res *http.Response, fallback *url.URL) *url.URL {
	if res.Request != nil && res.Request.URL != nil {
		return res.Request.URL
	}

	return fallback
}

func installationFetchContext(
	ctx context.Context,
	timeout time.Duration,
) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return nil, func() {}
	}

	timeoutErr := fmt.Errorf("%w: maximum is %s", errInstallationPaginationTimeout, timeout)

	return context.WithTimeoutCause(ctx, timeout, timeoutErr)
}

func checkInstallationFetchLimits(
	ctx context.Context,
	pageURL string,
	seenPageURLs map[[sha256.Size]byte]struct{},
	entryCount int,
	responseBytes int64,
	limits installationFetchLimits,
) error {
	if cause := contextCause(ctx); cause != nil {
		return cause
	}

	if len(pageURL) > limits.maxPageURL {
		return fmt.Errorf("%w: maximum is %d bytes", errInstallationPageURLLimit, limits.maxPageURL)
	}

	if _, seen := seenPageURLs[installationPageKey(pageURL)]; seen {
		return errInstallationPaginationCycle
	}

	if len(seenPageURLs) >= limits.maxPages {
		return fmt.Errorf("%w: maximum is %d pages", errInstallationPageLimit, limits.maxPages)
	}

	if entryCount >= limits.maxEntries {
		return fmt.Errorf("%w: maximum is %d entries", errInstallationEntryLimit, limits.maxEntries)
	}

	if responseBytes >= limits.maxTotalBytes {
		return fmt.Errorf(
			"%w: maximum is %d bytes",
			errInstallationAggregateBodyLimit,
			limits.maxTotalBytes,
		)
	}

	return nil
}

func contextCause(ctx context.Context) error {
	if ctx == nil {
		return nil
	}

	return context.Cause(ctx)
}

func installationPageKey(pageURL string) [sha256.Size]byte {
	parsedURL, err := url.Parse(pageURL)
	if err != nil {
		return sha256.Sum256([]byte(pageURL))
	}

	parsedURL.Fragment = ""
	parsedURL.RawQuery = parsedURL.Query().Encode()

	return sha256.Sum256([]byte(parsedURL.String()))
}

func decodeInstallations(
	body io.Reader,
	bodyLimit int64,
	entryLimit int,
) ([]installation, int64, error) {
	limitedBody := &io.LimitedReader{R: body, N: bodyLimit + 1}
	decoder := json.NewDecoder(limitedBody)

	openingToken, decodeErr := decoder.Token()

	openingDelimiter, isDelimiter := openingToken.(json.Delim)
	if decodeErr == nil && (!isDelimiter || openingDelimiter != '[') {
		decodeErr = errors.New("expected a JSON array")
	}

	installations := make([]installation, 0, min(entryLimit, 100))
	for decodeErr == nil && decoder.More() {
		if len(installations) >= entryLimit {
			decodeErr = fmt.Errorf("%w: maximum is %d entries", errInstallationEntryLimit, entryLimit)
			break
		}

		var inst installation
		if decodeErr = decoder.Decode(&inst); decodeErr == nil {
			installations = append(installations, inst)
		}
	}

	if decodeErr == nil {
		_, decodeErr = decoder.Token()
	}

	responseBytes, decodeErr := finishBoundedDecode(limitedBody, bodyLimit, decodeErr)

	return installations, responseBytes, decodeErr
}

func decodeBoundedJSON(body io.Reader, bodyLimit int64, value any) (int64, error) {
	limitedBody := &io.LimitedReader{R: body, N: bodyLimit + 1}
	decodeErr := json.NewDecoder(limitedBody).Decode(value)

	return finishBoundedDecode(limitedBody, bodyLimit, decodeErr)
}

func finishBoundedDecode(
	limitedBody *io.LimitedReader,
	bodyLimit int64,
	decodeErr error,
) (int64, error) {
	_, readErr := io.Copy(io.Discard, limitedBody)
	responseBytes := bodyLimit + 1 - limitedBody.N

	if responseBytes > bodyLimit {
		return responseBytes, fmt.Errorf("%w: maximum is %d bytes", errResponseBodyTooLarge, bodyLimit)
	}

	if decodeErr != nil {
		return responseBytes, decodeErr
	}

	return responseBytes, readErr
}

// doWithRetry leaves the final response body to the caller, which owns decoding
// and error reporting. Only the bodies of discarded attempts are closed here.
func doWithRetry(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx := req.Context()

	for attempt := 0; ; attempt++ {
		// The App transport adds headers in place. Keep the original request and
		// its headers pristine, and reopen the request body after the first try.
		next := req.Clone(ctx)
		if attempt > 0 && req.Body != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}

			next.Body = body
		}

		res, err := client.Do(next)
		// Do can return both a response and an error when it refuses a redirect.
		if attempt+1 == maxRequestAttempts || ctx.Err() != nil ||
			(res != nil && err != nil) || (req.Body != nil && req.GetBody == nil) {
			return res, err
		}

		wait, retry := upstreamRetryWait(req.Method, res, attempt)
		deadline, hasDeadline := ctx.Deadline()
		if !retry || (hasDeadline && wait >= time.Until(deadline)) {
			return res, err
		}

		if res != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxErrorResponseBytes))
			_ = res.Body.Close()
		}

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}

		timer.Stop()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
}

func upstreamRetryWait(method string, res *http.Response, attempt int) (time.Duration, bool) {
	idempotent := method == http.MethodGet || method == http.MethodDelete
	base := (125 * time.Millisecond) << attempt
	backoff := base + rand.N(base) //nolint:gosec // G404: retry jitter is not security-sensitive.

	if res == nil {
		return backoff, idempotent
	}

	rateLimited := isRateLimitedResponse(res)
	switch {
	case rateLimited:
		// A rate limit reached after following a redirect does not establish
		// that the original token POST was rejected before minting.
		if !idempotent && (res.Request == nil || res.Request.Response != nil) {
			return 0, false
		}
	case !idempotent || res.StatusCode < 500 || res.StatusCode >= 600:
		return 0, false
	}

	if value := strings.TrimSpace(res.Header.Get("Retry-After")); value != "" {
		if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
			if seconds < 0 || seconds > int64(maxRetryWait/time.Second) {
				return 0, false
			}

			return max(backoff, time.Duration(seconds)*time.Second), true
		}

		date, err := http.ParseTime(value)
		if err != nil {
			return 0, false
		}

		wait := max(backoff, time.Until(date))

		return wait, wait <= maxRetryWait
	}

	if !rateLimited {
		return backoff, true
	}

	// Without a server-supplied wait or reset, the limit may not clear soon.
	if strings.TrimSpace(res.Header.Get("X-RateLimit-Remaining")) != "0" {
		return 0, false
	}

	now := time.Now()
	reset, err := strconv.ParseInt(strings.TrimSpace(res.Header.Get("X-RateLimit-Reset")), 10, 64)
	if err != nil || reset <= 0 || reset > now.Add(maxRetryWait).Unix() {
		return 0, false
	}

	return max(backoff, time.Unix(reset, 0).Sub(now)), true
}

func boundedUpstreamError(res *http.Response) error {
	meta := upstreamErrorHeaders(res)

	bodyBytes, err := io.ReadAll(io.LimitReader(res.Body, maxErrorResponseBytes+1))
	if err != nil {
		return err
	}

	truncated := int64(len(bodyBytes)) > maxErrorResponseBytes
	if truncated {
		bodyBytes = bodyBytes[:maxErrorResponseBytes]
	}

	bodySummary := sanitizeUpstreamErrorBody(string(bodyBytes))
	if truncated {
		bodySummary = strings.TrimSpace(bodySummary + " [truncated]")
	}

	prefix := res.Status
	if meta != "" {
		prefix = fmt.Sprintf("%s (%s)", res.Status, meta)
	}

	if bodySummary == "" {
		return errors.New(prefix)
	}

	return fmt.Errorf("%s: %s", prefix, bodySummary)
}

func upstreamErrorHeaders(res *http.Response) string {
	if res == nil {
		return ""
	}

	var parts []string

	if reqID := sanitizeUpstreamHeaderValue(res.Header.Get("X-GitHub-Request-Id")); reqID != "" {
		parts = append(parts, "request_id="+reqID)
	}

	if isRateLimitedResponse(res) {
		if retryAfter := sanitizeUpstreamHeaderValue(res.Header.Get("Retry-After")); retryAfter != "" {
			parts = append(parts, "retry_after="+retryAfter)
		}

		if reset := sanitizeUpstreamHeaderValue(res.Header.Get("X-RateLimit-Reset")); reset != "" {
			parts = append(parts, "ratelimit_reset="+reset)
		}
	}

	return strings.Join(parts, ", ")
}

func isRateLimitedResponse(res *http.Response) bool {
	if res == nil {
		return false
	}

	if res.StatusCode == http.StatusTooManyRequests {
		return true
	}

	if res.StatusCode != http.StatusForbidden {
		return false
	}

	if sanitizeUpstreamErrorBody(res.Header.Get("X-RateLimit-Remaining")) == "0" {
		return true
	}

	return sanitizeUpstreamErrorBody(res.Header.Get("Retry-After")) != ""
}

func upstreamErrorReason(res *http.Response) string {
	if isRateLimitedResponse(res) {
		return upstreamReasonRateLimited
	}

	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return upstreamReasonAuth
	case res.StatusCode == http.StatusForbidden:
		return upstreamReasonForbidden
	case res.StatusCode == http.StatusNotFound:
		return upstreamReasonNotFound
	case res.StatusCode == http.StatusUnprocessableEntity:
		return upstreamReasonInvalid
	case res.StatusCode >= 500 && res.StatusCode < 600:
		return upstreamReasonServerError
	default:
		return upstreamReasonOther
	}
}

func sanitizeUpstreamHeaderValue(val string) string {
	cleaned := sanitizeUpstreamErrorBody(val)
	if len(cleaned) <= maxErrorHeaderBytes {
		return cleaned
	}

	cut := 0
	for i := range cleaned {
		if i > maxErrorHeaderBytes {
			break
		}

		cut = i
	}

	return strings.TrimSpace(cleaned[:cut] + " [truncated]")
}

func sanitizeUpstreamErrorBody(body string) string {
	body = strings.ToValidUTF8(body, "\uFFFD")

	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}

		return r
	}, body))
}

func (c *Client) resolveAPIURL(baseURL *url.URL, reference string) (*url.URL, error) {
	if baseURL == nil {
		return nil, errInvalidAPIURL
	}

	referenceURL, err := url.Parse(reference)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidAPIURL, err)
	}

	resolvedURL := baseURL.ResolveReference(referenceURL)
	if err = c.validateAPIURL(resolvedURL); err != nil {
		return nil, err
	}

	return resolvedURL, nil
}

// getNextPageURL parses the Link header to find the URL for the next page.
func getNextPageURL(linkHeader string, linkHeaderLimit int) (string, error) {
	if len(linkHeader) > linkHeaderLimit {
		return "", fmt.Errorf(
			"%w: maximum is %d bytes",
			errInstallationLinkHeaderLimit,
			linkHeaderLimit,
		)
	}

	if linkHeader == "" {
		return "", nil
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
			return urlPart, nil
		}
	}

	return "", nil
}

// Model the parts of an installations list response that we care about.
type (
	account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	}
	installation struct {
		Account             account           `json:"account"`
		ID                  int               `json:"id"`
		RepositorySelection string            `json:"repository_selection"`
		Permissions         map[string]string `json:"permissions"`
		SuspendedAt         *string           `json:"suspended_at"`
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
		return nil, fmt.Errorf("%w: %w", errUnableToBuildAccessTokenRevReq, err)
	}

	req.Header.Set("User-Agent", projectNameOrDefault())
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", token))

	res, err := doWithRetry(c.revocationClient, req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToRevokeAccessToken, err)
	}

	defer res.Body.Close()

	if !statusCode(res.StatusCode).Revoked() {
		observeUpstreamError(upstreamOpRevoke, upstreamErrorReason(res))

		return nil, fmt.Errorf(
			"%w: %w",
			errUnableToRevokeAccessToken,
			boundedUpstreamError(res),
		)
	}

	// Drain small response bodies (such as GitHub's 401 JSON body) so the HTTP
	// transport can reuse the underlying connection.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxErrorResponseBytes))

	return &logical.Response{}, nil
}
