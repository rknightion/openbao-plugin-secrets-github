package github

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/openbao/openbao/sdk/v2/plugin/pb"
	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

func assertUnwrappedCodedError(t *testing.T, err error, wantCode int) {
	t.Helper()

	var codedErr logical.HTTPCodedError
	assert.Assert(t, errors.As(err, &codedErr), "expected logical.HTTPCodedError, got %T: %v", err, err)
	assert.Equal(t, codedErr.Code(), wantCode)

	// Verify the error survives the OpenBao SDK plugin RPC translator, which
	// detects logical.HTTPCodedError via a direct type switch rather than errors.As.
	protoErr := pb.ErrToProtoErr(err)
	assert.Equal(t, protoErr.ErrType, pb.ErrTypeCodedError)
	assert.Equal(t, protoErr.ErrCode, int64(wantCode))
}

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

	cfgData := map[string]any{
		keyAppID:   testAppID2,
		keyPrvKey:  testPrvKeyValid,
		keyBaseURL: testBaseURLValid,
	}

	t.Run("Exist", func(t *testing.T) {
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
			Data:      cfgData,
		})
		assert.NilError(t, err)

		config, err := b.Config(context.Background(), storage)
		assert.NilError(t, err)
		assert.Assert(t, config != nil)
		assert.Equal(t, testAppID2, config.AppID)

		assert.DeepEqual(t, testBaseURLValid, config.BaseURL)
	})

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

	t.Run("FailedStoragePersist", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbPut)

		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: op,
			Path:      pathPatternConfig,
			Data:      cfgData,
		})
		assert.ErrorContains(t, err, errConfPersist.Error())
		assert.Assert(t, is.Nil(resp))
	})

	t.Run("InvalidPrivateKey", func(t *testing.T) {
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

func TestBackend_ConfigAndInputValidation(t *testing.T) {
	t.Parallel()

	t.Run("AppIDValidation", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name       string
			initial    *Config
			op         logical.Operation
			data       map[string]any
			wantErr    bool
			wantStored *Config
		}{
			{
				name:    "ZeroOnCreate",
				initial: nil,
				op:      logical.CreateOperation,
				data: map[string]any{
					keyAppID:  0,
					keyPrvKey: testPrvKeyValid,
				},
				wantErr:    true,
				wantStored: NewConfig(),
			},
			{
				name:    "NegativeOnCreate",
				initial: nil,
				op:      logical.CreateOperation,
				data: map[string]any{
					keyAppID:  -5,
					keyPrvKey: testPrvKeyValid,
				},
				wantErr:    true,
				wantStored: NewConfig(),
			},
			{
				name: "ZeroOnUpdatePreservesStored",
				initial: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
				op: logical.UpdateOperation,
				data: map[string]any{
					keyAppID: 0,
				},
				wantErr: true,
				wantStored: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
			},
			{
				name: "NegativeOnUpdatePreservesStored",
				initial: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
				op: logical.UpdateOperation,
				data: map[string]any{
					keyAppID: -5,
				},
				wantErr: true,
				wantStored: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
			},
			{
				name: "PartialUpdateOmittingAppIDStillWorks",
				initial: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
				op: logical.UpdateOperation,
				data: map[string]any{
					keyExcludeRepositoryMetadata: true,
				},
				wantErr: false,
				wantStored: &Config{
					AppID:                     testAppID1,
					PrvKey:                    testPrvKeyValid,
					BaseURL:                   testBaseURLValid,
					ExcludeRepositoryMetadata: true,
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				b, storage := testBackend(t)

				if tc.initial != nil {
					entry, err := logical.StorageEntryJSON(pathPatternConfig, tc.initial)
					assert.NilError(t, err)
					assert.NilError(t, storage.Put(ctx, entry))
				}

				resp, err := b.HandleRequest(ctx, &logical.Request{
					Storage:   storage,
					Operation: tc.op,
					Path:      pathPatternConfig,
					Data:      tc.data,
				})
				assert.Assert(t, is.Nil(resp))

				if tc.wantErr {
					assert.Assert(t, err != nil)
					assert.ErrorContains(t, err, keyAppID)
					assertUnwrappedCodedError(t, err, http.StatusBadRequest)
				} else {
					assert.NilError(t, err)
				}

				stored, err := b.Config(ctx, storage)
				assert.NilError(t, err)
				assert.DeepEqual(t, stored, tc.wantStored)
			})
		}
	})

	t.Run("BaseURLUserInfo", func(t *testing.T) {
		t.Parallel()

		const (
			testURLUser = "example-user"
			testURLPass = "example-pass"
		)

		urlWithUserPass := fmt.Sprintf("https://%s:%s@github.example.com/api/v3", testURLUser, testURLPass)
		malformedWithUserPass := fmt.Sprintf("https://%s:%s@github.example.com:badport/api/v3", testURLUser, testURLPass)

		cases := []struct {
			name       string
			initial    *Config
			op         logical.Operation
			rawURL     string
			secrets    []string
			wantStored *Config
		}{
			{
				name:       "UserAndPasswordOnCreate",
				initial:    nil,
				op:         logical.CreateOperation,
				rawURL:     urlWithUserPass,
				secrets:    []string{testURLUser, testURLPass},
				wantStored: NewConfig(),
			},
			{
				name: "UserAndPasswordOnUpdatePreservesStored",
				initial: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
				op:      logical.UpdateOperation,
				rawURL:  urlWithUserPass,
				secrets: []string{testURLUser, testURLPass},
				wantStored: &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				},
			},
			{
				name:       "UserOnlyOnCreate",
				initial:    nil,
				op:         logical.CreateOperation,
				rawURL:     "https://example-user@github.example.com/api/v3",
				secrets:    []string{testURLUser},
				wantStored: NewConfig(),
			},
			{
				name:       "MalformedURLWithUserInfoDoesNotLeakCredentials",
				initial:    nil,
				op:         logical.CreateOperation,
				rawURL:     malformedWithUserPass,
				secrets:    []string{testURLUser, testURLPass},
				wantStored: NewConfig(),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				b, storage := testBackend(t)

				if tc.initial != nil {
					entry, err := logical.StorageEntryJSON(pathPatternConfig, tc.initial)
					assert.NilError(t, err)
					assert.NilError(t, storage.Put(ctx, entry))
				}

				data := map[string]any{
					keyBaseURL: tc.rawURL,
				}
				if tc.initial != nil {
					data[keyPrvKey] = testPrvKeyValid
				}

				resp, err := b.HandleRequest(ctx, &logical.Request{
					Storage:   storage,
					Operation: tc.op,
					Path:      pathPatternConfig,
					Data:      data,
				})
				assert.Assert(t, is.Nil(resp))
				assert.Assert(t, err != nil)
				assertUnwrappedCodedError(t, err, http.StatusBadRequest)

				for _, secret := range tc.secrets {
					assert.Assert(t, !strings.Contains(err.Error(), secret), "error leaked credential %q: %v", secret, err)
				}

				stored, err := b.Config(ctx, storage)
				assert.NilError(t, err)
				assert.DeepEqual(t, stored, tc.wantStored)
			})
		}
	})

	t.Run("UnconfiguredMountReturns400", func(t *testing.T) {
		t.Parallel()

		configStates := []struct {
			name        string
			stored      *Config
			wantMissing []string
			wantPresent []string
		}{
			{
				name:        "NothingConfigured",
				stored:      nil,
				wantMissing: []string{keyAppID, keyPrvKey},
			},
			{
				name: "OnlyBaseURLConfigured",
				stored: &Config{
					BaseURL: testBaseURLOther,
				},
				wantMissing: []string{keyAppID, keyPrvKey},
			},
			{
				name: "OnlyAppIDConfigured",
				stored: &Config{
					AppID: testAppID1,
				},
				wantMissing: []string{keyPrvKey},
				wantPresent: []string{keyAppID},
			},
			{
				name: "OnlyPrvKeyConfigured",
				stored: &Config{
					PrvKey: testPrvKeyValid,
				},
				wantMissing: []string{keyAppID},
				wantPresent: []string{keyPrvKey},
			},
		}

		endpoints := []struct {
			name string
			op   logical.Operation
			path string
			data map[string]any
		}{
			{
				name: "Token",
				op:   logical.CreateOperation,
				path: pathPatternToken,
				data: map[string]any{keyInstallationID: testInsID1},
			},
			{
				name: "TokenPermissionSet",
				op:   logical.ReadOperation,
				path: fmt.Sprintf("%s/existing", pathPatternToken),
			},
			{
				name: "Installations",
				op:   logical.ReadOperation,
				path: pathPatternInstallations,
			},
		}

		for _, cfgState := range configStates {
			for _, ep := range endpoints {
				t.Run(cfgState.name+"/"+ep.name, func(t *testing.T) {
					t.Parallel()

					ctx := context.Background()
					b, storage := testBackend(t)

					ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						t.Error("unconfigured mount must not contact GitHub")
						w.WriteHeader(http.StatusInternalServerError)
					}))
					defer ts.Close()

					if cfgState.stored != nil {
						cfg := *cfgState.stored
						if cfg.BaseURL == "" {
							cfg.BaseURL = ts.URL
						}

						entry, err := logical.StorageEntryJSON(pathPatternConfig, &cfg)
						assert.NilError(t, err)
						assert.NilError(t, storage.Put(ctx, entry))
					}

					_, err := b.HandleRequest(ctx, &logical.Request{
						Storage:   storage,
						Operation: logical.CreateOperation,
						Path:      "permissionset/existing",
						Data:      map[string]any{keyInstallationID: testInsID1},
					})
					assert.NilError(t, err)

					resp, err := b.HandleRequest(ctx, &logical.Request{
						Storage:   storage,
						Operation: ep.op,
						Path:      ep.path,
						Data:      ep.data,
					})
					assert.Assert(t, is.Nil(resp))
					assert.Assert(t, err != nil)
					assertUnwrappedCodedError(t, err, http.StatusBadRequest)

					msg := err.Error()
					assert.Assert(t, strings.HasPrefix(msg, errClientCreate.Error()), "got: %s", msg)
					assert.Assert(t, strings.Contains(msg, "github/config"), "got: %s", msg)
					assert.Assert(t, strings.Contains(msg, "not configured"), "got: %s", msg)

					for _, field := range cfgState.wantMissing {
						assert.Assert(t, strings.Contains(msg, field), "expected missing field %q in %q", field, msg)
					}

					for _, field := range cfgState.wantPresent {
						assert.Assert(t, !strings.Contains(msg, field), "unexpected configured field %q in %q", field, msg)
					}
				})
			}
		}
	})

	t.Run("InputValidationBeforeClientOnUnconfiguredMount", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name   string
			op     logical.Operation
			path   string
			data   map[string]any
			expErr string
		}{
			{
				name:   "TokenMissingTarget",
				op:     logical.CreateOperation,
				path:   pathPatternToken,
				data:   map[string]any{},
				expErr: "installation_id or org_name is a required parameter",
			},
			{
				name: "TokenEmptyRepositories",
				op:   logical.CreateOperation,
				path: pathPatternToken,
				data: map[string]any{
					keyInstallationID: testInsID1,
					keyRepos:          []any{},
				},
				expErr: keyRepos + " cannot be empty",
			},
			{
				name: "TokenEmptyRepositoryIDs",
				op:   logical.CreateOperation,
				path: pathPatternToken,
				data: map[string]any{
					keyInstallationID: testInsID1,
					keyRepoIDs:        []any{},
				},
				expErr: keyRepoIDs + " cannot be empty",
			},
			{
				name: "TokenEmptyPermissions",
				op:   logical.CreateOperation,
				path: pathPatternToken,
				data: map[string]any{
					keyInstallationID: testInsID1,
					keyPerms:          map[string]any{},
				},
				expErr: keyPerms + " cannot be empty",
			},
			{
				name:   "UnknownPermissionSet",
				op:     logical.ReadOperation,
				path:   fmt.Sprintf("%s/nonexistent", pathPatternToken),
				expErr: "permission set 'nonexistent' does not exist",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()

				unconfiguredBackend, unconfiguredStorage := testBackend(t)
				unconfResp, unconfErr := unconfiguredBackend.HandleRequest(ctx, &logical.Request{
					Storage:   unconfiguredStorage,
					Operation: tc.op,
					Path:      tc.path,
					Data:      tc.data,
				})

				configuredBackend, configuredStorage := testBackend(t)
				_, err := configuredBackend.HandleRequest(ctx, &logical.Request{
					Storage:   configuredStorage,
					Operation: logical.CreateOperation,
					Path:      pathPatternConfig,
					Data: map[string]any{
						keyAppID:   testAppID1,
						keyPrvKey:  testPrvKeyValid,
						keyBaseURL: testBaseURLValid,
					},
				})
				assert.NilError(t, err)

				confResp, confErr := configuredBackend.HandleRequest(ctx, &logical.Request{
					Storage:   configuredStorage,
					Operation: tc.op,
					Path:      tc.path,
					Data:      tc.data,
				})

				assert.NilError(t, confErr)
				assert.Assert(t, confResp != nil && confResp.IsError())

				assert.NilError(t, unconfErr)
				assert.Assert(t, unconfResp != nil && unconfResp.IsError())
				assert.Equal(t, unconfResp.Error().Error(), confResp.Error().Error())
				assert.ErrorContains(t, unconfResp.Error(), tc.expErr)
			})
		}
	})

	t.Run("NegativeInstallationIDRejected", func(t *testing.T) {
		t.Parallel()

		t.Run("TokenPath", func(t *testing.T) {
			t.Parallel()

			cases := []struct {
				name       string
				configured bool
				data       map[string]any
			}{
				{
					name:       "NegativeOnlyConfigured",
					configured: true,
					data: map[string]any{
						keyInstallationID: -7,
					},
				},
				{
					name:       "NegativeWithOrgNameConfigured",
					configured: true,
					data: map[string]any{
						keyInstallationID: -7,
						keyOrgName:        testOrgName1,
					},
				},
				{
					name:       "NegativeOnlyUnconfigured",
					configured: false,
					data: map[string]any{
						keyInstallationID: -7,
					},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()

					ctx := context.Background()
					b, storage := testBackend(t)

					if tc.configured {
						ts := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
							t.Error("negative installation_id must not reach GitHub")
						}))
						defer ts.Close()

						_, err := b.HandleRequest(ctx, &logical.Request{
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
					}

					resp, err := b.HandleRequest(ctx, &logical.Request{
						Storage:   storage,
						Operation: logical.CreateOperation,
						Path:      pathPatternToken,
						Data:      tc.data,
					})
					assert.NilError(t, err)
					assert.Assert(t, resp != nil && resp.IsError())
					assert.ErrorContains(t, resp.Error(), keyInstallationID)
				})
			}
		})

		t.Run("PermissionSetPath", func(t *testing.T) {
			t.Parallel()

			cases := []struct {
				name       string
				initial    map[string]any
				data       map[string]any
				wantExists bool
			}{
				{
					name: "NegativeOnly",
					data: map[string]any{
						keyInstallationID: -7,
					},
					wantExists: false,
				},
				{
					name: "NegativeWithOrgName",
					data: map[string]any{
						keyInstallationID: -7,
						keyOrgName:        testOrgName1,
					},
					wantExists: false,
				},
				{
					name: "NegativeUpdatePreservesExisting",
					initial: map[string]any{
						keyInstallationID: testInsID1,
						keyOrgName:        testOrgName1,
					},
					data: map[string]any{
						keyInstallationID: -7,
						keyOrgName:        testOrgName2,
					},
					wantExists: true,
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()

					ctx := context.Background()
					b, storage := testBackend(t)

					if tc.initial != nil {
						_, err := b.HandleRequest(ctx, &logical.Request{
							Storage:   storage,
							Operation: logical.CreateOperation,
							Path:      "permissionset/neg",
							Data:      tc.initial,
						})
						assert.NilError(t, err)
					}

					op := logical.CreateOperation
					if tc.initial != nil {
						op = logical.UpdateOperation
					}

					resp, err := b.HandleRequest(ctx, &logical.Request{
						Storage:   storage,
						Operation: op,
						Path:      "permissionset/neg",
						Data:      tc.data,
					})
					assert.NilError(t, err)
					assert.Assert(t, resp != nil && resp.IsError())
					assert.ErrorContains(t, resp.Error(), keyInstallationID)

					ps, err := getPermissionSet(ctx, "neg", storage)
					assert.NilError(t, err)

					if tc.wantExists {
						assert.Assert(t, ps != nil)
						assert.Equal(t, ps.TokenRequest.InstallationID, testInsID1)
						assert.Equal(t, ps.TokenRequest.OrgName, testOrgName1)
					} else {
						assert.Assert(t, is.Nil(ps))
					}
				})
			}
		})
	})
}

