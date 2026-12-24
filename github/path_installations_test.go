package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"
)

const installationsJSON = `
[
  {
    "id": 1,
    "account": {
      "login": "octocat",
      "id": 1,
      "node_id": "MDQ6VXNlcjE=",
      "avatar_url": "https://github.com/images/error/octocat_happy.gif",
      "gravatar_id": "",
      "url": "https://api.github.com/users/octocat",
      "html_url": "https://github.com/octocat",
      "followers_url": "https://api.github.com/users/octocat/followers",
      "following_url": "https://api.github.com/users/octocat/following{/other_user}",
      "gists_url": "https://api.github.com/users/octocat/gists{/gist_id}",
      "starred_url": "https://api.github.com/users/octocat/starred{/owner}{/repo}",
      "subscriptions_url": "https://api.github.com/users/octocat/subscriptions",
      "organizations_url": "https://api.github.com/users/octocat/orgs",
      "repos_url": "https://api.github.com/users/octocat/repos",
      "events_url": "https://api.github.com/users/octocat/events{/privacy}",
      "received_events_url": "https://api.github.com/users/octocat/received_events",
      "type": "User",
      "site_admin": false
    },
    "access_tokens_url": "https://api.github.com/app/installations/1/access_tokens",
    "repositories_url": "https://api.github.com/installation/repositories",
    "html_url": "https://github.com/organizations/github/settings/installations/1",
    "app_id": 1,
    "target_id": 1,
    "target_type": "Organization",
    "permissions": {
      "checks": "write",
      "metadata": "read",
      "contents": "read"
    },
    "events": [
      "push",
      "pull_request"
    ],
    "single_file_name": "config.yaml",
    "has_multiple_single_files": true,
    "single_file_paths": [
      "config.yml",
      ".github/issue_TEMPLATE.md"
    ],
    "repository_selection": "selected",
    "created_at": "2017-07-08T16:18:44-04:00",
    "updated_at": "2017-07-08T16:18:44-04:00",
    "app_slug": "github-actions",
    "suspended_at": null,
    "suspended_by": null
  }
]
`

