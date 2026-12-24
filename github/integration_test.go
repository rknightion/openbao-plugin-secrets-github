//go:build integration

package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

const (
	// The number of requests to make to Vault during race testing.
	racynessRequests = 1000

	testInsIDShortTTL = 5018498
	testInsIDExpired  = 5018499
	testTokenShortTTL = "ghs_shortlived000000000000000000000001"
	testTokenExpired  = "ghs_expired000000000000000000000000002"
)

var (
	debug = os.Getenv("DEBUG") == "true"

	// Overridable Vault target.
	vaultAddr  = envStrOrDefault("VAULT_ADDR", "http://127.0.0.1:8200")
	vaultToken = envStrOrDefault("VAULT_TOKEN", "root")

	// Overridable GitHub App configuration.
	appID  = envIntOrDefault(keyAppID, testAppID1)
	prvKey = envStrOrDefault(keyPrvKey, testPrvKeyValid)

	baseURL        = envStrOrDefault(keyBaseURL, "")
	orgName        = envStrOrDefault(keyOrgName, testOrgName1)
	installationID = envIntOrDefault(keyInstallationID, testInsID1)

	// Whether or not we are stubbing the GitHub API for this integration test
	// run. False when the BASE_URL environment variable has been passed.
	githubAPIStubbed bool
)

