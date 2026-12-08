package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/assert"

	is "gotest.tools/assert/cmp"
)

const (
	testRepo1     = "vault-plugin-secrets-github"
	testRepo2     = "hashitalkaunz"
	testRepoID1   = 223704264
	testRepoID2   = 360447594
	testToken     = "ghs_1aRGyjpfMQ98l0rnji5dstEEg10rOY3lenzG"
	testTokenHash = "p/q8OhHzX3aiPGHBmqq6IfTS1bYVqOCj1ct2oSJekGg=" // echo -n testToken | openssl dgst -sha256 -binary | base64
)

var (
	testPath     = fmt.Sprintf("app/installations/%v/access_tokens", testInsID1)
	testTokenExp = time.Now().Add(time.Minute * 10).Format(time.RFC3339)
	testPerms    = map[string]string{
		"deployments":   "read",
		"pull_requests": "write",
	}
)

// Force errors in a round trip.
type doomedRoundTrip struct{ err error }

func (d *doomedRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, d.err
}

func TestNewClient(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		conf *Config
		err  error
		url  string
	}{
		{
			name: "Empty",
			err:  errClientConfigNil,
		},
		{
			name: "HappyPath",
			conf: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			url: fmt.Sprintf("%s/%s", testBaseURLValid, testPath),
		},
		{
			name: "InvalidPrvKey",
			conf: &Config{
				AppID:  testAppID1,
				PrvKey: "not a valid private key",
			},
			err: errors.New("private key"),
		},
		{
			name: "InvalidBaseURL",
			conf: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLInvalid,
			},
			err: errors.New("parse"),
		},
		{
			name: "UnparseableBaseURL",
			conf: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: "%zzzzz",
			},
			err: errors.New("parse"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c, err := NewClient(tc.conf)
			if tc.err != nil {
				assert.ErrorContains(t, err, tc.err.Error())
				assert.Assert(t, is.Nil(c))
			} else {
				assert.NilError(t, err)

				url, err := c.accessTokenURLForInstallationID(testInsID1)

				assert.NilError(t, err)
				assert.Assert(t, c != nil)
				assert.Equal(t, url.String(), tc.url)
			}
		})
	}
}

