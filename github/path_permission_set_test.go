package github

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

type blockingGetStorage struct {
	logical.Storage
	onGet func(key string)
}

func (s *blockingGetStorage) Get(ctx context.Context, path string) (*logical.StorageEntry, error) {
	entry, err := s.Storage.Get(ctx, path)
	if s.onGet != nil {
		s.onGet(path)
	}

	return entry, err
}

func testPermissionSetFieldValidation(t *testing.T, op logical.Operation) {
	t.Helper()

	b, storage := testBackend(t)

	resp, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: op,
		Path:      "permissionset/foo",
		Data: map[string]any{
			keyInstallationID: testInsID1,
			"nonexistent":     true,
		},
	})
	assert.Assert(t, is.Nil(resp))
	assert.ErrorContains(t, err, errUnknownField.Error())

	var codedErr logical.HTTPCodedError
	assert.Assert(t, errors.As(err, &codedErr))
	assert.Equal(t, codedErr.Code(), http.StatusBadRequest)

	ps, err := getPermissionSet(context.Background(), "foo", storage)
	assert.NilError(t, err)
	assert.Assert(t, is.Nil(ps))
}

func testBackendPermissionSet(t *testing.T) {
	t.Helper()

	t.Run("ValidateNameEmpty", func(t *testing.T) {
		t.Parallel()

		_, storage := testBackend(t)

		ps := &PermissionSet{}
		err := ps.save(context.Background(), storage)
		assert.Assert(t, errors.Is(err, errPermissionSetNameEmpty))
	})
	t.Run("ValidateTokenRequestEmpty", func(t *testing.T) {
		t.Parallel()

		_, storage := testBackend(t)

		ps := &PermissionSet{Name: "foo"}
		err := ps.save(context.Background(), storage)
		assert.Assert(t, errors.Is(err, errPermissionSetTokenRequestEmpty))
	})
	t.Run("FailSave", func(t *testing.T) {
		t.Parallel()

		_, storage := testBackend(t, failVerbPut)

		ps := &PermissionSet{Name: "foo", TokenRequest: new(tokenRequest)}
		err := ps.save(context.Background(), storage)
		assert.Assert(t, err != nil)
	})
	t.Run("ValidateGetPermissionSet", func(t *testing.T) {
		t.Parallel()

		_, storage := testBackend(t, failVerbRead)
		_, err := getPermissionSet(context.Background(), "foo", storage)
		assert.Assert(t, err != nil)
	})
}

