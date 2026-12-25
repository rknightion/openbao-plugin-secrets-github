package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
	"gotest.tools/v3/assert"
)

func TestBackend_PathMetricsRead(t *testing.T) {
	t.Run("HappyPath", func(t *testing.T) {
		b, storage := testBackend(t)

		res, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternMetrics,
		})

		assert.NilError(t, err)
		assert.Assert(t, statusCode(res.Data[logical.HTTPStatusCode].(int)).Successful())
		assert.Equal(t, res.Data[logical.HTTPContentType], string(expfmt.NewFormat(expfmt.TypeTextPlain)))
		assert.Assert(t, strings.Contains(
			string(res.Data[logical.HTTPRawBody].([]byte)),
			fmt.Sprintf("%s_build_info", prefixMetrics)),
		)
	})

	t.Run("InstallationsDuration", func(t *testing.T) {
		b, storage := testBackend(t)

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(installationsJSON))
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

		installRes, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternInstallations,
		})
		assert.NilError(t, err)
		assert.Assert(t, installRes != nil)

		res, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternMetrics,
		})
		assert.NilError(t, err)
		assert.Assert(t, res != nil)
		assert.Assert(t, statusCode(res.Data[logical.HTTPStatusCode].(int)).Successful())
		assert.Equal(t, res.Data[logical.HTTPContentType], string(expfmt.NewFormat(expfmt.TypeTextPlain)))

		body := string(res.Data[logical.HTTPRawBody].([]byte))
		assert.Assert(t, strings.Contains(
			body,
			fmt.Sprintf("%s_installations_duration_seconds", prefixMetrics)),
		)
		assert.Assert(t, strings.Contains(
			body,
			fmt.Sprintf(`%s_installations_duration_seconds_count{success="true"}`, prefixMetrics)),
		)
	})

	t.Run("NoMetrics", func(t *testing.T) {
		b, storage := testBackend(t)

		// Empty the metric registry.
		oldRegistry := prometheus.DefaultGatherer
		t.Cleanup(func() { prometheus.DefaultGatherer = oldRegistry })
		prometheus.DefaultGatherer = prometheus.NewRegistry()

		res, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternMetrics,
		})
		assert.ErrorContains(t, err, errNoMetricsToDecode.Error())
		assert.Assert(t, statusCode(res.Data[logical.HTTPStatusCode].(int)).Unsuccessful())
		assert.Assert(t, strings.Contains(
			res.Data[logical.HTTPRawBody].(string),
			errNoMetricsToDecode.Error()),
		)
	})

	t.Run("BoundedTokenMetricCardinality", func(t *testing.T) {
		b, storage := testBackend(t)

		ts := httptest.NewTLSServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				t.Helper()

				if r.Method == http.MethodGet && r.URL.Path == "/app/installations" {
					installs := make([]map[string]any, 0, 20)
					for i := 1; i <= 20; i++ {
						installs = append(installs, map[string]any{
							"id":      910000 + i,
							"account": map[string]any{"login": fmt.Sprintf("cardinality-org-%02d", i)},
						})
					}

					body, _ := json.Marshal(installs)
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write(body)

					return
				}

				body, _ := json.Marshal(map[string]any{
					"token":      testToken,
					"expires_at": testTokenExp,
				})
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write(body)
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

		// Mint tokens with many distinct installation IDs and org names, via both
		// bare token and permission-set paths.
		for i := 1; i <= 20; i++ {
			insID := 910000 + i
			org := fmt.Sprintf("cardinality-org-%02d", i)

			_, err = b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      pathPatternToken,
				Data: map[string]any{
					keyInstallationID: insID,
				},
			})
			assert.NilError(t, err)

			_, err = b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      pathPatternToken,
				Data: map[string]any{
					keyOrgName: org,
				},
			})
			assert.NilError(t, err)

			psPath := fmt.Sprintf("%s/set-%02d", pathPatternPermissionSet, i)
			_, err = b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: logical.CreateOperation,
				Path:      psPath,
				Data: map[string]any{
					keyInstallationID: insID,
					keyOrgName:        org,
				},
			})
			assert.NilError(t, err)

			_, err = b.HandleRequest(context.Background(), &logical.Request{
				Storage:   storage,
				Operation: logical.ReadOperation,
				Path:      fmt.Sprintf("%s/set-%02d", pathPatternToken, i),
			})
			assert.NilError(t, err)
		}

		res, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternMetrics,
		})
		assert.NilError(t, err)
		assert.Assert(t, statusCode(res.Data[logical.HTTPStatusCode].(int)).Successful())

		body := string(res.Data[logical.HTTPRawBody].([]byte))

		// No raw installation IDs or org names may appear on unauthenticated /metrics.
		for i := 1; i <= 20; i++ {
			assert.Assert(t, !strings.Contains(body, strconv.Itoa(910000+i)),
				"metrics output leaked raw installation_id %d", 910000+i)
			assert.Assert(t, !strings.Contains(body, fmt.Sprintf("cardinality-org-%02d", i)),
				"metrics output leaked raw org_name cardinality-org-%02d", i)
		}

		// Inspect the gathered metric family directly: every label value must be a
		// bounded boolean ("true" or "false"), capping cardinality to <= 2^6 = 64.
		reg := prometheus.NewRegistry()
		assert.NilError(t, reg.Register(requestDuration))

		families, err := reg.Gather()
		assert.NilError(t, err)
		assert.Equal(t, len(families), 1)
		assert.Assert(t, len(families[0].GetMetric()) > 0)
		assert.Assert(t, len(families[0].GetMetric()) <= 64,
			"expected bounded series count <= 64, got %d", len(families[0].GetMetric()))

		for _, m := range families[0].GetMetric() {
			for _, lp := range m.GetLabel() {
				val := lp.GetValue()
				assert.Assert(t, val == "true" || val == "false",
					"label %s has unbounded value %q (expected boolean true/false)", lp.GetName(), val)
			}
		}
	})
}