func TestClient_Token(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name                   string
		accessTokenURLTemplate string
		transport              http.RoundTripper
		tokReq                 *tokenRequest
		handler                http.HandlerFunc
		res                    *logical.Response
		ctx                    context.Context
		err                    error
	}{
		{
			name:   "HappyPath",
			ctx:    context.Background(),
			tokReq: &tokenRequest{InstallationID: testInsID1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				assert.Equal(t, r.Method, http.MethodPost)
				assert.Equal(t, r.URL.Path, fmt.Sprintf("/%s", testPath))
				assert.Assert(t, r.Header.Get("Authorization") != "")

				w.Header().Set("Content-Type", "application/json")
				body, _ := json.Marshal(map[string]any{
					"token":      testToken,
					"expires_at": testTokenExp,
				})
				w.WriteHeader(http.StatusCreated)
				w.Write(body)
			}),
			res: &logical.Response{
				Data: map[string]any{
					"hashed_token":    testTokenHash,
					"token":           testToken,
					"installation_id": testInsID1,
					"expires_at":      testTokenExp,
				},
			},
		},
		{
			name: "HappyPathWithTokenConstraints",
			ctx:  context.Background(),
			tokReq: &tokenRequest{
				InstallationID: testInsID1,
				tokenConstraints: tokenConstraints{
					Repositories:  []string{testRepo1, testRepo2},
					RepositoryIDs: []int{testRepoID1, testRepoID2},
					Permissions:   testPerms,
				},
			},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				assert.Equal(t, r.Method, http.MethodPost)
				assert.Equal(t, r.URL.Path, fmt.Sprintf("/%s", testPath))
				assert.Assert(t, r.Header.Get("Authorization") != "")

				var reqBody map[string]any
				assert.NilError(t, json.NewDecoder(r.Body).Decode(&reqBody))
				assert.Assert(t, is.Contains(reqBody, keyPerms))
				assert.Assert(t, is.Contains(reqBody, keyRepoIDs))
				assert.Assert(t, is.Contains(reqBody, keyRepos))

				w.Header().Set("Content-Type", "application/json")
				body, _ := json.Marshal(map[string]any{
					"token":           testToken,
					"installation_id": testInsID1,
					"expires_at":      testTokenExp,
					"permissions":     testPerms,
					"repositories": []map[string]any{
						{"id": testRepoID1, "name": testRepo1},
						{"id": testRepoID2, "name": testRepo2},
					},
				})
				w.WriteHeader(http.StatusCreated)
				w.Write(body)
			}),
			res: &logical.Response{
				Data: map[string]any{
					"hashed_token":    testTokenHash,
					"token":           testToken,
					"installation_id": testInsID1,
					"expires_at":      testTokenExp,
					"permissions":     testPerms,
					"repositories": []map[string]any{
						{"id": testRepoID1, "name": testRepo1},
						{"id": testRepoID2, "name": testRepo2},
					},
				},
			},
		},
		{
			name: "MissingTokenReq",
			ctx:  context.Background(),
			err:  errMissingTokenReq,
		},
		{
			name:      "FailedRoundTrip",
			ctx:       context.Background(),
			tokReq:    &tokenRequest{InstallationID: testInsID1},
			transport: &doomedRoundTrip{errors.New("failed RT")},
			err:       errors.New("failed RT"),
		},
		{
			name:                   "UnparseableAccessTokenURL",
			ctx:                    context.Background(),
			tokReq:                 &tokenRequest{InstallationID: testInsID1},
			accessTokenURLTemplate: "%zzzzz",
			err:                    errors.New("parse"),
		},
		{
			// All Token() requests should be part of an existing RPC against
			// the configured Vault path.
			name:   "NilContext",
			tokReq: &tokenRequest{InstallationID: testInsID1},
			err:    errUnableToBuildAccessTokenReq,
		},
		{
			name:   "EOFResponse",
			ctx:    context.Background(),
			tokReq: &tokenRequest{InstallationID: testInsID1},
			handler: http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
				t.Helper()
				// Simulate an empty response.
			}),
			err: errUnableToDecodeAccessTokenRes,
		},
		{
			name:   "ErrorInError",
			ctx:    context.Background(),
			tokReq: &tokenRequest{InstallationID: testInsID1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.Header().Set("Content-Length", "1")
				w.WriteHeader(http.StatusForbidden)
			}),
			err: errUnableToCreateAccessToken,
		},
		{
			name: "EmptyResponse",
			ctx:  context.Background(),
			tokReq: &tokenRequest{
				InstallationID: testInsID1,
			},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.WriteHeader(http.StatusOK)
			}),
			err: errUnableToDecodeAccessTokenRes,
		},
		{
			name:   "4xxResponse",
			ctx:    context.Background(),
			tokReq: &tokenRequest{InstallationID: testInsID1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				// 422 is the most likely GitHub Apps API 4xx response (when
				// presented with valid auth) and it occurs when the user has
				// requested token permissions or repositories the installation
				// does not have scope over.
				w.WriteHeader(http.StatusUnprocessableEntity)
			}),
			err: errUnableToCreateAccessToken,
		},
		{
			name:   "OrgNameExtraLookupHappyPath",
			ctx:    context.Background(),
			tokReq: &tokenRequest{OrgName: testOrgName1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				switch r.Method {
				case http.MethodGet:
					assert.Equal(t, r.URL.Path, "/app/installations")
					assert.Assert(t, r.Header.Get("Authorization") != "")

					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal([]map[string]any{
						{
							"id": testInsID1,
							"account": map[string]any{
								"login": testOrgName1,
							},
						},
					})
					w.WriteHeader(http.StatusOK)
					w.Write(body)

				case http.MethodPost:
					assert.Equal(t, r.URL.Path, fmt.Sprintf("/%s", testPath))
					assert.Assert(t, r.Header.Get("Authorization") != "")

					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal(map[string]any{
						"token":      testToken,
						"expires_at": testTokenExp,
					})
					w.WriteHeader(http.StatusCreated)
					w.Write(body)
				}
			}),
			res: &logical.Response{
				Data: map[string]any{
					"hashed_token":    testTokenHash,
					"token":           testToken,
					"installation_id": testInsID1,
					"expires_at":      testTokenExp,
				},
			},
		},
		{
			name:   "OrgNameLookupIsCaseInsensitive",
			ctx:    context.Background(),
			tokReq: &tokenRequest{OrgName: strings.ToLower(testOrgName1)},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				switch r.Method {
				case http.MethodGet:
					assert.Equal(t, r.URL.Path, "/app/installations")
					assert.Assert(t, r.Header.Get("Authorization") != "")

					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal([]map[string]any{
						{
							"id": testInsID1,
							"account": map[string]any{
								"login": strings.ToUpper(testOrgName1),
							},
						},
					})
					w.WriteHeader(http.StatusOK)
					w.Write(body)
				case http.MethodPost:
					assert.Equal(t, r.URL.Path, fmt.Sprintf("/%s", testPath))
					assert.Assert(t, r.Header.Get("Authorization") != "")

					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal(map[string]any{
						"token":      testToken,
						"expires_at": testTokenExp,
					})
					w.WriteHeader(http.StatusCreated)
					w.Write(body)
				}
			}),
			res: &logical.Response{
				Data: map[string]any{
					"hashed_token":    testTokenHash,
					"token":           testToken,
					"installation_id": testInsID1,
					"expires_at":      testTokenExp,
				},
			},
		},
		{
			name:   "OrgNameNotInstalled",
			ctx:    context.Background(),
			tokReq: &tokenRequest{OrgName: testOrgName1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				assert.Equal(t, r.Method, http.MethodGet)
				assert.Equal(t, r.URL.Path, "/app/installations")
				assert.Assert(t, r.Header.Get("Authorization") != "")

				w.Header().Set("Content-Type", "application/json")
				body, _ := json.Marshal([]map[string]any{
					{
						"id": testInsID1,
						"account": map[string]any{
							"login": testOrgName2,
						},
					},
				})
				w.WriteHeader(http.StatusOK)
				w.Write(body)
			}),
			err: errAppNotInstalled,
		},
		{
			name:   "OrgNameEmptyResponse",
			ctx:    context.Background(),
			tokReq: &tokenRequest{OrgName: testOrgName1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.WriteHeader(http.StatusOK)
			}),
			err: errUnableToDecodeInstallationsRes,
		},
		{
			name:   "OrgNameForbidden",
			ctx:    context.Background(),
			tokReq: &tokenRequest{OrgName: testOrgName1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.WriteHeader(http.StatusForbidden)
			}),
			err: errUnableToGetInstallations,
		},
		{
			name:   "OrgNameErrorInError",
			ctx:    context.Background(),
			tokReq: &tokenRequest{OrgName: testOrgName1},
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.Header().Set("Content-Length", "1")
				w.WriteHeader(http.StatusForbidden)
			}),
			err: errUnableToGetInstallations,
		},
		{
			name:      "OrgNameFailedRoundTrip",
			ctx:       context.Background(),
			tokReq:    &tokenRequest{OrgName: testOrgName1},
			transport: &doomedRoundTrip{errors.New("failed RT")},
			err:       errors.New("failed RT"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ts := httptest.NewServer(tc.handler)
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL,
			})
			assert.NilError(t, err)

			if tc.accessTokenURLTemplate != "" {
				client.accessTokenURLTemplate = tc.accessTokenURLTemplate
			}

			if tc.transport != nil {
				client.installationsClient.Transport = tc.transport
			}

			res, err := client.Token(tc.ctx, tc.tokReq)

			if tc.err != nil {
				assert.ErrorContains(t, err, tc.err.Error())
			} else {
				assert.NilError(t, err)
			}

			if tc.res != nil && tc.res.Data != nil {
				assert.Equal(t, res.Data["expires_at"], tc.res.Data["expires_at"])
				assert.Equal(t, res.Data["token"], tc.res.Data["token"])
				assert.Equal(t, res.Data["hashed_token"], tc.res.Data["hashed_token"])

				if _, ok := tc.res.Data["permissions"]; ok {
					testPerms := tc.res.Data["permissions"].(map[string]string)
					resPerms := res.Data["permissions"].(map[string]any)
					assert.Equal(t, len(resPerms), len(testPerms))
				}

				if _, ok := tc.res.Data["repositories"]; ok {
					testRepos := tc.res.Data["repositories"].([]map[string]any)
					resRepos := res.Data["repositories"].([]any)
					assert.Equal(t, len(resRepos), len(testRepos))
				}
			}
		})
	}
}

