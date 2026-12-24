package github

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

func TestBackend_PathConfigSchema(t *testing.T) {
	t.Parallel()

	t.Run("PrvKeySensitive", func(t *testing.T) {
		t.Parallel()

		b, _ := testBackend(t)

		p := b.pathConfig()
		assert.Assert(t, p != nil)

		field, ok := p.Fields[keyPrvKey]
		assert.Assert(t, ok)
		assert.Assert(t, field != nil)
		assert.Assert(t, field.DisplayAttrs != nil)
		assert.Assert(t, field.DisplayAttrs.Sensitive)
	})
}

func TestBackend_PathConfigRead(t *testing.T) {
	t.Parallel()

	t.Run("FieldValidation", func(t *testing.T) {
		t.Parallel()
		testFieldValidation(t, logical.ReadOperation, pathPatternConfig)
	})

	t.Run("Empty", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternConfig,
		})
		assert.NilError(t, err)
		assert.Assert(t, is.Contains(resp.Data, keyAppID))
		assert.Assert(t, is.Contains(resp.Data, keyBaseURL))
	})

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.NilError(t, storage.Put(context.Background(), entry))

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternConfig,
		})
		assert.NilError(t, err)

		assert.Assert(t, is.Contains(resp.Data, keyAppID))
		assert.Equal(t, testAppID1, resp.Data[keyAppID])
		assert.Assert(t, is.Contains(resp.Data, keyBaseURL))
		assert.DeepEqual(t, testBaseURLValid, resp.Data[keyBaseURL])
	})

	t.Run("FailedStorage", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternConfig,
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(resp))
	})
}

func testBackendPathConfigCreateUpdate(t *testing.T, op logical.Operation) {
	t.Helper()

	t.Run("FailedValidation", func(t *testing.T) {
		t.Parallel()
		testFieldValidation(t, op, pathPatternConfig)
	})

	t.Run("Empty", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: testBaseURLValid,
			},
		})
		assert.NilError(t, err)

		config, err := b.Config(context.Background(), storage)
		assert.NilError(t, err)
		assert.Assert(t, config != nil)
		assert.Equal(t, testAppID1, config.AppID)
		assert.DeepEqual(t, testBaseURLValid, config.BaseURL)
	})

	tcConfig := map[string]map[string]any{
		"Installation": {
			keyAppID:   testAppID2,
			keyPrvKey:  testPrvKeyValid,
			keyBaseURL: testBaseURLValid,
		},
		"Organization": {
			keyAppID:   testAppID2,
			keyPrvKey:  testPrvKeyValid,
			keyBaseURL: testBaseURLValid,
		},
	}

	for name, v := range tcConfig {
		t.Run("Exist"+name, func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t)

			entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
				AppID: testAppID1,
			})
			assert.NilError(t, err)
			assert.Assert(t, entry != nil)

			assert.NilError(t, storage.Put(context.Background(), entry))

			_, err = b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: op,
				Path:      pathPatternConfig,
				Data:      v,
			})
			assert.NilError(t, err)

			config, err := b.Config(context.Background(), storage)
			assert.NilError(t, err)
			assert.Assert(t, config != nil)
			assert.Equal(t, testAppID2, config.AppID)

			assert.DeepEqual(t, testBaseURLValid, config.BaseURL)
		})
	}

	t.Run("FailedStorageRetrieve", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternConfig,
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(resp))
	})

	for name, v := range tcConfig {
		t.Run("FailedStoragePersist"+name, func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t, failVerbPut)

			resp, err := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: op,
				Path:      pathPatternConfig,
				Data:      v,
			})
			assert.ErrorContains(t, err, errConfPersist.Error())
			assert.Assert(t, is.Nil(resp))
		})
	}

	t.Run("FailedValidation", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyPrvKey: "not a private key",
			},
		})
		assert.Error(t, err, errKeyNotPEMFormat.Error())
		assert.Assert(t, is.Nil(resp))
	})
}

func TestBackend_PathConfigCreate(t *testing.T) {
	t.Parallel()
	testBackendPathConfigCreateUpdate(t, logical.CreateOperation)
}

func TestBackend_PathConfigUpdate(t *testing.T) {
	t.Parallel()
	testBackendPathConfigCreateUpdate(t, logical.UpdateOperation)
}

func TestBackend_PathConfigRejectsUnsafeBaseURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		baseURL    string
		wantErrSub string
	}{
		{
			name:       "HTTP",
			baseURL:    "http://github.example.com/api/v3",
			wantErrSub: errBaseURLMustUseHTTPS.Error(),
		},
		{
			name:       "Hostless",
			baseURL:    "https:///api/v3",
			wantErrSub: errBaseURLMissingHost.Error(),
		},
		{
			name:       "Relative",
			baseURL:    "/api/v3",
			wantErrSub: errBaseURLMissingHost.Error(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t)

			resp, err := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      pathPatternConfig,
				Data: map[string]any{
					keyBaseURL: tc.baseURL,
				},
			})
			assert.ErrorContains(t, err, tc.wantErrSub)
			assert.Assert(t, is.Nil(resp))

			entry, err := storage.Get(context.Background(), pathPatternConfig)
			assert.NilError(t, err)
			assert.Assert(t, is.Nil(entry))
		})
	}
}

