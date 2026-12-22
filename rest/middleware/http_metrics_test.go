package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
)

func TestAPIRequestMetricsNormalizesLabelsAndPreservesResponses(t *testing.T) {
	registry := prometheus.NewRegistry()
	router := chi.NewRouter()
	router.Use(InstrumentAPIRequests(router, registry))
	router.Use(chimw.Recoverer)
	router.Get("/api/chrome-service/v1/templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		if chi.URLParam(r, "id") == "broken" {
			panic("test panic")
		}
		assert.Equal(t, "expected", r.URL.Query().Get("param"))
		// Returning without writing also produces an implicit HTTP 200.
	})
	router.Get("/api/chrome-service/v1/body", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("response body"))
	})
	for _, tc := range []struct {
		name, method, path string
		status             int
		body               string
	}{
		{"Should preserve implicit success and the first path parameter", "GET", "/api/chrome-service/v1/templates/123?param=expected", 200, ""},
		{"Should preserve implicit success and a different path parameter", "GET", "/api/chrome-service/v1/templates/456?param=expected", 200, ""},
		{"Should record a recovered panic as a server error", "GET", "/api/chrome-service/v1/templates/broken", 500, ""},
		{"Should preserve the handler response body", "GET", "/api/chrome-service/v1/body", 200, "response body"},
		{"Should report the first unknown path as not found", "GET", "/api/chrome-service/v1/missing-123", 404, "404 page not found\n"},
		{"Should report a different unknown path as not found", "GET", "/api/chrome-service/v1/missing-456", 404, "404 page not found\n"},
		{"Should reject an unknown method", "CUSTOM-1", "/api/chrome-service/v1/body", 405, ""},
		{"Should reject another unknown method", "CUSTOM-2", "/api/chrome-service/v1/body", 405, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			assert.Equal(t, tc.status, w.Code)
			assert.Equal(t, tc.body, w.Body.String())
		})
	}
	t.Run("Should export bounded method and normalized route labels", func(t *testing.T) {
		metrics := httptest.NewRecorder()
		promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body := metrics.Body.String()
		assert.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/templates/{id}",status_class="2xx"} 2`)
		assert.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/templates/{id}",status_class="5xx"} 1`)
		assert.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="unmatched",status_class="4xx"} 2`)
		assert.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="OTHER",route="unmatched",status_class="4xx"} 2`)
		assert.NotContains(t, body, "missing-123")
		assert.NotContains(t, body, "CUSTOM-")
	})
}

func BenchmarkAPIRequestMetrics(b *testing.B) {
	const prefix = "/api/chrome-service/v1"
	for _, tc := range []struct {
		name, path string
		rejected   bool
	}{
		{name: "matched", path: prefix + "/user"},
		{name: "early_rejection", path: prefix + "/user.json", rejected: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			for _, enabled := range []bool{false, true} {
				name := "without_metrics"
				if enabled {
					name = "with_metrics"
				}
				b.Run(name, func(b *testing.B) {
					router := chi.NewRouter()
					if enabled {
						router.Use(InstrumentAPIRequests(router, prometheus.NewRegistry()))
					}
					router.Use(chimw.URLFormat)
					router.Route(prefix, func(api chi.Router) {
						if tc.rejected {
							api.Use(func(http.Handler) http.Handler {
								return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
									w.WriteHeader(http.StatusForbidden)
								})
							})
						}
						api.Get("/user", func(w http.ResponseWriter, _ *http.Request) {
							w.WriteHeader(http.StatusOK)
						})
					})
					request := httptest.NewRequest(http.MethodGet, tc.path, nil)
					w := &discardBenchmarkResponse{header: make(http.Header)}
					router.ServeHTTP(w, request) // Warm the route and metric child for steady-state timing.
					b.ReportAllocs()
					for b.Loop() {
						router.ServeHTTP(w, request)
					}
				})
			}
		})
	}
}

type discardBenchmarkResponse struct{ header http.Header }

func (w *discardBenchmarkResponse) Header() http.Header       { return w.header }
func (*discardBenchmarkResponse) Write(p []byte) (int, error) { return len(p), nil }
func (*discardBenchmarkResponse) WriteHeader(int)             {}