func TestClient_RevokeToken(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name                string
		token               string
		revocationTransport http.RoundTripper
		handler             http.HandlerFunc
		res                 *logical.Response
		ctx                 context.Context
		err                 error
	}{
		{
			name:  "HappyPath",
			token: testToken,
			ctx:   context.Background(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				assert.Equal(t, r.Method, http.MethodDelete)
				assert.Equal(t, r.URL.Path, "/installation/token")
				assert.Equal(t, r.Header.Get("Authorization"), fmt.Sprintf("Bearer %s", testToken))

				w.WriteHeader(http.StatusNoContent)
			}),
			res: &logical.Response{},
		},
		{
			// All RevokeToken() requests should be part of an existing RPC
			// against the configured Vault path.
			name:  "NilContext",
			token: testToken,
			err:   errUnableToBuildAccessTokenRevReq,
		},
		{
			name:  "ErrorInError",
			token: testToken,
			ctx:   context.Background(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.Header().Set("Content-Length", "1")
				w.WriteHeader(http.StatusForbidden)
			}),
			err: errUnableToRevokeAccessToken,
		},
		{
			name:  "401Response",
			token: testToken,
			ctx:   context.Background(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				// 401 is the most likely GitHub API 4xx response when trying to revoke and it
				// occurs when the token is already expired or revoked. We treat this as a success
				// in the case of a lease revocation.
				w.WriteHeader(http.StatusUnauthorized)
			}),
			res: &logical.Response{},
		},
		{
			name:  "403Response",
			token: testToken,
			ctx:   context.Background(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.WriteHeader(http.StatusForbidden)
			}),
			err: errUnableToRevokeAccessToken,
		},
		{
			name:                "FailedRoundTrip",
			token:               testToken,
			ctx:                 context.Background(),
			revocationTransport: &doomedRoundTrip{errors.New("failed RT")},
			err:                 errors.New("failed RT"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ts := httptest.NewServer(tc.handler)
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL,
			})
			assert.NilError(t, err)

			if tc.revocationTransport != nil {
				client.revocationClient.Transport = tc.revocationTransport
			}

			res, err := client.RevokeToken(tc.ctx, tc.token)

			if tc.err != nil {
				assert.ErrorContains(t, err, tc.err.Error())
			} else {
				assert.NilError(t, err)
			}

			assert.DeepEqual(t, res, tc.res)
		})
	}
}