func TestBackend_UpstreamErrorMetrics(t *testing.T) {
	cases := []struct {
		name             string
		op               string
		useOrgLookupFail bool
		status           int
		headers          map[string]string
		wantReason       string
		wantDelta        float64
		wantTokenDelta   float64
	}{
		{
			name:       "TokenAuth401",
			op:         upstreamOpToken,
			status:     http.StatusUnauthorized,
			wantReason: upstreamReasonAuth,
			wantDelta:  1,
		},
		{
			name:       "TokenRateLimited429",
			op:         upstreamOpToken,
			status:     http.StatusTooManyRequests,
			headers:    map[string]string{"Retry-After": "60"},
			wantReason: upstreamReasonRateLimited,
			wantDelta:  1,
		},
		{
			name:       "TokenRateLimited403RemainingZero",
			op:         upstreamOpToken,
			status:     http.StatusForbidden,
			headers:    map[string]string{"X-RateLimit-Remaining": " 0 ", "X-RateLimit-Reset": "1700000000"},
			wantReason: upstreamReasonRateLimited,
			wantDelta:  1,
		},
		{
			name:       "TokenRateLimited403RetryAfter",
			op:         upstreamOpToken,
			status:     http.StatusForbidden,
			headers:    map[string]string{"Retry-After": "30"},
			wantReason: upstreamReasonRateLimited,
			wantDelta:  1,
		},
		{
			name:       "TokenForbidden403",
			op:         upstreamOpToken,
			status:     http.StatusForbidden,
			headers:    map[string]string{"X-RateLimit-Remaining": "4999"},
			wantReason: upstreamReasonForbidden,
			wantDelta:  1,
		},
		{
			name:       "TokenNotFound404",
			op:         upstreamOpToken,
			status:     http.StatusNotFound,
			wantReason: upstreamReasonNotFound,
			wantDelta:  1,
		},
		{
			name:       "TokenInvalid422",
			op:         upstreamOpToken,
			status:     http.StatusUnprocessableEntity,
			wantReason: upstreamReasonInvalid,
			wantDelta:  1,
		},
		{
			name:       "TokenServerError503",
			op:         upstreamOpToken,
			status:     http.StatusServiceUnavailable,
			wantReason: upstreamReasonServerError,
			wantDelta:  1,
		},
		{
			name:       "TokenOther400",
			op:         upstreamOpToken,
			status:     http.StatusBadRequest,
			wantReason: upstreamReasonOther,
			wantDelta:  1,
		},
		{
			name:       "InstallationsServerError500",
			op:         upstreamOpInstallations,
			status:     http.StatusInternalServerError,
			wantReason: upstreamReasonServerError,
			wantDelta:  1,
		},
		{
			name:             "OrgLookupFailureCountsOnceAsInstallations",
			op:               upstreamOpInstallations,
			useOrgLookupFail: true,
			status:           http.StatusTooManyRequests,
			headers:          map[string]string{"Retry-After": "45"},
			wantReason:       upstreamReasonRateLimited,
			wantDelta:        1,
			wantTokenDelta:   0,
		},
		{
			name:       "RevokeForbidden403",
			op:         upstreamOpRevoke,
			status:     http.StatusForbidden,
			wantReason: upstreamReasonForbidden,
			wantDelta:  1,
		},
		{
			name:       "Revoke401CountsAsRevokedNotError",
			op:         upstreamOpRevoke,
			status:     http.StatusUnauthorized,
			wantReason: upstreamReasonAuth,
			wantDelta:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Helper()

				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}

				w.WriteHeader(tc.status)
			}))
			defer ts.Close()

			client, err := NewClient(&Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL,
			})
			assert.NilError(t, err)
			trustTestServer(t, client, ts)

			before := testUpstreamErrorCount(t, tc.op, tc.wantReason)
			beforeToken := testUpstreamErrorCount(t, upstreamOpToken, tc.wantReason)

			switch tc.op {
			case upstreamOpToken:
				_, err = client.Token(context.Background(), &tokenRequest{InstallationID: testInsID1})
				assert.Assert(t, err != nil)
			case upstreamOpInstallations:
				if tc.useOrgLookupFail {
					_, err = client.Token(context.Background(), &tokenRequest{OrgName: testOrgName1})
				} else {
					_, err = client.ListInstallations(context.Background())
				}
				assert.Assert(t, err != nil)
			case upstreamOpRevoke:
				_, err = client.RevokeToken(context.Background(), testToken)
				if tc.status == http.StatusUnauthorized {
					assert.NilError(t, err)
				} else {
					assert.Assert(t, err != nil)
				}
			default:
				t.Fatalf("unexpected operation %q", tc.op)
			}

			after := testUpstreamErrorCount(t, tc.op, tc.wantReason)
			assert.Equal(t, after-before, tc.wantDelta)

			if tc.useOrgLookupFail {
				afterToken := testUpstreamErrorCount(t, upstreamOpToken, tc.wantReason)
				assert.Equal(t, afterToken-beforeToken, tc.wantTokenDelta)
			}
		})
	}

	t.Run("HandleRequestTokenFailureExposedOnMetrics", func(t *testing.T) {
		b, storage := testBackend(t)

		const sensitiveReqID = "req-id-never-expose-999"
		const sensitiveRepo = "private-secret-repo"

		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			t.Helper()

			w.Header().Set("X-GitHub-Request-Id", sensitiveReqID)
			w.Header().Set("Retry-After", "60")
			w.Header().Set("X-RateLimit-Reset", "1700000000")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"rate limit"}`))
		}))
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

		tokRes, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.CreateOperation,
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: testInsID1,
				keyRepos:          []string{sensitiveRepo},
			},
		})
		assert.Assert(t, tokRes == nil)
		assert.ErrorContains(t, err, "429 Too Many Requests")
		assert.ErrorContains(t, err, "request_id="+sensitiveReqID)
		assert.ErrorContains(t, err, "retry_after=60")
		assert.ErrorContains(t, err, "ratelimit_reset=1700000000")

		metricsRes, err := b.HandleRequest(context.Background(), &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternMetrics,
		})
		assert.NilError(t, err)
		assert.Assert(t, statusCode(metricsRes.Data[logical.HTTPStatusCode].(int)).Successful())

		body := string(metricsRes.Data[logical.HTTPRawBody].([]byte))
		for _, line := range strings.Split(body, "\n") {
			if strings.Contains(line, prefixMetrics+"_upstream_errors_total") {
				t.Log(line)
			}
		}

		assert.Assert(t, strings.Contains(
			body,
			fmt.Sprintf(`%s_upstream_errors_total{operation="token",reason="rate_limited"}`, prefixMetrics),
		))
		assert.Assert(t, !strings.Contains(body, sensitiveReqID))
		assert.Assert(t, !strings.Contains(body, strconv.Itoa(testInsID1)))
		assert.Assert(t, !strings.Contains(body, sensitiveRepo))

		reg := prometheus.NewRegistry()
		assert.NilError(t, reg.Register(upstreamErrors))

		families, err := reg.Gather()
		assert.NilError(t, err)
		assert.Equal(t, len(families), 1)

		for _, m := range families[0].GetMetric() {
			assert.Equal(t, len(m.GetLabel()), 2)
			for _, lp := range m.GetLabel() {
				assert.Assert(t, lp.GetName() == labelOperation || lp.GetName() == labelReason,
					"unexpected label name %q", lp.GetName())
			}
		}
	})
}

func testUpstreamErrorCount(t *testing.T, operation, reason string) float64 {
	t.Helper()

	reg := prometheus.NewRegistry()
	assert.NilError(t, reg.Register(upstreamErrors))

	families, err := reg.Gather()
	assert.NilError(t, err)

	wantName := prefixMetrics + "_upstream_errors_total"
	for _, mf := range families {
		if mf.GetName() != wantName {
			continue
		}

		for _, m := range mf.GetMetric() {
			var gotOp, gotReason string
			for _, l := range m.GetLabel() {
				switch l.GetName() {
				case labelOperation:
					gotOp = l.GetValue()
				case labelReason:
					gotReason = l.GetValue()
				}
			}

			if gotOp == operation && gotReason == reason {
				return m.GetCounter().GetValue()
			}
		}
	}

	return 0
}