func TestBackend_PathConfigBaseURLRequiresPrvKey(t *testing.T) {
	t.Parallel()

	secondPrvKey := generateTestRSAPrvKey(t)

	cases := []struct {
		name       string
		initial    *Config
		op         logical.Operation
		data       map[string]any
		wantCode   int
		wantErrSub string
		wantStored *Config
	}{
		{
			name: "RejectDifferentBaseURLWithoutPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLOther,
				keyAppID:   testAppID2,
			},
			wantCode:   http.StatusBadRequest,
			wantErrSub: testErrBaseURLNeedsPrvKey.Error(),
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
		},
		{
			name: "RejectBaseURLChangeToDefaultWithoutPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLValid,
			},
			wantCode:   http.StatusBadRequest,
			wantErrSub: testErrBaseURLNeedsPrvKey.Error(),
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
		},
		{
			name: "RejectTrailingSlashBaseURLWithoutPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLValid + "/",
			},
			wantCode:   http.StatusBadRequest,
			wantErrSub: testErrBaseURLNeedsPrvKey.Error(),
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
		},
		{
			name: "RejectDifferentBaseURLWithEmptyPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLOther,
				keyPrvKey:  "",
			},
			wantCode:   http.StatusBadRequest,
			wantErrSub: errKeyNotPEMFormat.Error(),
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
		},
		{
			name: "RejectDifferentBaseURLWithInvalidPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLOther,
				keyPrvKey:  "not a private key",
			},
			wantCode:   http.StatusBadRequest,
			wantErrSub: errKeyNotPEMFormat.Error(),
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
		},
		{
			name: "RejectClearingBaseURLWithoutPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: "",
			},
			wantCode:   http.StatusBadRequest,
			wantErrSub: errUnableToParseBaseURL.Error(),
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
		},
		{
			name: "AllowSameBaseURLWithoutPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLValid,
				keyAppID:   testAppID2,
			},
			wantStored: &Config{
				AppID:   testAppID2,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
		},
		{
			name: "AllowPartialUpdateWithoutBaseURLOrPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyExcludeRepositoryMetadata: true,
			},
			wantStored: &Config{
				AppID:                     testAppID1,
				PrvKey:                    testPrvKeyValid,
				BaseURL:                   testBaseURLValid,
				ExcludeRepositoryMetadata: true,
			},
		},
		{
			name: "AllowDifferentBaseURLWithSamePrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLOther,
				keyPrvKey:  testPrvKeyValid,
			},
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
		},
		{
			name: "AllowDifferentBaseURLWithNewPrvKey",
			initial: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			op: logical.UpdateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLOther,
				keyPrvKey:  secondPrvKey,
			},
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  secondPrvKey,
				BaseURL: testBaseURLOther,
			},
		},
		{
			name:    "AllowCreateWithCustomBaseURLWithoutStoredPrvKey",
			initial: nil,
			op:      logical.CreateOperation,
			data: map[string]any{
				keyBaseURL: testBaseURLOther,
			},
			wantStored: &Config{
				BaseURL: testBaseURLOther,
			},
		},
		{
			name:    "AllowCreateWithCustomBaseURLAndPrvKey",
			initial: nil,
			op:      logical.CreateOperation,
			data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: testBaseURLOther,
			},
			wantStored: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t)

			if tc.initial != nil {
				entry, err := logical.StorageEntryJSON(pathPatternConfig, tc.initial)
				assert.NilError(t, err)
				assert.NilError(t, storage.Put(context.Background(), entry))
			}

			resp, err := b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: tc.op,
				Path:      pathPatternConfig,
				Data:      tc.data,
			})
			assert.Assert(t, is.Nil(resp))

			if tc.wantCode != 0 {
				assert.ErrorContains(t, err, tc.wantErrSub)

				var codedErr logical.HTTPCodedError
				assert.Assert(t, errors.As(err, &codedErr))
				assert.Equal(t, tc.wantCode, codedErr.Code())
			} else {
				assert.NilError(t, err)
			}

			stored, err := b.Config(context.Background(), storage)
			assert.NilError(t, err)
			assert.DeepEqual(t, tc.wantStored, stored)
		})
	}
}

func TestBackend_PathConfigDelete(t *testing.T) {
	t.Parallel()

	t.Run("FieldValidation", func(t *testing.T) {
		t.Parallel()
		testFieldValidation(t, logical.DeleteOperation, pathPatternConfig)
	})

	t.Run("Empty", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.DeleteOperation,
			Path:      pathPatternConfig,
		})
		assert.NilError(t, err)
		assert.Assert(t, is.Nil(resp))

		config, err := b.Config(context.Background(), storage)
		assert.NilError(t, err)
		assert.DeepEqual(t, config, NewConfig())
	})

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.NilError(t, storage.Put(context.Background(), entry))

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.DeleteOperation,
			Path:      pathPatternConfig,
		})
		assert.NilError(t, err)
		assert.Assert(t, is.Nil(resp))

		config, err := b.Config(context.Background(), storage)
		assert.NilError(t, err)
		assert.DeepEqual(t, config, NewConfig())
	})

	t.Run("FailedStorage", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbDelete)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.DeleteOperation,
			Path:      pathPatternConfig,
		})
		assert.ErrorContains(t, err, errConfDelete.Error())
		assert.Assert(t, is.Nil(resp))
	})
}