func TestNewClient_WithProxy(t *testing.T) {
	proxyURL := "http://proxy.example.com:8080"
	t.Setenv("HTTP_PROXY", proxyURL)
	t.Setenv("HTTPS_PROXY", proxyURL)

	conf := &Config{
		AppID:   testAppID1,
		PrvKey:  testPrvKeyValid,
		BaseURL: testBaseURLValid,
	}

	client, err := NewClient(conf)
	assert.NilError(t, err)

	appTransport, ok := client.installationsClient.Transport.(*ghinstallation.AppsTransport)
	if !ok {
		t.Fatalf("Expected *ghinstallation.AppsTransport, got %T", client.installationsClient.Transport)
	}
	assert.Assert(t, appTransport != nil)

	httpClient, ok := appTransport.Client.(*http.Client)
	if !ok {
		t.Fatalf("Expected *http.Client, got %T", appTransport.Client)
	}

	transport, ok := httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Expected *http.Transport, got %T", httpClient.Transport)
	}

	req, err := http.NewRequest("GET", "http://example.com", nil)
	assert.NilError(t, err)

	proxy, err := transport.Proxy(req)
	assert.NilError(t, err)
	assert.Equal(t, proxy.String(), proxyURL)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type trackingReadCloser struct {
	io.Reader
	closed atomic.Bool
}

func (r *trackingReadCloser) Close() error {
	r.closed.Store(true)
	return nil
}

func TestNewClient_BaseURLPathPrefix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name             string
		baseURL          string
		wantInstallURL   string
		wantRevokeURL    string
		wantAccessTokURL string
	}{
		{
			name:             "PublicAPINoSlash",
			baseURL:          "https://api.github.com",
			wantInstallURL:   "https://api.github.com/app/installations",
			wantRevokeURL:    "https://api.github.com/installation/token",
			wantAccessTokURL: fmt.Sprintf("https://api.github.com/%s", testPath),
		},
		{
			name:             "PublicAPIWithSlash",
			baseURL:          "https://api.github.com/",
			wantInstallURL:   "https://api.github.com/app/installations",
			wantRevokeURL:    "https://api.github.com/installation/token",
			wantAccessTokURL: fmt.Sprintf("https://api.github.com/%s", testPath),
		},
		{
			name:             "GHESPathPrefixNoSlash",
			baseURL:          "https://ghe.example.com/api/v3",
			wantInstallURL:   "https://ghe.example.com/api/v3/app/installations",
			wantRevokeURL:    "https://ghe.example.com/api/v3/installation/token",
			wantAccessTokURL: fmt.Sprintf("https://ghe.example.com/api/v3/%s", testPath),
		},
		{
			name:             "GHESPathPrefixWithSlash",
			baseURL:          "https://ghe.example.com/api/v3/",
			wantInstallURL:   "https://ghe.example.com/api/v3/app/installations",
			wantRevokeURL:    "https://ghe.example.com/api/v3/installation/token",
			wantAccessTokURL: fmt.Sprintf("https://ghe.example.com/api/v3/%s", testPath),
		},
		{
			name:             "GHESMultiSegmentPrefixNoSlash",
			baseURL:          "https://ghe.example.com/github/api/v3",
			wantInstallURL:   "https://ghe.example.com/github/api/v3/app/installations",
			wantRevokeURL:    "https://ghe.example.com/github/api/v3/installation/token",
			wantAccessTokURL: fmt.Sprintf("https://ghe.example.com/github/api/v3/%s", testPath),
		},
		{
			name:             "GHESMultiSegmentPrefixWithSlash",
			baseURL:          "https://ghe.example.com/github/api/v3/",
			wantInstallURL:   "https://ghe.example.com/github/api/v3/app/installations",
			wantRevokeURL:    "https://ghe.example.com/github/api/v3/installation/token",
			wantAccessTokURL: fmt.Sprintf("https://ghe.example.com/github/api/v3/%s", testPath),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: tc.baseURL,
			})
			assert.NilError(t, err)
			assert.Equal(t, c.installationsURL.String(), tc.wantInstallURL)
			assert.Equal(t, c.revocationURL.String(), tc.wantRevokeURL)

			accessTokURL, err := c.accessTokenURLForInstallationID(testInsID1)
			assert.NilError(t, err)
			assert.Equal(t, accessTokURL.String(), tc.wantAccessTokURL)
		})
	}
}

func TestClient_BaseURLPathPrefix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		urlSuffix string
	}{
		{
			name:      "WithoutTrailingSlash",
			urlSuffix: "/api/v3",
		},
		{
			name:      "WithTrailingSlash",
			urlSuffix: "/api/v3/",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mu       sync.Mutex
				requests []string
			)

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.Method+" "+r.URL.Path)
				mu.Unlock()

				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/v3/app/installations":
					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal([]map[string]any{
						{
							"id": testInsID1,
							"account": map[string]any{
								"login": testOrgName1,
							},
						},
					})
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(body)
				case r.Method == http.MethodPost && r.URL.Path == "/api/v3/"+testPath:
					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal(map[string]any{
						"token":      testToken,
						"expires_at": testTokenExp,
					})
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write(body)
				case r.Method == http.MethodDelete && r.URL.Path == "/api/v3/installation/token":
					w.WriteHeader(http.StatusNoContent)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL + tc.urlSuffix,
			})
			assert.NilError(t, err)

			ctx := context.Background()

			listRes, err := client.ListInstallations(ctx)
			assert.NilError(t, err)
			assert.Equal(t, listRes.Data[testOrgName1], testInsID1)

			tokByIDRes, err := client.Token(ctx, &tokenRequest{InstallationID: testInsID1})
			assert.NilError(t, err)
			assert.Equal(t, tokByIDRes.Data["token"], testToken)

			tokByOrgRes, err := client.Token(ctx, &tokenRequest{OrgName: testOrgName1})
			assert.NilError(t, err)
			assert.Equal(t, tokByOrgRes.Data["token"], testToken)
			assert.Equal(t, tokByOrgRes.Data["installation_id"], testInsID1)

			_, err = client.RevokeToken(ctx, testToken)
			assert.NilError(t, err)

			mu.Lock()
			gotRequests := append([]string(nil), requests...)
			mu.Unlock()

			wantRequests := []string{
				"GET /api/v3/app/installations",
				"POST /api/v3/" + testPath,
				"GET /api/v3/app/installations",
				"POST /api/v3/" + testPath,
				"DELETE /api/v3/installation/token",
			}
			assert.DeepEqual(t, gotRequests, wantRequests)
		})
	}
}