func TestBackend_PathConfigConcurrentMutations(t *testing.T) {
	t.Parallel()

	t.Run("ConcurrentPartialUpdatesPreserveBothFields", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		_, err := b.HandleRequest(ctx, &logical.Request{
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

		var getCalls atomic.Int32
		firstReadDone := make(chan struct{})
		releaseFirst := make(chan struct{})

		wrapped := &hookStorage{
			Storage: storage,
			onGet: func(_ context.Context, key string) {
				if key == pathPatternConfig && getCalls.Add(1) == 1 {
					close(firstReadDone)
					<-releaseFirst
				}
			},
		}

		firstErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(ctx, &logical.Request{
				Storage:   wrapped,
				Operation: logical.UpdateOperation,
				Path:      pathPatternConfig,
				Data: map[string]any{
					keyAppID: testAppID2,
				},
			})
			firstErrCh <- reqErr
		}()

		<-firstReadDone

		secondErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(ctx, &logical.Request{
				Storage:   wrapped,
				Operation: logical.UpdateOperation,
				Path:      pathPatternConfig,
				Data: map[string]any{
					keyExcludeRepositoryMetadata: true,
				},
			})
			secondErrCh <- reqErr
		}()

		var (
			secondErr           error
			secondFinishedEarly bool
		)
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

		stored, err := b.Config(ctx, storage)
		assert.NilError(t, err)
		assert.DeepEqual(t, stored, &Config{
			AppID:                     testAppID2,
			PrvKey:                    testPrvKeyValid,
			BaseURL:                   testBaseURLValid,
			ExcludeRepositoryMetadata: true,
		})
	})

	t.Run("ConcurrentUpdateAndDeleteSerialize", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		_, err := b.HandleRequest(ctx, &logical.Request{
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

		var getCalls atomic.Int32
		firstReadDone := make(chan struct{})
		releaseFirst := make(chan struct{})

		wrapped := &hookStorage{
			Storage: storage,
			onGet: func(_ context.Context, key string) {
				if key == pathPatternConfig && getCalls.Add(1) == 1 {
					close(firstReadDone)
					<-releaseFirst
				}
			},
		}

		updateErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(ctx, &logical.Request{
				Storage:   wrapped,
				Operation: logical.UpdateOperation,
				Path:      pathPatternConfig,
				Data: map[string]any{
					keyAppID: testAppID2,
				},
			})
			updateErrCh <- reqErr
		}()

		<-firstReadDone

		deleteErrCh := make(chan error, 1)
		go func() {
			_, reqErr := b.HandleRequest(ctx, &logical.Request{
				Storage:   wrapped,
				Operation: logical.DeleteOperation,
				Path:      pathPatternConfig,
			})
			deleteErrCh <- reqErr
		}()

		var (
			deleteErr           error
			deleteFinishedEarly bool
		)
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
		assert.Assert(t, !deleteFinishedEarly)

		stored, err := b.Config(ctx, storage)
		assert.NilError(t, err)
		assert.DeepEqual(t, stored, NewConfig())
	})

	t.Run("ConcurrentPartialUpdatesStress", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		for range 50 {
			b, storage := testBackend(t)

			_, err := b.HandleRequest(ctx, &logical.Request{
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

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				<-start
				_, reqErr := b.HandleRequest(ctx, &logical.Request{
					Storage:   storage,
					Operation: logical.UpdateOperation,
					Path:      pathPatternConfig,
					Data: map[string]any{
						keyAppID: testAppID2,
					},
				})
				assert.Check(t, reqErr)
			}()

			go func() {
				defer wg.Done()
				<-start
				_, reqErr := b.HandleRequest(ctx, &logical.Request{
					Storage:   storage,
					Operation: logical.UpdateOperation,
					Path:      pathPatternConfig,
					Data: map[string]any{
						keyExcludeRepositoryMetadata: true,
					},
				})
				assert.Check(t, reqErr)
			}()

			close(start)
			wg.Wait()

			stored, err := b.Config(ctx, storage)
			assert.NilError(t, err)
			assert.DeepEqual(t, stored, &Config{
				AppID:                     testAppID2,
				PrvKey:                    testPrvKeyValid,
				BaseURL:                   testBaseURLValid,
				ExcludeRepositoryMetadata: true,
			})
		}
	})
}

