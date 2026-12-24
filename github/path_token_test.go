package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

func testBackendPathTokenWrite(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("FailedValidation", func(t *testing.T) {
		t.Parallel()
		testFieldValidation(t, op, pathPatternToken)
	})

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				body, _ := json.Marshal(map[string]any{
					"token":      testToken,
					"expires_at": testTokenExp,
				})
				w.WriteHeader(http.StatusCreated)
				w.Write(body)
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
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{testRepo1, testRepo2},
				keyRepoIDs:        []int{testRepoID1, testRepoID2},
				keyPerms:          testPerms,
			},
		})
		assert.NilError(t, err)

		assert.Assert(t, r != nil)
		assert.Equal(t, r.Data["expires_at"].(string), testTokenExp)
		assert.Equal(t, r.Data["token"].(string), testToken)
		assert.Equal(t, r.Data["hashed_token"].(string), testTokenHash)
	})

	t.Run("FailedClient", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternToken,
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(r))
	})

	t.Run("MissingInstallationID", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:  testAppID1,
				keyPrvKey: testPrvKeyValid,
			},
		})
		assert.NilError(t, err)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternToken,
			Data:      map[string]any{},
		})

		assert.NilError(t, err)
		assert.Assert(t, r != nil)
		assert.Assert(t, strings.Contains(
			r.Data["error"].(string),
			"installation_id or org_name is a required parameter",
		))
	})

	t.Run("EmptyConstraints", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name   string
			key    string
			value  any
			expErr string
		}{
			{
				name:   "RepositoriesEmptySlice",
				key:    keyRepos,
				value:  []any{},
				expErr: keyRepos + " cannot be empty",
			},
			{
				name:   "RepositoriesEmptyMap",
				key:    keyRepos,
				value:  map[string]any{},
				expErr: keyRepos + " cannot be empty",
			},
			{
				name:   "RepositoriesEmptyString",
				key:    keyRepos,
				value:  "",
				expErr: keyRepos + " cannot be empty",
			},
			{
				name:   "RepositoriesNil",
				key:    keyRepos,
				value:  nil,
				expErr: keyRepos + " cannot be empty",
			},
			{
				name:   "RepositoryIDsEmptySlice",
				key:    keyRepoIDs,
				value:  []any{},
				expErr: keyRepoIDs + " cannot be empty",
			},
			{
				name:   "RepositoryIDsEmptyMap",
				key:    keyRepoIDs,
				value:  map[string]any{},
				expErr: keyRepoIDs + " cannot be empty",
			},
			{
				name:   "RepositoryIDsEmptyString",
				key:    keyRepoIDs,
				value:  "",
				expErr: keyRepoIDs + " cannot be empty",
			},
			{
				name:   "RepositoryIDsNil",
				key:    keyRepoIDs,
				value:  nil,
				expErr: keyRepoIDs + " cannot be empty",
			},
			{
				name:   "PermissionsEmptySlice",
				key:    keyPerms,
				value:  []any{},
				expErr: keyPerms + " cannot be empty",
			},
			{
				name:   "PermissionsEmptyMap",
				key:    keyPerms,
				value:  map[string]any{},
				expErr: keyPerms + " cannot be empty",
			},
			{
				name:   "PermissionsEmptyString",
				key:    keyPerms,
				value:  "",
				expErr: "Field validation failed",
			},
			{
				name:   "PermissionsNil",
				key:    keyPerms,
				value:  nil,
				expErr: keyPerms + " cannot be empty",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				b, storage := testBackend(t)

				ts := httptest.NewTLSServer(http.HandlerFunc(
					func(_ http.ResponseWriter, _ *http.Request) {
						t.Error("empty constraints must not reach GitHub")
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
					Path:      pathPatternToken,
					Data: map[string]any{
						keyInstallationID: testInsID1,
						tc.key:            tc.value,
					},
				})

				assert.NilError(t, err)
				assert.Assert(t, r != nil)
				assert.Assert(t, r.IsError())
				assert.ErrorContains(t, r.Error(), tc.expErr)
			})
		}
	})

	t.Run("FailedOptionsParsing", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:  testAppID1,
				keyPrvKey: testPrvKeyValid,
			},
		})
		assert.NilError(t, err)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: "not an int",
				keyRepos:          "not a string slice",
				keyRepoIDs:        "not an int slice",
				keyPerms:          "not a map of string to string",
			},
		})

		assert.NilError(t, err)
		assert.Assert(t, r != nil)
		assert.Assert(t, strings.Contains(r.Data["error"].(string), "Field validation failed"))
	})

	t.Run("FailedCreate", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()
				w.WriteHeader(http.StatusUnprocessableEntity)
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
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: testInsID1,
			},
		})
		assert.ErrorContains(t, err, errUnableToCreateAccessToken.Error())
		assert.Assert(t, is.Nil(r))
	})
}

func TestBackend_PathTokenWriteRead(t *testing.T) {
	t.Parallel()
	testBackendPathTokenWrite(t, logical.ReadOperation)
}

func TestBackend_PathTokenWriteCreate(t *testing.T) {
	t.Parallel()
	testBackendPathTokenWrite(t, logical.CreateOperation)
}

func TestBackend_PathTokenWriteUpdate(t *testing.T) {
	t.Parallel()
	testBackendPathTokenWrite(t, logical.UpdateOperation)
}

// TestBackend_TokenPathsForwardToActive pins the forwarding of every minting
// operation: a standby that handled one itself would mint a GitHub token and
// then fail to register its lease in read-only storage.
func TestBackend_TokenPathsForwardToActive(t *testing.T) {
	t.Parallel()

	b, _ := testBackend(t)

	for name, path := range map[string]*framework.Path{
		"token":                 b.pathToken(),
		"token/<permissionset>": b.pathTokenPermissionSet(),
	} {
		for _, op := range []logical.Operation{
			logical.ReadOperation,
			logical.CreateOperation,
			logical.UpdateOperation,
		} {
			t.Run(name+"/"+string(op), func(t *testing.T) {
				t.Parallel()

				handler, ok := path.Operations[op]
				assert.Assert(t, ok)
				assert.Assert(t, handler.Properties().ForwardPerformanceStandby)
			})
		}
	}
}