func TestClient_Token_ExcludeRepositoryMetadata(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name                      string
		excludeRepositoryMetadata bool
		responsePayload           map[string]any
		assertRepos               func(t *testing.T, data map[string]any)
	}{
		{
			name:                      "FalsePreservesFullMetadata",
			excludeRepositoryMetadata: false,
			responsePayload: map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
				"repositories": []map[string]any{
					{"id": testRepoID1, "name": testRepo1},
					{"id": testRepoID2, "name": testRepo2},
				},
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()

				want := []any{
					map[string]any{"id": float64(testRepoID1), "name": testRepo1},
					map[string]any{"id": float64(testRepoID2), "name": testRepo2},
				}
				assert.DeepEqual(t, data["repositories"], want)
			},
		},
		{
			name:                      "TrueTrimsRepositoryObjectsToNames",
			excludeRepositoryMetadata: true,
			responsePayload: map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
				"repositories": []map[string]any{
					{"id": testRepoID1, "name": testRepo1},
					{"id": testRepoID2, "name": testRepo2},
				},
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()
				assert.DeepEqual(t, data["repositories"], []any{testRepo1, testRepo2})
			},
		},
		{
			name:                      "TrueHandlesNullRepositories",
			excludeRepositoryMetadata: true,
			responsePayload: map[string]any{
				"token":        testToken,
				"expires_at":   testTokenExp,
				"repositories": nil,
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()

				val, exists := data["repositories"]
				assert.Assert(t, exists)
				assert.Assert(t, is.Nil(val))
			},
		},
		{
			name:                      "TrueHandlesMissingRepositories",
			excludeRepositoryMetadata: true,
			responsePayload: map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()

				_, exists := data["repositories"]
				assert.Assert(t, !exists)
			},
		},
		{
			name:                      "TrueHandlesNonSliceRepositories",
			excludeRepositoryMetadata: true,
			responsePayload: map[string]any{
				"token":        testToken,
				"expires_at":   testTokenExp,
				"repositories": "unexpected",
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()
				assert.Equal(t, data["repositories"], "unexpected")
			},
		},
		{
			name:                      "TrueHandlesMalformedRepositoryEntries",
			excludeRepositoryMetadata: true,
			responsePayload: map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
				"repositories": []any{
					nil,
					"not-a-map",
					map[string]any{"id": testRepoID1},
					map[string]any{"id": testRepoID2, "name": testRepo2},
				},
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()
				assert.DeepEqual(t, data["repositories"], []any{testRepo2})
			},
		},
		{
			name:                      "TrueHandlesEmptyRepositoriesSlice",
			excludeRepositoryMetadata: true,
			responsePayload: map[string]any{
				"token":        testToken,
				"expires_at":   testTokenExp,
				"repositories": []any{},
			},
			assertRepos: func(t *testing.T, data map[string]any) {
				t.Helper()
				assert.DeepEqual(t, data["repositories"], []any{})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				body, _ := json.Marshal(tc.responsePayload)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write(body)
			}))
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:                     testAppID1,
				PrvKey:                    testPrvKeyValid,
				BaseURL:                   ts.URL,
				ExcludeRepositoryMetadata: tc.excludeRepositoryMetadata,
			})
			assert.NilError(t, err)

			res, err := client.Token(context.Background(), &tokenRequest{InstallationID: testInsID1})
			assert.NilError(t, err)
			assert.Equal(t, res.Data["token"], testToken)
			tc.assertRepos(t, res.Data)
		})
	}

	t.Run("ConfigUpdateRoundTrip", func(t *testing.T) {
		t.Parallel()

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			body, _ := json.Marshal(map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
				"repositories": []map[string]any{
					{"id": testRepoID1, "name": testRepo1},
					{"id": testRepoID2, "name": testRepo2},
				},
			})
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(body)
		}))
		defer ts.Close()

		cfg := NewConfig()
		changed, err := cfg.Update(&framework.FieldData{
			Raw: map[string]any{
				keyAppID:                     testAppID1,
				keyPrvKey:                    testPrvKeyValid,
				keyBaseURL:                   ts.URL,
				keyExcludeRepositoryMetadata: true,
			},
			Schema: (&backend{}).pathConfig().Fields,
		})
		assert.NilError(t, err)
		assert.Assert(t, changed)
		assert.Assert(t, cfg.ExcludeRepositoryMetadata)

		rawCfg, err := json.Marshal(cfg)
		assert.NilError(t, err)

		var roundTripped Config
		assert.NilError(t, json.Unmarshal(rawCfg, &roundTripped))
		assert.Assert(t, roundTripped.ExcludeRepositoryMetadata)

		client, err := NewClient(&roundTripped)
		assert.NilError(t, err)
		assert.Assert(t, client.ExcludeRepositoryMetadata)

		res, err := client.Token(context.Background(), &tokenRequest{InstallationID: testInsID1})
		assert.NilError(t, err)
		assert.DeepEqual(t, res.Data["repositories"], []any{testRepo1, testRepo2})
	})
}