// TestIntegration is an acceptance test that performs a series of happy path
// operations against a real deployment of Vault and (optionally) GitHub.
func TestIntegration(t *testing.T) {
	// NOTE: the subtests are run sequentially as they depend on state.
	t.Parallel()

	var (
		revokedMu     sync.Mutex
		revokedTokens []string
	)

	recordRevoked := func(authHeader string) {
		revokedMu.Lock()
		defer revokedMu.Unlock()

		revokedTokens = append(revokedTokens, authHeader)
	}

	hasRevokedToken := func(token string) bool {
		want := fmt.Sprintf("Bearer %s", token)

		revokedMu.Lock()
		defer revokedMu.Unlock()

		for _, got := range revokedTokens {
			if got == want {
				return true
			}
		}

		return false
	}

	if baseURL == "" {
		if !insecureHTTPAllowed() {
			t.Fatalf(
				"set %s=true for the OpenBao plugin and integration test to use the local HTTP stub",
				envAllowInsecureHTTP,
			)
		}

		// Take control of the upstream GitHub API by stubbing it.
		githubAPIStubbed = true

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				// Always ensure auth details are being passed to GitHub.
				authHeader := r.Header.Get("Authorization")
				if authHeader == "" {
					t.Errorf("missing Authorization header on %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusUnauthorized)

					return
				}

				// Handle revocation requests.
				if r.Method == http.MethodDelete && r.URL.Path == "/installation/token" {
					recordRevoked(authHeader)
					w.WriteHeader(http.StatusNoContent)

					return
				}

				// Handle org name --> installation ID lookups and installations listing.
				if r.URL.Path == "/app/installations" {
					w.Header().Set("Content-Type", "application/json")
					body, _ := json.Marshal([]map[string]any{
						{
							"id": installationID,
							"account": map[string]any{
								"login": orgName,
								"type":  "Organization",
							},
							"repository_selection": "selected",
							"permissions":          testPerms,
							"suspended_at":         nil,
						},
						{
							"id": testInsID2,
							"account": map[string]any{
								"login": testOrgName2,
								"type":  "User",
							},
							"repository_selection": "all",
							"permissions": map[string]string{
								"metadata": "read",
							},
							"suspended_at": "2024-01-02T03:04:05Z",
						},
					})
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(body)

					return
				}

				// Special installation IDs for lease expiry integration checks.
				if r.URL.Path == fmt.Sprintf("/app/installations/%d/access_tokens", testInsIDShortTTL) {
					resBody, _ := json.Marshal(map[string]any{
						"token":      testTokenShortTTL,
						"expires_at": time.Now().Add(2 * time.Second).UTC().Format(time.RFC3339),
					})
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write(resBody)

					return
				}

				if r.URL.Path == fmt.Sprintf("/app/installations/%d/access_tokens", testInsIDExpired) {
					resBody, _ := json.Marshal(map[string]any{
						"token":      testTokenExpired,
						"expires_at": time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
					})
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write(resBody)

					return
				}

				// Otherwise handle creation requests.

				// If there's body content then the request has been constrained
				// by repository IDs and permissions.
				var reqBody map[string]any
				if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
					t.Errorf("failed to decode request body: %v", err)
					w.WriteHeader(http.StatusBadRequest)

					return
				}

				_, reqHasPerms := reqBody[keyPerms]
				_, reqHasRepoIDs := reqBody[keyRepoIDs]
				_, reqHasRepos := reqBody[keyRepos]
				retPermsRepos := reqHasPerms && reqHasRepoIDs && reqHasRepos
				if retPermsRepos {
					// Ensure GitHub would have received the constraints sent.
					reqPerms := reqBody[keyPerms].(map[string]any)
					if len(reqPerms) != len(testPerms) {
						t.Errorf("unexpected perms length: got %d, want %d", len(reqPerms), len(testPerms))
					}

					reqRepoIDs := reqBody[keyRepoIDs].([]any)
					if len(reqRepoIDs) != 2 {
						t.Errorf("unexpected repository_ids length: got %d, want 2", len(reqRepoIDs))
					}

					reqRepos := reqBody[keyRepos].([]any)
					if len(reqRepos) != 2 {
						t.Errorf("unexpected repositories length: got %d, want 2", len(reqRepos))
					}
				}

				var resBody []byte
				if retPermsRepos {
					resBody, _ = json.Marshal(map[string]any{
						"token":       testToken,
						"expires_at":  testTokenExp,
						"permissions": testPerms,
						"repositories": []map[string]any{
							{"id": testRepoID1, "name": testRepo1},
							{"id": testRepoID2, "name": testRepo2},
						},
					})
				} else {
					resBody, _ = json.Marshal(map[string]any{
						"token":      testToken,
						"expires_at": testTokenExp,
					})
				}

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write(resBody)
			}),
		)
		defer ts.Close()
		baseURL = ts.URL
	}

	t.Run("WriteConfig", testWriteConfig)
	t.Run("ReadConfig", testReadConfig)
	t.Run("ListInstallations", testListInstallations)
	t.Run("WritePermissionSet", testWritePermissionSet)
	t.Run("ReadPermissionSet", testReadPermissionSet)
	t.Run("ListPermissionSets", testListPermissionSets)
	t.Run("CreateTokenByInstallationID", testCreateTokenByInstallationID)
	t.Run("CreateTokenByOrgName", testCreateTokenByOrgName)
	t.Run("CreatePermissionSetToken", testCreatePermissionSetToken)
	t.Run("RevokeTokens", func(t *testing.T) {
		testRevokeTokens(t)
		if githubAPIStubbed {
			assert.Assert(t, hasRevokedToken(testToken), "expected GitHub revocation call for minted token")
		}
	})
	t.Run("RenewLeaseRejected", testRenewLeaseRejected)
	t.Run("RevokeSingleLease", func(t *testing.T) {
		testRevokeSingleLease(t, hasRevokedToken)
	})
	t.Run("AutoExpireLeaseRevokesAtGitHub", func(t *testing.T) {
		if !githubAPIStubbed {
			if os.Getenv("CI") != "" {
				t.Fatal("CI integration run must use stubbed GitHub API")
			}

			t.SkipNow()
		}

		testAutoExpireLease(t, hasRevokedToken)
	})
	t.Run("ExpiredTokenRejectedNoDefaultLease", func(t *testing.T) {
		if !githubAPIStubbed {
			if os.Getenv("CI") != "" {
				t.Fatal("CI integration run must use stubbed GitHub API")
			}

			t.SkipNow()
		}

		testExpiredTokenRejected(t, hasRevokedToken)
	})
	t.Run("CreateTokenWithConstraints", testCreateTokenByInstallationIDWithConstraints)
	t.Run("MetricsBoundedCardinality", testMetricsBoundedCardinality)
	t.Run("WriteReadConfigPermissionSetCreateTokenWithRacyness", func(t *testing.T) {
		if !githubAPIStubbed || testing.Short() || debug {
			if os.Getenv("CI") != "" {
				t.Fatal("CI integration run must not skip racyness subtest")
			}
			// We do not want to smash the real GitHub API, nor do we want to
			// delay a deliberately short test run.
			t.SkipNow()
		}

		// Update the config and create tokens as quickly as possible.
		var (
			wg    sync.WaitGroup
			start = make(chan struct{})
			race  = func(testFunc func(t *testing.T)) {
				defer wg.Done()
				<-start
				for i := 0; i < racynessRequests; i++ {
					testFunc(t)
				}
			}
		)
		wg.Add(8)
		go race(testWriteConfig)
		go race(testReadConfig)
		go race(testWritePermissionSet)
		go race(testReadPermissionSet)
		go race(testListPermissionSets)
		go race(testCreateTokenByInstallationID)
		go race(testCreatePermissionSetToken)
		go race(testCreateTokenByInstallationIDWithConstraints)
		close(start)
		wg.Wait()
	})
	t.Run("DeletePermissionSet", func(t *testing.T) {
		// Delete permission set.
		res, err := vaultDo(
			t,
			http.MethodDelete,
			fmt.Sprintf("/v1/github/%s/test-set", pathPatternPermissionSet),
			nil,
		)
		assert.NilError(t, err)
		defer res.Body.Close()
		assert.Assert(t, statusCode(res.StatusCode).Successful())

		// Confirm deleted with a read.
		res, err = vaultDo(
			t,
			http.MethodGet,
			fmt.Sprintf("/v1/github/%s/test-set", pathPatternPermissionSet),
			nil,
		)
		assert.NilError(t, err)
		defer res.Body.Close()
		assert.Equal(t, res.StatusCode, http.StatusNotFound)

		var resBody map[string]any
		err = json.NewDecoder(res.Body).Decode(&resBody)
		assert.NilError(t, err)
	})
	t.Run("DeleteConfig", func(t *testing.T) {
		// Delete.
		res, err := vaultDo(
			t,
			http.MethodDelete,
			fmt.Sprintf("/v1/github/%s", pathPatternConfig),
			nil,
		)
		assert.NilError(t, err)
		defer res.Body.Close()
		assert.Assert(t, statusCode(res.StatusCode).Successful())

		// Confirm deleted with a read.
		res, err = vaultDo(
			t,
			http.MethodGet,
			fmt.Sprintf("/v1/github/%s", pathPatternConfig),
			nil,
		)
		assert.NilError(t, err)
		defer res.Body.Close()
		assert.Assert(t, statusCode(res.StatusCode).Successful())

		var resBody map[string]any
		err = json.NewDecoder(res.Body).Decode(&resBody)
		assert.NilError(t, err)
		assert.Assert(t, is.Contains(resBody, "data"))

		// Ensure default values post-delete.
		resData := resBody["data"].(map[string]any)
		assert.Equal(t, resData[keyAppID], 0.0)
		assert.Equal(t, resData[keyBaseURL], githubPublicAPI)
	})
}