func TestBackend_PathConfigPKCS8PrivateKey(t *testing.T) {
	t.Parallel()

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NilError(t, err)

	rsaPKCS8DER, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	assert.NilError(t, err)
	rsaPKCS8PEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: rsaPKCS8DER,
	})))

	t.Run("ValidPKCS8MintsToken", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		var verifiedJWT atomic.Bool
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == fmt.Sprintf("/app/installations/%d/access_tokens", testInsID1) {
				auth := r.Header.Get("Authorization")
				token, ok := strings.CutPrefix(auth, "Bearer ")
				assert.Assert(t, ok, "expected Bearer JWT header, got %q", auth)

				parts := strings.Split(token, ".")
				assert.Equal(t, len(parts), 3)

				sig, sigErr := base64.RawURLEncoding.DecodeString(parts[2])
				assert.NilError(t, sigErr)

				digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
				assert.NilError(t, rsa.VerifyPKCS1v15(&rsaKey.PublicKey, crypto.SHA256, digest[:], sig))
				verifiedJWT.Store(true)

				body, marshalErr := json.Marshal(map[string]any{
					"token":      testToken,
					"expires_at": testTokenExp,
				})
				assert.NilError(t, marshalErr)
				w.WriteHeader(http.StatusCreated)
				_, writeErr := w.Write(body)
				assert.Check(t, writeErr)
				return
			}

			w.WriteHeader(http.StatusNotFound)
		}))
		defer ts.Close()

		resp, writeErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID1,
				keyPrvKey:  rsaPKCS8PEM,
				keyBaseURL: ts.URL,
			},
		})
		assert.NilError(t, writeErr)
		assert.Assert(t, is.Nil(resp))

		stored, cfgErr := b.Config(ctx, storage)
		assert.NilError(t, cfgErr)
		assert.Equal(t, stored.PrvKey, rsaPKCS8PEM)

		readResp, readErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternConfig,
		})
		assert.NilError(t, readErr)
		assert.Equal(t, readResp.Data[keyPrvKey], "<configured>")

		trustBackendTestServer(t, b, storage, ts)

		tokenResp, tokenErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: testInsID1,
			},
		})
		assert.NilError(t, tokenErr)
		assert.Assert(t, tokenResp != nil)
		assert.Equal(t, tokenResp.Data["token"], testToken)
		assert.Equal(t, tokenResp.Data["expires_at"], testTokenExp)
		assert.Equal(t, tokenResp.Data["hashed_token"], testTokenHash)
		assert.Assert(t, verifiedJWT.Load())
	})

	t.Run("InvalidAndUnsupportedKeysRejected", func(t *testing.T) {
		t.Parallel()

		ecKey, ecErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		assert.NilError(t, ecErr)

		ecPKCS8DER, ecMarshalErr := x509.MarshalPKCS8PrivateKey(ecKey)
		assert.NilError(t, ecMarshalErr)
		ecPKCS8PEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "PRIVATE KEY",
			Bytes: ecPKCS8DER,
		})))

		ecPKCS1DER, ecPKCS1Err := x509.MarshalECPrivateKey(ecKey)
		assert.NilError(t, ecPKCS1Err)
		ecPrivatePEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "EC PRIVATE KEY",
			Bytes: ecPKCS1DER,
		})))

		_, edKey, edErr := ed25519.GenerateKey(rand.Reader)
		assert.NilError(t, edErr)
		edPKCS8DER, edMarshalErr := x509.MarshalPKCS8PrivateKey(edKey)
		assert.NilError(t, edMarshalErr)
		edPKCS8PEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "PRIVATE KEY",
			Bytes: edPKCS8DER,
		})))

		pubDER, pubErr := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
		assert.NilError(t, pubErr)
		pubPEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "PUBLIC KEY",
			Bytes: pubDER,
		})))

		corruptPKCS8PEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "PRIVATE KEY",
			Bytes: []byte("corrupt-pkcs8-key-bytes"),
		})))
		corruptPKCS1PEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "RSA PRIVATE KEY",
			Bytes: []byte("corrupt-pkcs1-key-bytes"),
		})))
		encryptedPKCS8PEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type:  "ENCRYPTED PRIVATE KEY",
			Bytes: []byte("encrypted-pkcs8-key-bytes"),
		})))
		encryptedLegacyRSAPEM := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{
			Type: "RSA PRIVATE KEY",
			Headers: map[string]string{
				"Proc-Type": "4,ENCRYPTED",
				"DEK-Info":  "AES-128-CBC,0123456789ABCDEF0123456789ABCDEF",
			},
			Bytes: []byte("encrypted-legacy-rsa-bytes"),
		})))

		cases := []struct {
			name   string
			prvKey string
		}{
			{
				name:   "ECDSAPKCS8",
				prvKey: ecPKCS8PEM,
			},
			{
				name:   "Ed25519PKCS8",
				prvKey: edPKCS8PEM,
			},
			{
				name:   "CorruptPKCS8",
				prvKey: corruptPKCS8PEM,
			},
			{
				name:   "CorruptPKCS1",
				prvKey: corruptPKCS1PEM,
			},
			{
				name:   "TrailingGarbageAfterPKCS8",
				prvKey: rsaPKCS8PEM + "\ntrailing-garbage",
			},
			{
				name:   "PublicKeyPEM",
				prvKey: pubPEM,
			},
			{
				name:   "ECPrivateKeyPEM",
				prvKey: ecPrivatePEM,
			},
			{
				name:   "EncryptedPrivateKeyPEM",
				prvKey: encryptedPKCS8PEM,
			},
			{
				name:   "EncryptedLegacyRSAPEM",
				prvKey: encryptedLegacyRSAPEM,
			},
			{
				name:   "NonPEMInput",
				prvKey: "not-a-pem-private-key-secret-value",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				ctx := context.Background()
				b, storage := testBackend(t)

				initial := &Config{
					AppID:   testAppID1,
					PrvKey:  testPrvKeyValid,
					BaseURL: testBaseURLValid,
				}
				entry, entryErr := logical.StorageEntryJSON(pathPatternConfig, initial)
				assert.NilError(t, entryErr)
				assert.NilError(t, storage.Put(ctx, entry))

				resp, reqErr := b.HandleRequest(ctx, &logical.Request{
					Storage:   storage,
					Operation: logical.UpdateOperation,
					Path:      pathPatternConfig,
					Data: map[string]any{
						keyPrvKey: tc.prvKey,
					},
				})
				assert.Assert(t, is.Nil(resp))
				assert.Assert(t, reqErr != nil)
				assertUnwrappedCodedError(t, reqErr, http.StatusBadRequest)

				errMsg := reqErr.Error()
				assert.Assert(t, !strings.Contains(errMsg, "BEGIN"), "error leaked PEM header: %s", errMsg)
				assert.Assert(t, !strings.Contains(errMsg, "END"), "error leaked PEM footer: %s", errMsg)
				for line := range strings.SplitSeq(tc.prvKey, "\n") {
					trimmed := strings.TrimSpace(line)
					if len(trimmed) >= 8 && !strings.HasPrefix(trimmed, "-----") {
						assert.Assert(t, !strings.Contains(errMsg, trimmed), "error leaked key material: %s", errMsg)
					}
				}

				stored, cfgErr := b.Config(ctx, storage)
				assert.NilError(t, cfgErr)
				assert.DeepEqual(t, stored, initial)
			})
		}
	})
}
