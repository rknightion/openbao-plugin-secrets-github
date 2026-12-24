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