func testWriteConfig(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternConfig),
		map[string]any{
			keyAppID:   appID,
			keyPrvKey:  prvKey,
			keyBaseURL: baseURL,
		},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())
}

func testReadConfig(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodGet,
		fmt.Sprintf("/v1/github/%s", pathPatternConfig),
		nil,
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)
	assert.Equal(t, resData[keyAppID], float64(appID))
	assert.Equal(t, resData[keyBaseURL], baseURL)
}

func testListInstallations(t *testing.T) {
	for _, endpoint := range []string{
		fmt.Sprintf("/v1/github/%s", pathPatternInstallations),
		fmt.Sprintf("/v1/github/%s?%s=false", pathPatternInstallations, keyDetailed),
	} {
		res, err := vaultDo(t, http.MethodGet, endpoint, nil)
		assert.NilError(t, err)
		defer res.Body.Close()
		assert.Assert(t, statusCode(res.StatusCode).Successful())

		var resBody map[string]any
		assert.NilError(t, json.NewDecoder(res.Body).Decode(&resBody))
		assert.Assert(t, is.Contains(resBody, "data"))

		resData := resBody["data"].(map[string]any)
		assert.Equal(t, resData[orgName], float64(installationID))
		if githubAPIStubbed {
			assert.DeepEqual(t, resData, map[string]any{
				orgName:      float64(installationID),
				testOrgName2: float64(testInsID2),
			})
		}
	}

	res, err := vaultDo(
		t,
		http.MethodGet,
		fmt.Sprintf("/v1/github/%s?%s=true", pathPatternInstallations, keyDetailed),
		nil,
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var detailedBody map[string]any
	assert.NilError(t, json.NewDecoder(res.Body).Decode(&detailedBody))
	assert.Assert(t, is.Contains(detailedBody, "data"))

	detailedData := detailedBody["data"].(map[string]any)
	if githubAPIStubbed {
		assert.DeepEqual(t, detailedData, map[string]any{
			orgName: map[string]any{
				"id":                   float64(installationID),
				"account_type":         "Organization",
				"repository_selection": "selected",
				"permissions": map[string]any{
					"deployments":   "read",
					"pull_requests": "write",
				},
				"suspended_at": nil,
			},
			testOrgName2: map[string]any{
				"id":                   float64(testInsID2),
				"account_type":         "User",
				"repository_selection": "all",
				"permissions": map[string]any{
					"metadata": "read",
				},
				"suspended_at": "2024-01-02T03:04:05Z",
			},
		})
	} else {
		entry, ok := detailedData[orgName].(map[string]any)
		assert.Assert(t, ok)
		assert.Equal(t, entry["id"], float64(installationID))
		assert.Assert(t, is.Contains(entry, "account_type"))
		assert.Assert(t, is.Contains(entry, "repository_selection"))
		assert.Assert(t, is.Contains(entry, "permissions"))
		assert.Assert(t, is.Contains(entry, "suspended_at"))
	}

	badRes, err := vaultDo(
		t,
		http.MethodGet,
		fmt.Sprintf("/v1/github/%s?unknown_field=true", pathPatternInstallations),
		nil,
	)
	assert.NilError(t, err)
	defer badRes.Body.Close()
	assert.Equal(t, badRes.StatusCode, http.StatusBadRequest)
}

func testWritePermissionSet(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s/test-set", pathPatternPermissionSet),
		map[string]any{
			keyInstallationID: installationID,
			keyOrgName:        orgName,
			keyRepos:          []string{testRepo1, testRepo2},
			keyRepoIDs:        []int{testRepoID1, testRepoID2},
			keyPerms:          testPerms,
		},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())
}

