package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/client_golang/prometheus"
	"gotest.tools/assert"
	is "gotest.tools/assert/cmp"
)

func TestBackend_Revoke(t *testing.T) {
	t.Parallel()

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusNoContent)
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

		successes := testRevokeMetricCount(t, "true")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{"secret_type": backendSecretType},
			},
			Data: map[string]any{
				"token": testToken,
			},
		})
		assert.NilError(t, err)
		assert.DeepEqual(t, r, &logical.Response{})

		// The success must be recorded as a success.
		assert.Assert(t, testRevokeMetricCount(t, "true") > successes)
	})

	t.Run("FailedClient", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{"secret_type": backendSecretType},
			},
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(r))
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
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{"secret_type": backendSecretType},
			},
			Data: map[string]any{
				"token": struct{}{},
			},
		})
		assert.Assert(t, is.Nil(r))
		assert.Assert(t, err != nil)
	})

	t.Run("FailedRevoke", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusForbidden)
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

		failures := testRevokeMetricCount(t, "false")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{"secret_type": backendSecretType},
			},
			Data: map[string]any{
				"token": testToken,
			},
		})
		assert.ErrorContains(t, err, errUnableToRevokeAccessToken.Error())
		assert.Assert(t, is.Nil(r))

		// The failure must be recorded as a failure.
		assert.Assert(t, testRevokeMetricCount(t, "false") > failures)
	})

	t.Run("TokenFromInternalDataOnly", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)

		var gotAuth atomic.Value

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				gotAuth.Store(r.Header.Get("Authorization"))
				w.WriteHeader(http.StatusNoContent)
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

		successes := testRevokeMetricCount(t, "true")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{
					"secret_type": backendSecretType,
					"token":       testToken,
				},
			},
		})
		assert.NilError(t, err)
		assert.DeepEqual(t, r, &logical.Response{})
		assert.Equal(t, gotAuth.Load(), fmt.Sprintf("Bearer %s", testToken))
		assert.Assert(t, testRevokeMetricCount(t, "true") > successes)
	})

	t.Run("MissingOrEmptyTokenReturnsErrorWithoutPanicOrGitHubCall", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name         string
			internalData map[string]any
			data         map[string]any
		}{
			{
				name: "NoDataNoInternalToken",
				internalData: map[string]any{
					"secret_type": backendSecretType,
				},
			},
			{
				name: "EmptyStringDataToken",
				internalData: map[string]any{
					"secret_type": backendSecretType,
				},
				data: map[string]any{"token": ""},
			},
			{
				name: "WhitespaceDataToken",
				internalData: map[string]any{
					"secret_type": backendSecretType,
				},
				data: map[string]any{"token": "   "},
			},
			{
				name: "NilDataToken",
				internalData: map[string]any{
					"secret_type": backendSecretType,
				},
				data: map[string]any{"token": nil},
			},
			{
				name: "EmptyInternalToken",
				internalData: map[string]any{
					"secret_type": backendSecretType,
					"token":       "",
				},
			},
			{
				name: "NonStringInternalToken",
				internalData: map[string]any{
					"secret_type": backendSecretType,
					"token":       12345,
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				b, storage := testBackend(t)

				var requests atomic.Int32

				ts := httptest.NewServer(http.HandlerFunc(
					func(w http.ResponseWriter, _ *http.Request) {
						requests.Add(1)
						w.WriteHeader(http.StatusUnauthorized)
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

				failures := testRevokeMetricCount(t, "false")

				r, err := b.HandleRequest(context.Background(), &logical.Request{
					Storage:   storage,
					Operation: logical.RevokeOperation,
					Secret: &logical.Secret{
						InternalData: tc.internalData,
					},
					Data: tc.data,
				})
				assert.Assert(t, is.Nil(r))
				assert.Assert(t, err != nil)
				assert.Equal(t, requests.Load(), int32(0))
				assert.Assert(t, testRevokeMetricCount(t, "false") > failures)
			})
		}
	})

	t.Run("FailedClientRecordsFailureMetric", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t, failVerbRead)
		failures := testRevokeMetricCount(t, "false")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{"secret_type": backendSecretType},
			},
		})
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(r))
		assert.Assert(t, testRevokeMetricCount(t, "false") > failures)
	})

	t.Run("FailedOptionsParsingRecordsFailureMetric", func(t *testing.T) {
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

		failures := testRevokeMetricCount(t, "false")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{"secret_type": backendSecretType},
			},
			Data: map[string]any{
				"token": struct{}{},
			},
		})
		assert.Assert(t, is.Nil(r))
		assert.Assert(t, err != nil)
		assert.Assert(t, testRevokeMetricCount(t, "false") > failures)
	})
}

func TestBackend_RenewUnsupported(t *testing.T) {
	t.Parallel()

	b, storage := testBackend(t)

	r, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: logical.RenewOperation,
		Secret: &logical.Secret{
			InternalData: map[string]any{
				"secret_type": backendSecretType,
				"token":       testToken,
			},
		},
	})
	assert.Assert(t, is.Nil(r))
	assert.Equal(t, err, logical.ErrUnsupportedOperation)
}

// testRevokeMetricCount returns the number of revocations recorded for the given
// success label value.
func testRevokeMetricCount(t *testing.T, success string) uint64 {
	t.Helper()

	// Gather from a private registry. Other tests swap the global gatherer.
	reg := prometheus.NewRegistry()
	assert.NilError(t, reg.Register(revokeDuration))

	families, err := reg.Gather()
	assert.NilError(t, err)

	for _, mf := range families {
		if mf.GetName() != prefixMetrics+"_revocation_request_duration_seconds" {
			continue
		}

		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == labelSuccess && l.GetValue() == success {
					return m.GetSummary().GetSampleCount()
				}
			}
		}
	}

	return 0
}
