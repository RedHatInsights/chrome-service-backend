package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/config"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
)

func TestAPIRouterRequestMetrics(t *testing.T) {
	const api = "/api/chrome-service/v1"
	identity := base64.StdEncoding.EncodeToString([]byte(`{"identity":{"type":"User","user":{"user_id":"metrics-test-user"}}}`))
	for _, tc := range []struct {
		name, method, path, route, class string
		status                           int
		authenticated                    bool
	}{
		{"Should label a rejection before the user handler", http.MethodGet, api + "/user?skip-identity-cache=true", api + "/user", "4xx", http.StatusForbidden, false},
		{"Should label an authenticated user request", http.MethodGet, api + "/user?skip-identity-cache=true", api + "/user", "2xx", http.StatusOK, true},
		{"Should discover a second authenticated route", http.MethodGet, api + "/hello-world", api + "/hello-world", "2xx", http.StatusOK, true},
		{"Should preserve the route for an early rejection after URLFormat", http.MethodGet, api + "/user.json", api + "/user", "4xx", http.StatusForbidden, false},
		{"Should label the formatted route consistently when authenticated", http.MethodGet, api + "/user.json", api + "/user", "2xx", http.StatusOK, true},
		{"Should not attribute an escaped literal to a route Chi did not match", http.MethodGet, api + "/%75ser", "unmatched", "4xx", http.StatusForbidden, false},
		{"Should also report an escaped literal as unmatched after authentication", http.MethodGet, api + "/%75ser", "unmatched", "4xx", http.StatusNotFound, true},
		{"Should label a rejected escaped slash as a single route parameter", http.MethodPatch, api + "/dashboard-templates/123%2F456", api + "/dashboard-templates/{templateId}", "4xx", http.StatusForbidden, false},
		{"Should record the public OpenAPI route by its template", http.MethodGet, openAPISpecRoute, api + "/openapi", "2xx", http.StatusOK, false},
		{"Should omit health checks", http.MethodGet, "/health", "", "", http.StatusOK, false},
		{"Should omit the metrics path on the API listener", http.MethodGet, "/metrics", "", "", http.StatusNotFound, false},
		{"Should omit the WebSocket path", http.MethodGet, "/wss/chrome-service/v1/ws", "", "", http.StatusNotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := prometheus.NewRegistry()
			router := newRouter(config.Get(), registry)
			resp := httptest.NewRecorder()
			request := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.authenticated {
				request.Header.Set(util.XRHIDENTITY, identity)
			}
			router.ServeHTTP(resp, request)
			assert.Equal(t, tc.status, resp.Code)

			metrics := httptest.NewRecorder()
			promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			assert.Equal(t, http.StatusOK, metrics.Code)
			body := metrics.Body.String()
			if tc.route == "" {
				assert.NotContains(t, body, "chrome_service_http_request_duration_seconds_count")
				return
			}
			assert.Contains(t, body, fmt.Sprintf(`chrome_service_http_request_duration_seconds_count{method=%q,route=%q,status_class=%q} 1`, tc.method, tc.route, tc.class))
			assert.NotContains(t, body, "skip-identity-cache")
			assert.NotContains(t, body, "metrics-test-user")
			assert.NotContains(t, body, "123%2F456")
		})
	}
}