func testReadPermissionSet(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodGet,
		fmt.Sprintf("/v1/github/%s/test-set", pathPatternPermissionSet),
		nil,
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)

	repos := resData[keyRepos].([]any)
	assert.Equal(t, len(repos), 2)
	assert.Equal(t, repos[0], testRepo1)
	assert.Equal(t, repos[1], testRepo2)

	repoIds := resData[keyRepoIDs].([]any)
	assert.Equal(t, len(repoIds), 2)
	assert.Equal(t, repoIds[0], float64(testRepoID1))
	assert.Equal(t, repoIds[1], float64(testRepoID2))

	perms := resData[keyPerms].(map[string]any)
	assert.Equal(t, len(perms), 2)
	assert.Equal(t, perms["deployments"], testPerms["deployments"])
	assert.Equal(t, perms["pull_requests"], testPerms["pull_requests"])
}

func testListPermissionSets(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodGet,
		fmt.Sprintf("/v1/github/%s?list=true", pathPatternPermissionSets),
		nil,
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)

	keys := resData["keys"].([]any)
	assert.Equal(t, len(keys), 1)
	assert.Equal(t, keys[0], "test-set")
}

func testCreateTokenByInstallationID(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{
			keyInstallationID: installationID,
		},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)
	if githubAPIStubbed {
		assert.Equal(t, resData["token"], testToken)
		assert.Equal(t, resData["expires_at"], testTokenExp)
	} else {
		assert.Assert(t, resData["token"] != "")
		assert.Assert(t, resData["expires_at"] != "")
	}

	assertHashedTokenMatchesToken(t, resData)
}

func testCreateTokenByOrgName(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{
			keyOrgName: orgName,
		},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)
	if githubAPIStubbed {
		assert.Equal(t, resData["token"], testToken)
		assert.Equal(t, resData["expires_at"], testTokenExp)
	} else {
		assert.Assert(t, resData["token"] != "")
		assert.Assert(t, resData["expires_at"] != "")
	}

	assertHashedTokenMatchesToken(t, resData)
}