func testBackendPathPermissionSetWrite(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("FieldValidation", func(t *testing.T) {
		t.Parallel()
		testPermissionSetFieldValidation(t, op)
	})

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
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
	})

	t.Run("OverwriteClearsOmittedConstraints", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name              string
			overwrite         map[string]any
			expInstallationID int
			expOrgName        string
			expRepos          []string
			expRepoIDs        []int
			expPerms          map[string]string
		}{
			{
				name: "OmitAllConstraints",
				overwrite: map[string]any{
					keyInstallationID: testInsID2,
				},
				expInstallationID: testInsID2,
			},
			{
				name: "KeepOnlyPermissions",
				overwrite: map[string]any{
					keyOrgName: testOrgName2,
					keyPerms:   map[string]string{"issues": "write"},
				},
				expOrgName: testOrgName2,
				expPerms:   map[string]string{"issues": "write"},
			},
			{
				name: "KeepOnlyRepositories",
				overwrite: map[string]any{
					keyInstallationID: testInsID1,
					keyRepos:          []string{testRepo2},
				},
				expInstallationID: testInsID1,
				expRepos:          []string{testRepo2},
			},
			{
				name: "KeepOnlyRepositoryIDs",
				overwrite: map[string]any{
					keyInstallationID: testInsID1,
					keyRepoIDs:        []int{testRepoID2},
				},
				expInstallationID: testInsID1,
				expRepoIDs:        []int{testRepoID2},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				b, storage := testBackend(t)

				_, err := b.HandleRequest(context.Background(), &logical.Request{
					Storage:   storage,
					Operation: logical.CreateOperation,
					Path:      "permissionset/foo",
					Data: map[string]any{
						keyInstallationID: testInsID1,
						keyOrgName:        testOrgName1,
						keyRepos:          []string{testRepo1, testRepo2},
						keyRepoIDs:        []int{testRepoID1, testRepoID2},
						keyPerms:          testPerms,
					},
				})
				assert.NilError(t, err)

				resp, err := b.HandleRequest(context.Background(), &logical.Request{
					Storage:   storage,
					Operation: op,
					Path:      "permissionset/foo",
					Data:      tc.overwrite,
				})
				assert.NilError(t, err)
				assert.Assert(t, is.Nil(resp))

				readResp, err := b.HandleRequest(context.Background(), &logical.Request{
					Storage:   storage,
					Operation: logical.ReadOperation,
					Path:      "permissionset/foo",
					Data:      map[string]any{},
				})
				assert.NilError(t, err)
				assert.Assert(t, readResp != nil)
				assert.Equal(t, readResp.Data[keyInstallationID].(int), tc.expInstallationID)
				assert.Equal(t, readResp.Data[keyOrgName].(string), tc.expOrgName)
				assert.DeepEqual(t, readResp.Data[keyRepos].([]string), tc.expRepos)
				assert.DeepEqual(t, readResp.Data[keyRepoIDs].([]int), tc.expRepoIDs)
				assert.DeepEqual(t, readResp.Data[keyPerms].(map[string]string), tc.expPerms)

				ps, err := getPermissionSet(context.Background(), "foo", storage)
				assert.NilError(t, err)
				assert.Assert(t, ps != nil)
				assert.Equal(t, ps.TokenRequest.InstallationID, tc.expInstallationID)
				assert.Equal(t, ps.TokenRequest.OrgName, tc.expOrgName)
				assert.DeepEqual(t, ps.TokenRequest.Repositories, tc.expRepos)
				assert.DeepEqual(t, ps.TokenRequest.RepositoryIDs, tc.expRepoIDs)
				assert.DeepEqual(t, ps.TokenRequest.Permissions, tc.expPerms)
			})
		}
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

				r, err := b.HandleRequest(context.Background(), &logical.Request{
					Storage:   storage,
					Operation: op,
					Path:      "permissionset/foo",
					Data: map[string]any{
						keyInstallationID: testInsID1,
						tc.key:            tc.value,
					},
				})

				assert.NilError(t, err)
				assert.Assert(t, r != nil)
				assert.Assert(t, r.IsError())
				assert.ErrorContains(t, r.Error(), tc.expErr)

				ps, err := getPermissionSet(context.Background(), "foo", storage)
				assert.NilError(t, err)
				assert.Assert(t, is.Nil(ps))
			})
		}

		t.Run("PreservesExisting", func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t)

			_, err := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      "permissionset/existing",
				Data: map[string]any{
					keyInstallationID: testInsID1,
					keyRepos:          []string{testRepo1},
					keyRepoIDs:        []int{testRepoID1},
					keyPerms:          testPerms,
				},
			})
			assert.NilError(t, err)

			r, err := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: op,
				Path:      "permissionset/existing",
				Data: map[string]any{
					keyInstallationID: testInsID1,
					keyPerms:          map[string]string{"issues": "write"},
					keyRepos:          []any{},
				},
			})

			assert.NilError(t, err)
			assert.Assert(t, r != nil)
			assert.Assert(t, r.IsError())
			assert.ErrorContains(t, r.Error(), keyRepos+" cannot be empty")

			ps, err := getPermissionSet(context.Background(), "existing", storage)
			assert.NilError(t, err)
			assert.Assert(t, ps != nil)
			assert.DeepEqual(t, ps.TokenRequest.Repositories, []string{testRepo1})
			assert.DeepEqual(t, ps.TokenRequest.RepositoryIDs, []int{testRepoID1})
			assert.DeepEqual(t, ps.TokenRequest.Permissions, testPerms)
		})
	})

	t.Run("CreateFail", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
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
		assert.Assert(t, is.Nil(resp))
		assert.Assert(t, err != nil)

		b, storage = testBackend(t, failVerbPut)

		resp, err = b.HandleRequest(context.Background(), &logical.Request{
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
		assert.Assert(t, is.Nil(resp))
		assert.Assert(t, err != nil)
	})
}

