package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
)

func TestEnabledRequiresAToken(t *testing.T) {
	t.Setenv("METRICS_TOKEN", "")
	assert.False(t, Enabled())
	t.Setenv("METRICS_TOKEN", "  ")
	assert.False(t, Enabled())
	t.Setenv("METRICS_TOKEN", "secret")
	assert.True(t, Enabled())
}

func TestPathDefaultsToMetrics(t *testing.T) {
	t.Setenv("METRICS_PATH", "")
	assert.Equal(t, "/metrics", Path())
	t.Setenv("METRICS_PATH", "internal/metrics")
	assert.Equal(t, "/internal/metrics", Path())
	t.Setenv("METRICS_PATH", "/internal/metrics")
	assert.Equal(t, "/internal/metrics", Path())
}

// The endpoint is reachable from the public network, so it must never answer
// without the configured bearer token.
func TestHandlerRequiresTheBearerToken(t *testing.T) {
	t.Setenv("METRICS_TOKEN", "secret")
	handler := Handler()

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusUnauthorized, recorder.Code)

	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	request.Header.Set("Authorization", "Bearer wrong")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assert.Equal(t, http.StatusUnauthorized, recorder.Code)

	request = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	request.Header.Set("Authorization", "Bearer secret")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "newapi_http_requests_in_flight")
}

// Without a token the endpoint stays closed, even if it is mounted.
func TestHandlerStaysClosedWithoutAToken(t *testing.T) {
	t.Setenv("METRICS_TOKEN", "")
	handler := Handler()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusUnauthorized, recorder.Code)
}

func TestMiddlewareRecordsTheRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(Middleware())
	engine.GET("/ping", func(c *gin.Context) {
		c.String(http.StatusOK, "pong")
	})

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/ping", nil))
	assert.Equal(t, http.StatusOK, recorder.Code)

	assert.Equal(t, float64(1), testutil.ToFloat64(
		httpRequestsTotal.WithLabelValues(http.MethodGet, "/ping", "200")))
	assert.Equal(t, float64(0), testutil.ToFloat64(httpRequestsInFlight))
	assert.Equal(t, 1, testutil.CollectAndCount(httpRequestDuration))
}

func TestRecordRelayCountsTheOutcome(t *testing.T) {
	RecordRelay("gpt-5", 7, "success", 1500, 250, true)
	RecordRelay("gpt-5", 7, "failure", 2500, 0, false)

	assert.Equal(t, float64(1), testutil.ToFloat64(
		relayRequestsTotal.WithLabelValues("gpt-5", "7", "success")))
	assert.Equal(t, float64(1), testutil.ToFloat64(
		relayRequestsTotal.WithLabelValues("gpt-5", "7", "failure")))
	assert.Equal(t, 1, testutil.CollectAndCount(relayLatency))
	assert.Equal(t, 1, testutil.CollectAndCount(relayTtft))
}
