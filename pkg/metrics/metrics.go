// Package metrics exposes the runtime and business metrics of the server in
// the Prometheus text format. The endpoint is opt-in: it is only mounted when
// METRICS_TOKEN is configured, and it always requires that bearer token.
package metrics

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// defaultPath is where the metrics endpoint is mounted.
const defaultPath = "/metrics"

// relayBuckets cover the latency range of a relay request, from a fast local
// answer up to a slow upstream.
var relayBuckets = []float64{0.1, 0.3, 1, 3, 10, 30, 60, 120, 300}

var (
	registry = prometheus.NewRegistry()

	httpRequestsTotal   = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "newapi_http_requests_total",
		Help: "Total number of HTTP requests handled by the server.",
	}, []string{"method", "route", "status"})
	httpRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "newapi_http_request_duration_seconds",
		Help:    "HTTP request latency in seconds.",
		Buckets: prometheus.DefBuckets,
	}, []string{"method", "route"})
	httpRequestsInFlight = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "newapi_http_requests_in_flight",
		Help: "Number of HTTP requests currently being served.",
	})
	relayRequestsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "newapi_relay_requests_total",
		Help: "Total number of relayed model requests.",
	}, []string{"model", "channel", "outcome"})
	relayLatency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "newapi_relay_latency_seconds",
		Help:    "Relay latency in seconds, measured from the request start.",
		Buckets: relayBuckets,
	}, []string{"model", "channel"})
	relayTtft = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "newapi_relay_ttft_seconds",
		Help:    "Time to first token in seconds for streaming relays.",
		Buckets: relayBuckets,
	}, []string{"model", "channel"})
)

func init() {
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		httpRequestsTotal,
		httpRequestDuration,
		httpRequestsInFlight,
		relayRequestsTotal,
		relayLatency,
		relayTtft,
	)
}

// Registry returns the registry the endpoint exposes.
func Registry() *prometheus.Registry {
	return registry
}

// Token returns the bearer token that guards the endpoint. An empty token
// keeps the endpoint closed.
func Token() string {
	return strings.TrimSpace(os.Getenv("METRICS_TOKEN"))
}

// Enabled reports whether the metrics endpoint may be mounted.
func Enabled() bool {
	return Token() != ""
}

// Path returns the path the metrics endpoint is mounted on.
func Path() string {
	path := strings.TrimSpace(os.Getenv("METRICS_PATH"))
	if path == "" {
		return defaultPath
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

// Handler serves the Prometheus text format. It always requires the bearer
// token, because the endpoint is reachable from the public network.
func Handler() http.Handler {
	inner := promhttp.HandlerFor(registry, promhttp.HandlerOpts{Registry: registry})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

func authorized(r *http.Request) bool {
	expected := Token()
	if expected == "" {
		return false
	}
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(header, "Bearer ") {
		return false
	}
	provided := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	return subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

// Middleware records the HTTP request metrics.
func Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		httpRequestsInFlight.Inc()
		defer httpRequestsInFlight.Dec()

		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		httpRequestsTotal.WithLabelValues(c.Request.Method, route, strconv.Itoa(c.Writer.Status())).Inc()
		httpRequestDuration.WithLabelValues(c.Request.Method, route).Observe(time.Since(start).Seconds())
	}
}

// RecordRelay records one finished relay.
func RecordRelay(model string, channelId int, outcome string, latencyMs int64, ttftMs int64, hasTtft bool) {
	if model == "" {
		return
	}
	channel := strconv.Itoa(channelId)
	relayRequestsTotal.WithLabelValues(model, channel, outcome).Inc()
	if latencyMs > 0 {
		relayLatency.WithLabelValues(model, channel).Observe(float64(latencyMs) / 1000)
	}
	if hasTtft && ttftMs >= 0 {
		relayTtft.WithLabelValues(model, channel).Observe(float64(ttftMs) / 1000)
	}
}