func TestClient_FetchInstallations_Pagination(t *testing.T) {
	t.Parallel()

	t.Run("ListInstallationsMultiPageClosesBodyPerPage", func(t *testing.T) {
		t.Parallel()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)

		var (
			mu               sync.Mutex
			bodies           []*trackingReadCloser
			closedBeforeNext []bool
		)

		client.installationsClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()

			if len(bodies) > 0 {
				prev := bodies[len(bodies)-1]
				closedBeforeNext = append(closedBeforeNext, prev.closed.Load())
			}

			header := make(http.Header)
			var payload []map[string]any

			switch req.URL.Query().Get("page") {
			case "":
				header.Set("Link", fmt.Sprintf(`<%s/app/installations?page=2>; rel="next"`, testBaseURLValid))
				payload = []map[string]any{
					{"id": testInsID1, "account": map[string]any{"login": testOrgName1}},
				}
			case "2":
				header.Set("Link", fmt.Sprintf(`<%s/app/installations?page=3>; rel="next"`, testBaseURLValid))
				payload = []map[string]any{
					{"id": testInsID2, "account": map[string]any{"login": testOrgName2}},
				}
			case "3":
				payload = []map[string]any{
					{"id": 5018417, "account": map[string]any{"login": "test-3"}},
				}
			default:
				return nil, fmt.Errorf("unexpected page %q", req.URL.Query().Get("page"))
			}

			bodyBytes, marshalErr := json.Marshal(payload)
			if marshalErr != nil {
				return nil, marshalErr
			}

			rc := &trackingReadCloser{Reader: strings.NewReader(string(bodyBytes))}
			bodies = append(bodies, rc)

			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     header,
				Body:       rc,
				Request:    req,
			}, nil
		})

		res, err := client.ListInstallations(context.Background())
		assert.NilError(t, err)
		assert.DeepEqual(t, res.Data, map[string]any{
			testOrgName1: testInsID1,
			testOrgName2: testInsID2,
			"test-3":     5018417,
		})

		mu.Lock()
		defer mu.Unlock()

		assert.Equal(t, len(bodies), 3)
		assert.DeepEqual(t, closedBeforeNext, []bool{true, true})
		for _, b := range bodies {
			assert.Assert(t, b.closed.Load())
		}
	})

	t.Run("TokenOrgLookupMultiPageClosesBodyPerPage", func(t *testing.T) {
		t.Parallel()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)

		var (
			mu               sync.Mutex
			bodies           []*trackingReadCloser
			closedBeforeNext []bool
		)

		client.installationsClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()

			if len(bodies) > 0 {
				prev := bodies[len(bodies)-1]
				closedBeforeNext = append(closedBeforeNext, prev.closed.Load())
			}

			header := make(http.Header)

			if req.Method == http.MethodPost && req.URL.Path == fmt.Sprintf("/app/installations/%d/access_tokens", testInsID2) {
				bodyBytes, marshalErr := json.Marshal(map[string]any{
					"token":      testToken,
					"expires_at": testTokenExp,
				})
				if marshalErr != nil {
					return nil, marshalErr
				}

				rc := &trackingReadCloser{Reader: strings.NewReader(string(bodyBytes))}
				bodies = append(bodies, rc)

				return &http.Response{
					StatusCode: http.StatusCreated,
					Status:     "201 Created",
					Header:     header,
					Body:       rc,
					Request:    req,
				}, nil
			}

			var payload []map[string]any
			switch req.URL.Query().Get("page") {
			case "":
				header.Set("Link", fmt.Sprintf(`<%s/app/installations?page=2>; rel="next"`, testBaseURLValid))
				payload = []map[string]any{
					{"id": testInsID1, "account": map[string]any{"login": testOrgName1}},
				}
			case "2":
				payload = []map[string]any{
					{"id": testInsID2, "account": map[string]any{"login": testOrgName2}},
				}
			default:
				return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL.String())
			}

			bodyBytes, marshalErr := json.Marshal(payload)
			if marshalErr != nil {
				return nil, marshalErr
			}

			rc := &trackingReadCloser{Reader: strings.NewReader(string(bodyBytes))}
			bodies = append(bodies, rc)

			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     header,
				Body:       rc,
				Request:    req,
			}, nil
		})

		res, err := client.Token(context.Background(), &tokenRequest{OrgName: testOrgName2})
		assert.NilError(t, err)
		assert.Equal(t, res.Data["token"], testToken)
		assert.Equal(t, res.Data["installation_id"], testInsID2)

		mu.Lock()
		defer mu.Unlock()

		assert.Equal(t, len(bodies), 3)
		assert.DeepEqual(t, closedBeforeNext, []bool{true, true})
		for _, b := range bodies {
			assert.Assert(t, b.closed.Load())
		}
	})

	t.Run("MultiPageErrorClosesAllBodies", func(t *testing.T) {
		t.Parallel()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)

		var (
			mu                sync.Mutex
			bodies            []*trackingReadCloser
			closedBeforePage2 bool
		)

		client.installationsClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()

			header := make(http.Header)

			if req.URL.Query().Get("page") == "" {
				header.Set("Link", fmt.Sprintf(`<%s/app/installations?page=2>; rel="next"`, testBaseURLValid))
				bodyBytes, marshalErr := json.Marshal([]map[string]any{
					{"id": testInsID1, "account": map[string]any{"login": testOrgName1}},
				})
				if marshalErr != nil {
					return nil, marshalErr
				}

				rc := &trackingReadCloser{Reader: strings.NewReader(string(bodyBytes))}
				bodies = append(bodies, rc)

				return &http.Response{
					StatusCode: http.StatusOK,
					Status:     "200 OK",
					Header:     header,
					Body:       rc,
					Request:    req,
				}, nil
			}

			closedBeforePage2 = bodies[0].closed.Load()
			rc := &trackingReadCloser{Reader: strings.NewReader("server error")}
			bodies = append(bodies, rc)

			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Status:     "500 Internal Server Error",
				Header:     header,
				Body:       rc,
				Request:    req,
			}, nil
		})

		_, err = client.ListInstallations(context.Background())
		assert.ErrorContains(t, err, errUnableToGetInstallations.Error())

		mu.Lock()
		defer mu.Unlock()

		assert.Assert(t, closedBeforePage2)
		assert.Equal(t, len(bodies), 2)
		for _, b := range bodies {
			assert.Assert(t, b.closed.Load())
		}
	})

	t.Run("MultiPageHTTPServer", func(t *testing.T) {
		t.Parallel()

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/app/installations/%d/access_tokens", testInsID2) {
				w.Header().Set("Content-Type", "application/json")
				body, _ := json.Marshal(map[string]any{
					"token":      testToken,
					"expires_at": testTokenExp,
				})
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write(body)
				return
			}

			if r.Method == http.MethodGet && r.URL.Path == "/app/installations" {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Query().Get("page") == "2" {
					body, _ := json.Marshal([]map[string]any{
						{"id": testInsID2, "account": map[string]any{"login": testOrgName2}},
					})
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(body)
					return
				}

				w.Header().Set("Link", fmt.Sprintf(`<http://%s/app/installations?page=2>; rel="next"`, r.Host))
				body, _ := json.Marshal([]map[string]any{
					{"id": testInsID1, "account": map[string]any{"login": testOrgName1}},
				})
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(body)
				return
			}

			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: ts.URL,
		})
		assert.NilError(t, err)

		ctx := context.Background()

		listRes, err := client.ListInstallations(ctx)
		assert.NilError(t, err)
		assert.DeepEqual(t, listRes.Data, map[string]any{
			testOrgName1: testInsID1,
			testOrgName2: testInsID2,
		})

		tokRes, err := client.Token(ctx, &tokenRequest{OrgName: testOrgName2})
		assert.NilError(t, err)
		assert.Equal(t, tokRes.Data["token"], testToken)
		assert.Equal(t, tokRes.Data["installation_id"], testInsID2)
	})
}

