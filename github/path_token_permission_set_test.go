package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

type failKeyGetStorage struct {
	logical.Storage
	failKey string
	err     error
}

func (s *failKeyGetStorage) Get(ctx context.Context, key string) (*logical.StorageEntry, error) {
	if key == s.failKey {
		return nil, s.err
	}

	return s.Storage.Get(ctx, key)
}

func testBackendPathTokenPermissionSetWrite(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("FailedValidation", func(t *testing.T) {
		t.Parallel()
		testFieldValidation(t, op, fmt.Sprintf("%s/foo", pathPatternToken))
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
				_, err := w.Write(body)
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

		_, err = b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{testRepo1, testRepo2},
				keyRepoIDs:        []int{testRepoID1, testRepoID2},
				keyPerms:          testPerms,
			},
		})
		assert.NilError(t, err)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      fmt.Sprintf("%s/foo", pathPatternToken),
			Data:      map[string]any{},
		})
		assert.NilError(t, err)

		assert.Assert(t, r != nil)
		assert.Equal(t, r.Data["expires_at"].(string), testTokenExp)
		assert.Equal(t, r.Data["token"].(string), testToken)
		assert.Equal(t, r.Data["hashed_token"].(string), testTokenHash)
	})

	t.Run("MissingInstallationID", func(t *testing.T) {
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
				_, err := w.Write(body)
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
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyRepos:   []string{testRepo1, testRepo2},
				keyRepoIDs: []int{testRepoID1, testRepoID2},
				keyPerms:   testPerms,
			},
		})
		assert.NilError(t, err)

		assert.Assert(t, r != nil)
		assert.Assert(t, strings.Contains(
			r.Data["error"].(string),
			"installation_id or org_name is a required parameter",
		))
	})

	t.Run("FailedClient", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		_, err := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
			},
		})
		assert.NilError(t, err)

		failConfigStorage := &failKeyGetStorage{
			Storage: storage,
			failKey: pathPatternConfig,
			err:     errors.New("config get failed"),
		}

		r, err := b.HandleRequest(ctx, &logical.Request{
			Storage:   failConfigStorage,
			Operation: op,
			Path:      fmt.Sprintf("%s/foo", pathPatternToken),
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(r))
	})

	t.Run("MissingPermissionSet", func(t *testing.T) {
		t.Parallel()
		testPathTokenPermissionSetMissing(t, op)
	})

	t.Run("FailedPermissionSetStorage", func(t *testing.T) {
		t.Parallel()
		testPathTokenPermissionSetStorageError(t, op)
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

		_, err = b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
			},
		})
		assert.NilError(t, err)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      fmt.Sprintf("%s/foo", pathPatternToken),
		})
		assert.ErrorContains(t, err, errUnableToCreateAccessToken.Error())
		assert.Assert(t, is.Nil(r))
	})
}

func testPathTokenPermissionSetMissing(t *testing.T, op logical.Operation) {
	t.Helper()

	b, storage := testBackend(t)

	_, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: logical.CreateOperation,
		Path:      pathPatternConfig,
		Data: map[string]any{
			keyAppID:   testAppID1,
			keyPrvKey:  testPrvKeyValid,
			keyBaseURL: testBaseURLValid,
		},
	})
	assert.NilError(t, err)

	r, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: op,
		Path:      fmt.Sprintf("%s/nonexistent", pathPatternToken),
	})
	assert.NilError(t, err)
	assert.Assert(t, r != nil)
	assert.Assert(t, strings.Contains(
		r.Data["error"].(string),
		"permission set 'nonexistent' does not exist",
	))
}

func testPathTokenPermissionSetStorageError(t *testing.T, op logical.Operation) {
	t.Helper()

	b, storage := testBackend(t)

	_, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: logical.CreateOperation,
		Path:      pathPatternConfig,
		Data: map[string]any{
			keyAppID:   testAppID1,
			keyPrvKey:  testPrvKeyValid,
			keyBaseURL: testBaseURLValid,
		},
	})
	assert.NilError(t, err)

	// Prime the cached GitHub client so HandleRequest reaches getPermissionSet
	// before hitting the storage read failure.
	_, done, err := b.Client(context.Background(), storage)
	assert.NilError(t, err)
	done()

	_, failStorage := testBackend(t, failVerbRead)

	r, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   failStorage,
		Operation: op,
		Path:      fmt.Sprintf("%s/foo", pathPatternToken),
	})
	assert.ErrorContains(t, err, errUnableToGetPermissionSet.Error())
	assert.Assert(t, is.Nil(r))
}

func TestBackend_PathTokenPermissionSetRead(t *testing.T) {
	t.Parallel()

	t.Run("MissingPermissionSet", func(t *testing.T) {
		t.Parallel()
		testPathTokenPermissionSetMissing(t, logical.ReadOperation)
	})

	t.Run("FailedPermissionSetStorage", func(t *testing.T) {
		t.Parallel()
		testPathTokenPermissionSetStorageError(t, logical.ReadOperation)
	})
}

func TestBackend_PathTokenPermissionSetWriteCreate(t *testing.T) {
	t.Parallel()
	testBackendPathTokenPermissionSetWrite(t, logical.CreateOperation)
}

func TestBackend_PathTokenPermissionSetWriteUpdate(t *testing.T) {
	t.Parallel()
	testBackendPathTokenPermissionSetWrite(t, logical.UpdateOperation)
}