func testCreatePermissionSetToken(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s/test-set", pathPatternToken),
		nil,
	)
	assert.NilError(t, err)
	defer res.Body.Close()

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)

	assert.Assert(t, statusCode(res.StatusCode).Successful())
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)
	if githubAPIStubbed {
		assert.Equal(t, resData["token"], testToken)
		assert.Equal(t, resData["expires_at"], testTokenExp)
	} else {
		assert.Assert(t, resData["token"] != "")
		assert.Assert(t, resData["expires_at"] != "")
	}

	assertHashedTokenMatchesToken(t, resData)
}

func testRevokeTokens(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPut,
		fmt.Sprintf("/v1/sys/leases/revoke-prefix/github/%s", pathPatternToken),
		nil,
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())
}

func testCreateTokenByInstallationIDWithConstraints(t *testing.T) {
	if !githubAPIStubbed {
		if os.Getenv("CI") != "" {
			t.Fatal("CI integration run must use stubbed GitHub API")
		}
		// We cannot validate constraints when using the real GitHub API
		// during acceptance testing because we are not in control of the
		// repository IDs and scopes available to the GitHub App install.
		t.SkipNow()
	}

	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{
			keyInstallationID: testInsID1,
			keyRepos:          []string{testRepo1, testRepo2},
			keyRepoIDs:        []int{testRepoID1, testRepoID2},
			keyPerms:          testPerms,
		},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var resBody map[string]any
	err = json.NewDecoder(res.Body).Decode(&resBody)
	assert.NilError(t, err)
	assert.Assert(t, is.Contains(resBody, "data"))

	resData := resBody["data"].(map[string]any)
	if githubAPIStubbed {
		assert.Equal(t, resData["token"], testToken)
		assert.Equal(t, resData["expires_at"], testTokenExp)
	} else {
		assert.Assert(t, resData["token"] != "")
		assert.Assert(t, resData["expires_at"] != "")
	}

	assertHashedTokenMatchesToken(t, resData)
}

func testRenewLeaseRejected(t *testing.T) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{keyInstallationID: installationID},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var mintBody map[string]any
	assert.NilError(t, json.NewDecoder(res.Body).Decode(&mintBody))

	leaseID, ok := mintBody["lease_id"].(string)
	assert.Assert(t, ok && leaseID != "")
	assert.Equal(t, mintBody["renewable"], false)

	renewRes, err := vaultDo(
		t,
		http.MethodPut,
		"/v1/sys/leases/renew",
		map[string]any{"lease_id": leaseID},
	)
	assert.NilError(t, err)
	defer renewRes.Body.Close()
	assert.Equal(t, renewRes.StatusCode, http.StatusBadRequest)

	rawBody, err := io.ReadAll(renewRes.Body)
	assert.NilError(t, err)
	assert.Assert(t, strings.Contains(string(rawBody), "lease is not renewable"),
		"unexpected renew response: %s", string(rawBody))

	// Clean up the minted lease.
	revokeRes, err := vaultDo(
		t,
		http.MethodPut,
		"/v1/sys/leases/revoke",
		map[string]any{"lease_id": leaseID},
	)
	assert.NilError(t, err)
	defer revokeRes.Body.Close()
	assert.Assert(t, statusCode(revokeRes.StatusCode).Successful())
}

func testRevokeSingleLease(t *testing.T, hasRevokedToken func(string) bool) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{keyInstallationID: installationID},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var mintBody map[string]any
	assert.NilError(t, json.NewDecoder(res.Body).Decode(&mintBody))

	leaseID, ok := mintBody["lease_id"].(string)
	assert.Assert(t, ok && leaseID != "")

	leaseDuration, ok := mintBody["lease_duration"].(float64)
	assert.Assert(t, ok && leaseDuration > 0 && leaseDuration <= 3600,
		"unexpected lease_duration %v", mintBody["lease_duration"])

	revokeRes, err := vaultDo(
		t,
		http.MethodPut,
		"/v1/sys/leases/revoke",
		map[string]any{"lease_id": leaseID},
	)
	assert.NilError(t, err)
	defer revokeRes.Body.Close()
	assert.Assert(t, statusCode(revokeRes.StatusCode).Successful())

	if githubAPIStubbed {
		assert.Assert(t, hasRevokedToken(testToken), "expected single-lease revocation to call GitHub")
	}
}

