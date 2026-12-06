package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbao/openbao/sdk/v2/logical"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/expfmt"
	"gotest.tools/assert"
)

func TestBackend_PathMetricsRead(t *testing.T) {
	t.Parallel()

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

		ts := httptest.NewServer(http.HandlerFunc(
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
		defer func() { prometheus.DefaultGatherer = oldRegistry }()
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
}