func testBackendPathPermissionSetDelete(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("FieldValidation", func(t *testing.T) {
		t.Parallel()
		testPermissionSetFieldValidation(t, op)
	})

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{testRepo1, testRepo2},
				keyRepoIDs:        []int{testRepoID1, testRepoID2},
				keyPerms:          testPerms,
			},
		})
		assert.NilError(t, err)

		_, err = b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/foo",
			Data:      map[string]any{},
		})
		assert.NilError(t, err)
	})

	t.Run("DeleteNonExistent", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/doensnt-exist",
			Data:      map[string]any{},
		})
		assert.NilError(t, err)
	})
	t.Run("DeleteFail", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/foo",
			Data:      map[string]any{},
		})
		assert.Assert(t, err != nil)

		b, storage = testBackend(t, failVerbDelete)

		_, err = b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/foo",
			Data:      map[string]any{},
		})
		assert.Assert(t, err != nil)
	})
}

func testBackendPathPermissionSetRead(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("FieldValidation", func(t *testing.T) {
		t.Parallel()
		testPermissionSetFieldValidation(t, op)
	})

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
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
			Path:      "permissionset/foo",
			Data:      map[string]any{},
		})
		assert.NilError(t, err)
		permData := r.Data[keyPerms].(map[string]string)
		installationIDData := r.Data[keyInstallationID].(int)
		repoIDData := r.Data[keyRepoIDs].([]int)
		repoData := r.Data[keyRepos].([]string)
		assert.DeepEqual(t, installationIDData, testInsID1)
		assert.DeepEqual(t, permData, testPerms)
		assert.DeepEqual(t, repoIDData, []int{testRepoID1, testRepoID2})
		assert.DeepEqual(t, repoData, []string{testRepo1, testRepo2})
	})

	t.Run("NonExistenceCheck", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/bar",
			Data:      map[string]any{},
		})
		assert.NilError(t, err)
		assert.Assert(t, r == nil)
	})

	t.Run("ReadFail", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionset/bar",
			Data:      map[string]any{},
		})
		assert.Assert(t, err != nil)
	})
}

