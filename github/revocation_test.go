package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/client_golang/prometheus"
	"gotest.tools/v3/assert"
	is "gotest.tools/v3/assert/cmp"
)

func TestBackend_Revoke(t *testing.T) {
	t.Parallel()

	t.Run("HappyPath", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		b.allowInsecureHTTP = true

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusNoContent)
			}),
		)
		defer ts.Close()

		successes := testRevokeMetricCount(t, "true")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{
					"secret_type":    backendSecretType,
					keyRevocationURL: ts.URL + "/installation/token",
				},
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

	t.Run("MissingRevocationURL", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		b.allowInsecureHTTP = true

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
		assert.ErrorContains(t, err, errMissingRevocationURL.Error())
		assert.Assert(t, is.Nil(r))
	})

	t.Run("FailedOptionsParsing", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		b.allowInsecureHTTP = true

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{
					"secret_type":    backendSecretType,
					keyRevocationURL: githubPublicAPI + "/installation/token",
				},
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
		b.allowInsecureHTTP = true

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusForbidden)
			}),
		)
		defer ts.Close()

		failures := testRevokeMetricCount(t, "false")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{
					"secret_type":    backendSecretType,
					keyRevocationURL: ts.URL + "/installation/token",
				},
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

	t.Run("FailedRevokeIncludesUpstreamHeaders", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		b.allowInsecureHTTP = true

		ts := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.Header().Set("X-GitHub-Request-Id", "REQ-REVOKE-HDR")
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"rate limit"}`))
			}),
		)
		defer ts.Close()

		failures := testRevokeMetricCount(t, "false")

		r, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{
					"secret_type":    backendSecretType,
					keyRevocationURL: ts.URL + "/installation/token",
				},
			},
			Data: map[string]any{
				"token": testToken,
			},
		})
		assert.ErrorContains(t, err, errUnableToRevokeAccessToken.Error())
		assert.ErrorContains(t, err, "request_id=REQ-REVOKE-HDR")
		assert.ErrorContains(t, err, "retry_after=60")
		assert.Assert(t, is.Nil(r))
		assert.Assert(t, testRevokeMetricCount(t, "false") > failures)
	})

	t.Run("TokenFromInternalDataOnly", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		b.allowInsecureHTTP = true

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
					"token":       testToken, keyRevocationURL: ts.URL + "/installation/token",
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
				b.allowInsecureHTTP = true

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

	t.Run("MissingTokenRecordsFailureWithoutConfig", func(t *testing.T) {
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
		assert.ErrorContains(t, err, errMissingRevokeToken.Error())
		assert.Assert(t, is.Nil(r))
		assert.Assert(t, testRevokeMetricCount(t, "false") > failures)
	})

	t.Run("FailedOptionsParsingRecordsFailureMetric", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		b.allowInsecureHTTP = true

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
	b.allowInsecureHTTP = true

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

func TestBackend_RevokeUsesIssuingURLAfterRotation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		issuerStatus int
		wantErr      bool
	}{
		{
			name:         "IssuerSuccess",
			issuerStatus: http.StatusNoContent,
		},
		{
			name:         "IssuerFailureNotMaskedByCurrent401",
			issuerStatus: http.StatusForbidden,
			wantErr:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tokenResponse, err := json.Marshal(map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
			})
			assert.NilError(t, err)

			var issuerRevocations atomic.Int64
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write(tokenResponse)
				case http.MethodDelete:
					issuerRevocations.Add(1)
					w.WriteHeader(tc.issuerStatus)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer issuer.Close()

			var currentRevocations atomic.Int64
			current := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodDelete {
					currentRevocations.Add(1)
				}

				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer current.Close()

			ctx := context.Background()
			b, storage := testBackend(t)
			b.allowInsecureHTTP = true

			_, err = b.HandleRequest(ctx, &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      pathPatternConfig,
				Data: map[string]any{
					keyAppID:   testAppID1,
					keyPrvKey:  testPrvKeyValid,
					keyBaseURL: issuer.URL,
				},
			})
			assert.NilError(t, err)

			issued, err := b.HandleRequest(ctx, &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      pathPatternToken,
				Data: map[string]any{
					keyInstallationID: testInsID1,
				},
			})
			assert.NilError(t, err)
			assert.Assert(t, issued != nil)
			assert.Assert(t, issued.Secret != nil)
			assert.Equal(
				t,
				issued.Secret.InternalData[keyRevocationURL],
				issuer.URL+"/installation/token",
			)
			_, exposed := issued.Data[keyRevocationURL]
			assert.Assert(t, !exposed)

			_, err = b.HandleRequest(ctx, &logical.Request{
				Storage:   storage,
				Operation: logical.UpdateOperation,
				Path:      pathPatternConfig,
				Data: map[string]any{
					keyAppID:   testAppID1,
					keyPrvKey:  testPrvKeyValid,
					keyBaseURL: current.URL,
				},
			})
			assert.NilError(t, err)

			revoked, err := b.HandleRequest(ctx, &logical.Request{
				Storage:   storage,
				Operation: logical.RevokeOperation,
				Secret:    issued.Secret,
				Data: map[string]any{
					"token":          issued.Data["token"],
					keyRevocationURL: current.URL + "/installation/token",
				},
			})
			if tc.wantErr {
				assert.ErrorContains(t, err, errUnableToRevokeAccessToken.Error())
				assert.Assert(t, is.Nil(revoked))
			} else {
				assert.NilError(t, err)
				assert.DeepEqual(t, revoked, &logical.Response{})
			}

			assert.Equal(t, issuerRevocations.Load(), int64(1))
			assert.Equal(t, currentRevocations.Load(), int64(0))
		})
	}
}

func TestBackend_RevokeRejectsCrossOriginRedirect(t *testing.T) {
	t.Parallel()

	var redirectedRequests atomic.Int64
	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectedRequests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer redirected.Close()

	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirected.URL+"/installation/token", http.StatusTemporaryRedirect)
	}))
	defer issuer.Close()

	b, storage := testBackend(t)
	b.allowInsecureHTTP = true
	r, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: logical.RevokeOperation,
		Secret: &logical.Secret{
			InternalData: map[string]any{
				"secret_type":    backendSecretType,
				keyRevocationURL: issuer.URL + "/installation/token",
			},
		},
		Data: map[string]any{
			"token": testToken,
		},
	})
	assert.ErrorContains(t, err, errRevocationRedirect.Error())
	assert.Assert(t, is.Nil(r))
	assert.Equal(t, redirectedRequests.Load(), int64(0))
}

func TestBackend_RevokeAllowsSameOriginRedirect(t *testing.T) {
	t.Parallel()

	var redirectedRequests atomic.Int64
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/installation/token" {
			http.Redirect(w, r, "/api/v3/installation/token", http.StatusTemporaryRedirect)

			return
		}

		redirectedRequests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer issuer.Close()

	b, storage := testBackend(t)
	b.allowInsecureHTTP = true
	r, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: logical.RevokeOperation,
		Secret: &logical.Secret{
			InternalData: map[string]any{
				"secret_type":    backendSecretType,
				keyRevocationURL: issuer.URL + "/installation/token",
			},
		},
		Data: map[string]any{
			"token": testToken,
		},
	})
	assert.NilError(t, err)
	assert.DeepEqual(t, r, &logical.Response{})
	assert.Equal(t, redirectedRequests.Load(), int64(1))
}

func TestBackend_RevokeRejectsInsecureRemoteURL(t *testing.T) {
	t.Parallel()

	b, storage := testBackend(t)
	b.allowInsecureHTTP = true
	r, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: logical.RevokeOperation,
		Secret: &logical.Secret{
			InternalData: map[string]any{
				"secret_type":    backendSecretType,
				keyRevocationURL: "http://example.invalid/installation/token",
			},
		},
		Data: map[string]any{
			"token": testToken,
		},
	})
	assert.ErrorContains(t, err, errInvalidRevocationURL.Error())
	assert.Assert(t, is.Nil(r))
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

func TestRevokeConnectionReuse(t *testing.T) {
	t.Parallel()

	var (
		mu      sync.Mutex
		newConn int
		states  = make(map[net.Conn]http.ConnState)
		notify  = make(chan struct{}, 1)
	)

	ts := httptest.NewUnstartedServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete && r.URL.Path == "/installation/token" {
				w.WriteHeader(http.StatusNoContent)
				return
			}

			w.WriteHeader(http.StatusNotFound)
		},
	))
	ts.Config.ConnState = func(c net.Conn, state http.ConnState) {
		mu.Lock()
		if state == http.StateNew {
			newConn++
		}
		states[c] = state
		mu.Unlock()

		select {
		case notify <- struct{}{}:
		default:
		}
	}
	ts.Start()
	t.Cleanup(ts.Close)

	countState := func(want http.ConnState) int {
		mu.Lock()
		defer mu.Unlock()

		count := 0
		for _, state := range states {
			if state == want {
				count++
			}
		}

		return count
	}

	waitForState := func(want http.ConnState, minCount int) {
		t.Helper()

		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()

		for {
			if got := countState(want); got >= minCount {
				return
			}

			select {
			case <-notify:
			case <-timer.C:
				t.Fatalf("timed out waiting for %d connections in state %s (got %d)", minCount, want, countState(want))
			}
		}
	}

	ctx := context.Background()
	b, storage := testBackend(t)
	b.allowInsecureHTTP = true

	const revocations = 5
	for range revocations {
		r, err := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.RevokeOperation,
			Secret: &logical.Secret{
				InternalData: map[string]any{
					"secret_type":    backendSecretType,
					keyRevocationURL: ts.URL + "/installation/token",
				},
			},
			Data: map[string]any{
				"token": testToken,
			},
		})
		assert.NilError(t, err)
		assert.DeepEqual(t, r, &logical.Response{})
	}

	mu.Lock()
	gotNew := newConn
	mu.Unlock()
	assert.Equal(t, gotNew, 1)

	waitForState(http.StateIdle, 1)
	assert.Equal(t, countState(http.StateClosed), 0)

	b.Cleanup(ctx)
	waitForState(http.StateClosed, 1)
}