func testAutoExpireLease(t *testing.T, hasRevokedToken func(string) bool) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{keyInstallationID: testInsIDShortTTL},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Successful())

	var mintBody map[string]any
	assert.NilError(t, json.NewDecoder(res.Body).Decode(&mintBody))

	leaseID, ok := mintBody["lease_id"].(string)
	assert.Assert(t, ok && leaseID != "")

	leaseDuration, ok := mintBody["lease_duration"].(float64)
	assert.Assert(t, ok && leaseDuration > 0 && leaseDuration <= 5,
		"expected short lease duration (1-5s), got %v", mintBody["lease_duration"])

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if hasRevokedToken(testTokenShortTTL) {
			return
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("timed out waiting for automatic lease expiration to revoke %s", leaseID)
}

func testExpiredTokenRejected(t *testing.T, hasRevokedToken func(string) bool) {
	res, err := vaultDo(
		t,
		http.MethodPost,
		fmt.Sprintf("/v1/github/%s", pathPatternToken),
		map[string]any{keyInstallationID: testInsIDExpired},
	)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Assert(t, statusCode(res.StatusCode).Unsuccessful(),
		"expected expired token mint to fail, got status %d", res.StatusCode)
	assert.Assert(t, hasRevokedToken(testTokenExpired),
		"expected best-effort GitHub revocation on expired token rejection")
}

func testMetricsBoundedCardinality(t *testing.T) {
	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodGet,
		vaultAddr+"/v1/github/"+pathPatternMetrics,
		nil,
	)
	assert.NilError(t, err)

	// /github/metrics is unauthenticated; intentionally omit X-Vault-Token.
	res, err := http.DefaultClient.Do(req)
	assert.NilError(t, err)
	defer res.Body.Close()
	assert.Equal(t, res.StatusCode, http.StatusOK)

	bodyBytes, err := io.ReadAll(res.Body)
	assert.NilError(t, err)

	body := string(bodyBytes)
	assert.Assert(t, strings.Contains(body, prefixMetrics+"_request_duration_seconds_count"))
	assert.Assert(t, strings.Contains(body, prefixMetrics+"_revocation_request_duration_seconds_count"))
	assert.Assert(t, !strings.Contains(body, strconv.Itoa(installationID)),
		"unauthenticated /metrics leaked raw installation_id %d", installationID)
	assert.Assert(t, !strings.Contains(body, fmt.Sprintf(`org_name=%q`, orgName)),
		"unauthenticated /metrics leaked raw org_name %q", orgName)
}

func assertHashedTokenMatchesToken(t *testing.T, resData map[string]any) {
	t.Helper()

	token, ok := resData["token"].(string)
	assert.Assert(t, ok, "response missing token string: %#v", resData)
	assert.Assert(t, token != "")

	hashedToken, ok := resData["hashed_token"].(string)
	assert.Assert(t, ok, "response missing hashed_token string: %#v", resData)
	assert.Assert(t, hashedToken != "")

	expectedHash, ok := hashedTokenFromValue(token)
	assert.Assert(t, ok)
	assert.Equal(t, hashedToken, expectedHash)
}

func vaultDo(
	t *testing.T, method, endpoint string, body map[string]any,
) (res *http.Response, err error) {
	t.Helper()

	var req *http.Request
	if body != nil {
		var b []byte
		if b, err = json.Marshal(body); err != nil {
			return nil, err
		}

		req, err = http.NewRequestWithContext(
			context.Background(),
			method,
			vaultAddr+endpoint,
			bytes.NewReader(b),
		)
		if err != nil {
			return nil, err
		}
	} else {
		req, err = http.NewRequestWithContext(context.Background(), method, vaultAddr+endpoint, nil)
		if err != nil {
			return nil, err
		}
	}
	req.Header.Set("X-Vault-Token", vaultToken)

	if debug {
		dump, _ := httputil.DumpRequest(req, true)
		fmt.Println(string(dump))

		defer func() {
			dump, _ := httputil.DumpResponse(res, true)
			fmt.Println(string(dump))
		}()
	}

	return http.DefaultClient.Do(req)
}

func envStrOrDefault(key, defaultValue string) string {
	if value := os.Getenv(strings.ToUpper(key)); value != "" {
		return value
	}
	return defaultValue
}

func envIntOrDefault(key string, defaultValue int) int {
	if value := os.Getenv(strings.ToUpper(key)); value != "" {
		if valueInt, err := strconv.Atoi(value); err == nil {
			return valueInt
		}
	}
	return defaultValue
}