func testBackendPathPermissionSetList(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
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
			Path:      "permissionsets/",
			Data:      map[string]any{},
		})
		assert.NilError(t, err)
		assert.Assert(t, r.Data != nil)
	})
	t.Run("ListFail", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbList)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{testRepo1, testRepo2},
				keyRepoIDs:        []int{testRepoID1, testRepoID2},
				keyPerms:          testPerms,
			},
		})
		assert.NilError(t, err)

		_, err = b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionsets/",
			Data:      map[string]any{},
		})
		assert.Assert(t, err != nil)
	})
	t.Run("FieldValidation", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      "permissionsets/",
			Data: map[string]any{
				"nonexistent": true,
			},
		})
		assert.Assert(t, is.Nil(resp))
		assert.ErrorContains(t, err, errUnknownField.Error())

		var codedErr logical.HTTPCodedError
		assert.Assert(t, errors.As(err, &codedErr))
		assert.Equal(t, codedErr.Code(), http.StatusBadRequest)
	})
	t.Run("Pagination", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name    string
			data    map[string]any
			expKeys []string
		}{
			{
				name:    "DefaultFullListNilData",
				data:    nil,
				expKeys: []string{"alpha", "bravo", "charlie", "delta"},
			},
			{
				name:    "DefaultFullListEmptyData",
				data:    map[string]any{},
				expKeys: []string{"alpha", "bravo", "charlie", "delta"},
			},
			{
				name:    "ZeroLimitReturnsAll",
				data:    map[string]any{"limit": 0},
				expKeys: []string{"alpha", "bravo", "charlie", "delta"},
			},
			{
				name:    "NegativeLimitReturnsAll",
				data:    map[string]any{"limit": -1},
				expKeys: []string{"alpha", "bravo", "charlie", "delta"},
			},
			{
				name:    "AfterOnly",
				data:    map[string]any{"after": "bravo"},
				expKeys: []string{"charlie", "delta"},
			},
			{
				name:    "AfterNonExistentKey",
				data:    map[string]any{"after": "b"},
				expKeys: []string{"bravo", "charlie", "delta"},
			},
			{
				name:    "AfterPastLastKey",
				data:    map[string]any{"after": "delta"},
				expKeys: nil,
			},
			{
				name:    "LimitOnly",
				data:    map[string]any{"limit": 2},
				expKeys: []string{"alpha", "bravo"},
			},
			{
				name:    "AfterAndLimit",
				data:    map[string]any{"after": "alpha", "limit": 2},
				expKeys: []string{"bravo", "charlie"},
			},
			{
				name:    "AfterAndLimitQueryString",
				data:    map[string]any{"after": "bravo", "limit": "1"},
				expKeys: []string{"charlie"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				b, storage := testBackend(t)

				for _, name := range []string{"delta", "alpha", "charlie", "bravo"} {
					_, err := b.HandleRequest(context.Background(), &logical.Request{
						Storage:   storage,
						Operation: logical.CreateOperation,
						Path:      "permissionset/" + name,
						Data: map[string]any{
							keyInstallationID: testInsID1,
							keyPerms:          testPerms,
						},
					})
					assert.NilError(t, err)
				}

				resp, err := b.HandleRequest(context.Background(), &logical.Request{
					Storage:   storage,
					Operation: op,
					Path:      "permissionsets/",
					Data:      tc.data,
				})
				assert.NilError(t, err)
				assert.Assert(t, resp != nil)
				assert.Equal(t, len(resp.Warnings), 0)

				var gotKeys []string
				if rawKeys, ok := resp.Data["keys"]; ok {
					var typed bool
					gotKeys, typed = rawKeys.([]string)
					assert.Assert(t, typed)
				}
				assert.DeepEqual(t, gotKeys, tc.expKeys)
			})
		}
	})
}

func TestBackend_PermissionSet(t *testing.T) {
	t.Parallel()
	testBackendPermissionSet(t)
}

func TestBackend_PathPermissionSetRead(t *testing.T) {
	t.Parallel()
	testBackendPathPermissionSetRead(t, logical.ReadOperation)
}

func TestBackend_PathPermissionSetDelete(t *testing.T) {
	t.Parallel()
	testBackendPathPermissionSetDelete(t, logical.DeleteOperation)
}

func TestBackend_PathPermissionSetWriteCreate(t *testing.T) {
	t.Parallel()
	testBackendPathPermissionSetWrite(t, logical.CreateOperation)
}

func TestBackend_PathPermissionSetWriteUpdate(t *testing.T) {
	t.Parallel()
	testBackendPathPermissionSetWrite(t, logical.UpdateOperation)
}

func TestBackend_PathPermissionSetList(t *testing.T) {
	t.Parallel()
	testBackendPathPermissionSetList(t, logical.ListOperation)
}