func testBackendPathInstallations(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusOK)
				_, err := w.Write([]byte(installationsJSON))
				assert.Check(t, err)
			}),
		)
		defer ts.Close()

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, err)
		trustBackendTestServer(t, b, storage, ts)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
		})
		assert.NilError(t, err)

		assert.Assert(t, r != nil)
		assert.DeepEqual(t, r.Data, map[string]any{"octocat": 1})
	})

	t.Run("DetailedFalse", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		var requests atomic.Int32
		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				requests.Add(1)
				w.WriteHeader(http.StatusOK)
				_, err := w.Write([]byte(installationsJSON))
				assert.Check(t, err)
			}),
		)
		defer ts.Close()

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, err)
		trustBackendTestServer(t, b, storage, ts)

		for _, detailedVal := range []any{false, "false"} {
			r, err := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: op,
				Path:      pathPatternInstallations,
				Data:      map[string]any{keyDetailed: detailedVal},
			})
			assert.NilError(t, err)
			assert.Assert(t, r != nil)
			assert.DeepEqual(t, r.Data, map[string]any{"octocat": 1})
		}

		assert.Equal(t, requests.Load(), int32(2))
	})

	t.Run("DetailedTrue", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		const detailedInstallationsJSON = `[
  {
    "id": 1,
    "account": {
      "login": "octocat",
      "type": "User"
    },
    "repository_selection": "selected",
    "permissions": {
      "checks": "write",
      "metadata": "read",
      "contents": "read"
    },
    "suspended_at": null
  },
  {
    "id": 2,
    "account": {
      "login": "octocorp",
      "type": "Organization"
    },
    "repository_selection": "all",
    "permissions": null,
    "suspended_at": "2024-01-02T03:04:05Z"
  }
]`

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusOK)
				_, err := w.Write([]byte(detailedInstallationsJSON))
				assert.Check(t, err)
			}),
		)
		defer ts.Close()

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, err)
		trustBackendTestServer(t, b, storage, ts)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
			Data:      map[string]any{keyDetailed: "true"},
		})
		assert.NilError(t, err)
		assert.Assert(t, r != nil)
		assert.DeepEqual(t, r.Data, map[string]any{
			"octocat": map[string]any{
				"id":                   1,
				"account_type":         "User",
				"repository_selection": "selected",
				"permissions": map[string]string{
					"checks":   "write",
					"metadata": "read",
					"contents": "read",
				},
				"suspended_at": nil,
			},
			"octocorp": map[string]any{
				"id":                   2,
				"account_type":         "Organization",
				"repository_selection": "all",
				"permissions":          map[string]string{},
				"suspended_at":         "2024-01-02T03:04:05Z",
			},
		})

		rawJSON, err := json.Marshal(r.Data)
		assert.NilError(t, err)
		var decoded map[string]any
		assert.NilError(t, json.Unmarshal(rawJSON, &decoded))
		octocat := decoded["octocat"].(map[string]any)
		_, hasSuspendedAt := octocat["suspended_at"]
		assert.Assert(t, hasSuspendedAt)
		assert.Assert(t, octocat["suspended_at"] == nil)
	})

	t.Run("UnknownFieldRejected", func(t *testing.T) {
		t.Parallel()

		testFieldValidation(t, op, pathPatternInstallations)

		b, storage := testBackend(t)
		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
			Data: map[string]any{
				keyDetailed: true,
				"extra":     "bad",
			},
		})
		assert.ErrorContains(t, err, "unknown field: extra")

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
			Data: map[string]any{
				keyDetailed: "not-a-bool",
			},
		})
		assert.NilError(t, err)
		assert.Assert(t, resp != nil && resp.IsError())
		assert.ErrorContains(t, resp.Error(), "Field validation failed")
	})

	t.Run("FailedClient", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, r == nil)
	})

	t.Run("FailedInstallationsRequest", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.WriteHeader(http.StatusInternalServerError)
			}),
		)
		defer ts.Close()

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, err)
		trustBackendTestServer(t, b, storage, ts)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
		})
		assert.ErrorContains(t, err, "500 Internal Server Error")
		assert.Assert(t, r == nil)
	})

	t.Run("Pagination", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		firstPage := `[{
		    "id": 1,
		    "account": {
		    "login": "octocat",
		    "id": 1
		    }
		}]`

		secondPage := `[{
		    "id": 2,
		    "account": {
		    "login": "octodog",
		    "id": 2
		    }
		}]`

		var ts *httptest.Server
		ts = httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				linkHeader := `<` + ts.URL + `?page=2>; rel="next"`
				if r.URL.Query().Get("page") == "2" {
					linkHeader = ``
				}
				w.Header().Set("Link", linkHeader)

				switch r.URL.Query().Get("page") {
				case "2":
					w.WriteHeader(http.StatusOK)
					_, err := w.Write([]byte(secondPage))
					assert.Check(t, err)
				default:
					w.WriteHeader(http.StatusOK)
					_, err := w.Write([]byte(firstPage))
					assert.Check(t, err)
				}
			}),
		)
		defer ts.Close()

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, err)
		trustBackendTestServer(t, b, storage, ts)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternInstallations,
		})
		assert.NilError(t, err)

		// Ensure both pages were combined correctly.
		assert.Assert(t, r != nil)
		assert.Assert(t, len(r.Data) == 2)
		assert.Equal(t, r.Data["octocat"], 1)
		assert.Equal(t, r.Data["octodog"], 2)
	})
	t.Run("DetailedPagination", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		firstPage := `[{
		    "id": 1,
		    "account": {
		      "login": "octocat",
		      "type": "Organization"
		    },
		    "repository_selection": "selected",
		    "permissions": {"contents": "read"},
		    "suspended_at": null
		}]`

		secondPage := `[{
		    "id": 2,
		    "account": {
		      "login": "octodog",
		      "type": "User"
		    },
		    "repository_selection": "all",
		    "permissions": {"metadata": "read"},
		    "suspended_at": "2024-06-01T12:00:00Z"
		}]`

		var requestCount atomic.Int32
		var ts *httptest.Server
		ts = httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				t.Helper()
				requestCount.Add(1)

				linkHeader := `<` + ts.URL + `?page=2>; rel="next"`
				if r.URL.Query().Get("page") == "2" {
					linkHeader = ``
				}
				w.Header().Set("Link", linkHeader)

				switch r.URL.Query().Get("page") {
				case "2":
					w.WriteHeader(http.StatusOK)
					_, err := w.Write([]byte(secondPage))
					assert.Check(t, err)
				default:
					w.WriteHeader(http.StatusOK)
					_, err := w.Write([]byte(firstPage))
					assert.Check(t, err)
				}
			}),
		)
		defer ts.Close()

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, err)
		trustBackendTestServer(t, b, storage, ts)

		rDefault, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
		})
		assert.NilError(t, err)
		assert.DeepEqual(t, rDefault.Data, map[string]any{
			"octocat": 1,
			"octodog": 2,
		})
		defaultRequests := requestCount.Swap(0)

		rDetailed, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternInstallations,
			Data:      map[string]any{keyDetailed: true},
		})
		assert.NilError(t, err)
		assert.DeepEqual(t, rDetailed.Data, map[string]any{
			"octocat": map[string]any{
				"id":                   1,
				"account_type":         "Organization",
				"repository_selection": "selected",
				"permissions":          map[string]string{"contents": "read"},
				"suspended_at":         nil,
			},
			"octodog": map[string]any{
				"id":                   2,
				"account_type":         "User",
				"repository_selection": "all",
				"permissions":          map[string]string{"metadata": "read"},
				"suspended_at":         "2024-06-01T12:00:00Z",
			},
		})
		assert.Equal(t, requestCount.Load(), defaultRequests)
		assert.Equal(t, defaultRequests, int32(2))
	})
}

func TestBackend_PathInstallationsRead(t *testing.T) {
	t.Parallel()
	testBackendPathInstallations(t, logical.ReadOperation)
}