func TestClient_CloseIdleConnections(t *testing.T) {
	t.Parallel()

	t.Run("NilClient", func(t *testing.T) {
		t.Parallel()

		var client *Client
		client.CloseIdleConnections()
	})

	t.Run("NilHTTPClients", func(t *testing.T) {
		t.Parallel()

		(&Client{}).CloseIdleConnections()
	})

	t.Run("ClosesCustomRoundTrippers", func(t *testing.T) {
		t.Parallel()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)

		installRT := &closeIdlerRoundTripper{}
		revokeRT := &closeIdlerRoundTripper{}
		client.installationsClient.Transport = installRT
		client.revocationClient.Transport = revokeRT

		client.CloseIdleConnections()

		assert.Equal(t, installRT.closed.Load(), int64(1))
		assert.Equal(t, revokeRT.closed.Load(), int64(1))
	})

	t.Run("ClosesRealUnderlyingTransports", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		ts := newConnTrackingServer(t)

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: ts.URL,
		})
		assert.NilError(t, err)

		_, err = client.Token(ctx, &tokenRequest{InstallationID: testInsID1})
		assert.NilError(t, err)

		_, err = client.RevokeToken(ctx, testToken)
		assert.NilError(t, err)

		ts.waitForIdle(t, 2)

		ts.mu.Lock()
		closedBefore := len(ts.closed)
		ts.mu.Unlock()
		assert.Equal(t, closedBefore, 0)

		client.CloseIdleConnections()

		ts.waitForClosed(t, 2)
	})
}