func TestBackend_PathPermissionSetConcurrentMutations(t *testing.T) {
	t.Parallel()

	t.Run("ConcurrentUpdatesSerialize", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{testRepo1},
				keyPerms:          map[string]string{"contents": "read"},
			},
		})
		assert.NilError(t, err)

		var getCalls atomic.Int32
		firstReadDone := make(chan struct{})
		releaseFirst := make(chan struct{})

		wrapped := &blockingGetStorage{
			Storage: storage,
			onGet: func(_ string) {
				if getCalls.Add(1) == 1 {
					close(firstReadDone)
					<-releaseFirst
				}
			},
		}

		firstErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   wrapped,
				Operation: logical.UpdateOperation,
				Path:      "permissionset/foo",
				Data: map[string]any{
					keyInstallationID: testInsID1,
					keyRepos:          []string{testRepo2},
				},
			})
			firstErrCh <- reqErr
		}()

		<-firstReadDone

		secondErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   wrapped,
				Operation: logical.UpdateOperation,
				Path:      "permissionset/foo",
				Data: map[string]any{
					keyInstallationID: testInsID1,
					keyPerms:          map[string]string{"issues": "write"},
				},
			})
			secondErrCh <- reqErr
		}()

		var secondErr error
		var secondFinishedEarly bool
		select {
		case secondErr = <-secondErrCh:
			secondFinishedEarly = true
		case <-time.After(100 * time.Millisecond):
		}

		close(releaseFirst)

		assert.NilError(t, <-firstErrCh)
		if !secondFinishedEarly {
			secondErr = <-secondErrCh
		}
		assert.NilError(t, secondErr)
		assert.Assert(t, !secondFinishedEarly)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      "permissionset/foo",
		})
		assert.NilError(t, err)
		assert.Assert(t, resp != nil)
		assert.DeepEqual(t, resp.Data[keyRepos].([]string), []string(nil))
		assert.DeepEqual(t, resp.Data[keyPerms].(map[string]string), map[string]string{"issues": "write"})
	})

	t.Run("ConcurrentUpdateAndDeleteSerialize", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      "permissionset/foo",
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{testRepo1},
				keyPerms:          map[string]string{"contents": "read"},
			},
		})
		assert.NilError(t, err)

		var getCalls atomic.Int32
		firstReadDone := make(chan struct{})
		releaseFirst := make(chan struct{})

		wrapped := &blockingGetStorage{
			Storage: storage,
			onGet: func(_ string) {
				if getCalls.Add(1) == 1 {
					close(firstReadDone)
					<-releaseFirst
				}
			},
		}

		updateErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   wrapped,
				Operation: logical.UpdateOperation,
				Path:      "permissionset/foo",
				Data: map[string]any{
					keyInstallationID: testInsID1,
					keyRepos:          []string{testRepo2},
				},
			})
			updateErrCh <- reqErr
		}()

		<-firstReadDone

		deleteErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   wrapped,
				Operation: logical.DeleteOperation,
				Path:      "permissionset/foo",
			})
			deleteErrCh <- reqErr
		}()

		var deleteErr error
		var deleteFinishedEarly bool
		select {
		case deleteErr = <-deleteErrCh:
			deleteFinishedEarly = true
		case <-time.After(100 * time.Millisecond):
		}

		close(releaseFirst)

		assert.NilError(t, <-updateErrCh)
		if !deleteFinishedEarly {
			deleteErr = <-deleteErrCh
		}
		assert.NilError(t, deleteErr)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      "permissionset/foo",
		})
		assert.NilError(t, err)
		assert.Assert(t, is.Nil(resp))
	})

	t.Run("ConcurrentCreateUpdateDelete", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		const workers = 8
		const iterations = 20

		errCh := make(chan error, workers*iterations)
		var wg sync.WaitGroup

		for worker := range workers {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()

				for iter := range iterations {
					var req *logical.Request
					switch (id + iter) % 4 {
					case 0:
						req = &logical.Request{
							Storage:   storage,
							Operation: logical.CreateOperation,
							Path:      "permissionset/foo",
							Data: map[string]any{
								keyInstallationID: testInsID1,
								keyRepos:          []string{testRepo1},
								keyPerms:          map[string]string{"contents": "read"},
							},
						}
					case 1:
						req = &logical.Request{
							Storage:   storage,
							Operation: logical.UpdateOperation,
							Path:      "permissionset/foo",
							Data: map[string]any{
								keyInstallationID: testInsID1,
								keyRepos:          []string{testRepo2},
							},
						}
					case 2:
						req = &logical.Request{
							Storage:   storage,
							Operation: logical.ReadOperation,
							Path:      "permissionset/foo",
						}
					default:
						req = &logical.Request{
							Storage:   storage,
							Operation: logical.DeleteOperation,
							Path:      "permissionset/foo",
						}
					}

					if _, err := b.HandleRequest(context.Background(), req); err != nil {
						errCh <- err
					}
				}
			}(worker)
		}

		wg.Wait()
		close(errCh)

		for err := range errCh {
			assert.NilError(t, err)
		}
	})
}