func TestClient_Token_LeaseLifecycle(t *testing.T) {
	t.Parallel()

	t.Run("ValidFutureExpirySetsBoundedLeaseAndInternalToken", func(t *testing.T) {
		t.Parallel()

		expiresAt := time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			body, _ := json.Marshal(map[string]any{
				"token":      testToken,
				"expires_at": expiresAt,
			})
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(body)
		}))
		defer ts.Close()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: ts.URL,
		})
		assert.NilError(t, err)

		res, err := client.Token(context.Background(), &tokenRequest{InstallationID: testInsID1})
		assert.NilError(t, err)
		assert.Assert(t, res != nil)
		assert.Assert(t, res.Secret != nil)
		assert.NilError(t, res.Secret.Validate())
		assert.Assert(t, res.Secret.TTL > 14*time.Minute && res.Secret.TTL <= 15*time.Minute)
		assert.Equal(t, res.Secret.MaxTTL, res.Secret.TTL)
		assert.Assert(t, !res.Secret.Renewable)
		assert.Equal(t, res.Secret.InternalData["secret_type"], backendSecretType)
		assert.Equal(t, res.Secret.InternalData["token"], testToken)
	})

	t.Run("SubSecondPositiveExpiryClampedToOneSecond", func(t *testing.T) {
		t.Parallel()

		expiresAt := time.Now().Add(400 * time.Millisecond).UTC().Format(time.RFC3339Nano)

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			body, _ := json.Marshal(map[string]any{
				"token":      testToken,
				"expires_at": expiresAt,
			})
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(body)
		}))
		defer ts.Close()

		client, err := NewClient(&Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: ts.URL,
		})
		assert.NilError(t, err)

		res, err := client.Token(context.Background(), &tokenRequest{InstallationID: testInsID1})
		assert.NilError(t, err)
		assert.Assert(t, res != nil)
		assert.Assert(t, res.Secret != nil)
		assert.NilError(t, res.Secret.Validate())
		assert.Equal(t, res.Secret.TTL, time.Second)
		assert.Equal(t, res.Secret.MaxTTL, time.Second)
		assert.Assert(t, !res.Secret.Renewable)
	})

	invalidCases := []struct {
		name           string
		payload        map[string]any
		wantErrSub     string
		wantRevokeCall bool
	}{
		{
			name: "PastExpiryRejectedAndRevoked",
			payload: map[string]any{
				"token":      testToken,
				"expires_at": time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
			},
			wantErrSub:     "expires_at",
			wantRevokeCall: true,
		},
		{
			name: "ZeroExpiryRejectedAndRevoked",
			payload: map[string]any{
				"token":      testToken,
				"expires_at": time.Now().UTC().Format(time.RFC3339),
			},
			wantErrSub:     "expires_at",
			wantRevokeCall: true,
		},
		{
			name: "MissingExpiryRejectedAndRevoked",
			payload: map[string]any{
				"token": testToken,
			},
			wantErrSub:     "expires_at",
			wantRevokeCall: true,
		},
		{
			name: "MalformedExpiryRejectedAndRevoked",
			payload: map[string]any{
				"token":      testToken,
				"expires_at": "not-a-timestamp",
			},
			wantErrSub:     "expires_at",
			wantRevokeCall: true,
		},
		{
			name: "NonStringExpiryRejectedAndRevoked",
			payload: map[string]any{
				"token":      testToken,
				"expires_at": 1234567890,
			},
			wantErrSub:     "expires_at",
			wantRevokeCall: true,
		},
		{
			name: "MissingTokenRejected",
			payload: map[string]any{
				"expires_at": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
			},
			wantErrSub:     errUnableToDecodeAccessTokenRes.Error(),
			wantRevokeCall: false,
		},
		{
			name: "EmptyTokenRejected",
			payload: map[string]any{
				"token":      "   ",
				"expires_at": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339),
			},
			wantErrSub:     errUnableToDecodeAccessTokenRes.Error(),
			wantRevokeCall: false,
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				revokeCalls atomic.Int32
				revokeAuth  atomic.Value
			)

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete && r.URL.Path == "/installation/token" {
					revokeCalls.Add(1)
					revokeAuth.Store(r.Header.Get("Authorization"))
					w.WriteHeader(http.StatusNoContent)

					return
				}

				w.Header().Set("Content-Type", "application/json")
				body, _ := json.Marshal(tc.payload)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write(body)
			}))
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL,
			})
			assert.NilError(t, err)

			res, err := client.Token(context.Background(), &tokenRequest{InstallationID: testInsID1})
			assert.Assert(t, is.Nil(res))
			assert.ErrorContains(t, err, tc.wantErrSub)

			if tc.wantRevokeCall {
				assert.Equal(t, revokeCalls.Load(), int32(1))
				assert.Equal(t, revokeAuth.Load(), fmt.Sprintf("Bearer %s", testToken))
			} else {
				assert.Equal(t, revokeCalls.Load(), int32(0))
			}
		})
	}
}

func TestClient_RevokeToken_RejectsEmptyToken(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "Empty", token: ""},
		{name: "Whitespace", token: "   "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var requests atomic.Int32

			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL,
			})
			assert.NilError(t, err)

			res, err := client.RevokeToken(context.Background(), tc.token)
			assert.Assert(t, is.Nil(res))
			assert.Assert(t, err != nil)
			assert.Equal(t, requests.Load(), int32(0))
		})
	}
}
