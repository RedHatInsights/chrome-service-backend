package main

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/config"
	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	m "github.com/RedHatInsights/chrome-service-backend/rest/middleware"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/require"
)

func TestAPIRouterRequestMetrics(t *testing.T) {
	cfg := config.Get()
	oldTest, oldDBName, oldDB, oldCache := cfg.Test, cfg.DbName, database.DB, util.UsersCache
	t.Cleanup(func() {
		cfg.Test, cfg.DbName, database.DB, util.UsersCache = oldTest, oldDBName, oldDB, oldCache
	})
	cfg.Test, cfg.DbName = true, filepath.Join(t.TempDir(), "metrics.db")
	require.NoError(t, database.Init())
	db, err := database.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	util.InitUserIdentitiesCache()

	registry := prometheus.NewRegistry()
	api := newRouter(cfg, registry)
	request := func(method, path string, status int, authenticated bool) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		if authenticated {
			r.Header.Set(util.XRHIDENTITY, base64.StdEncoding.EncodeToString([]byte(`{"identity":{"type":"User","user":{"user_id":"metrics-test-user"}}}`)))
		}
		api.ServeHTTP(w, r)
		require.Equal(t, status, w.Code)
	}
	// Auth rejects /user before its handler; it should still resolve to the real route.
	request(http.MethodGet, "/api/chrome-service/v1/user?skip-identity-cache=true", http.StatusForbidden, false)
	request(http.MethodGet, "/api/chrome-service/v1/user?skip-identity-cache=true", http.StatusOK, true)
	request(http.MethodGet, "/api/chrome-service/v1/hello-world", http.StatusOK, true)
	request(http.MethodGet, openAPISpecRoute, http.StatusOK, false)
	request(http.MethodGet, "/health", http.StatusOK, false)
	request(http.MethodGet, "/metrics", http.StatusNotFound, false)
	request(http.MethodGet, "/wss/chrome-service/v1/ws", http.StatusNotFound, false)
	metrics := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, metrics.Code)
	body := metrics.Body.String()
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/user",status_class="4xx"} 1`)
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/user",status_class="2xx"} 1`)
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/hello-world",status_class="2xx"} 1`)
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/openapi",status_class="2xx"} 1`)
	require.NotContains(t, body, "skip-identity-cache")
	require.NotContains(t, body, "unmatched")
	require.NotContains(t, body, "/health")
	require.NotContains(t, body, "/wss/")
}

func TestAPIRequestMetricsNormalizesLabelsAndPreservesResponses(t *testing.T) {
	registry := prometheus.NewRegistry()
	router := chi.NewRouter()
	router.Use(m.InstrumentAPIRequests(router, registry))
	router.Use(chimw.Recoverer)
	router.Get("/api/chrome-service/v1/templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		if chi.URLParam(r, "id") == "broken" {
			panic("test panic")
		}
		require.Equal(t, "expected", r.URL.Query().Get("param"))
		// Returning without writing also produces an implicit HTTP 200.
	})
	router.Get("/api/chrome-service/v1/body", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("response body"))
	})
	for _, tc := range []struct {
		method, path string
		status       int
		body         string
	}{
		{"GET", "/api/chrome-service/v1/templates/123?param=expected", 200, ""},
		{"GET", "/api/chrome-service/v1/templates/456?param=expected", 200, ""},
		{"GET", "/api/chrome-service/v1/templates/broken", 500, ""},
		{"GET", "/api/chrome-service/v1/body", 200, "response body"},
		{"GET", "/api/chrome-service/v1/missing-123", 404, "404 page not found\n"},
		{"GET", "/api/chrome-service/v1/missing-456", 404, "404 page not found\n"},
		{"CUSTOM-1", "/api/chrome-service/v1/body", 405, ""},
		{"CUSTOM-2", "/api/chrome-service/v1/body", 405, ""},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, tc.status, w.Code, tc.path)
		require.Equal(t, tc.body, w.Body.String(), tc.path)
	}
	metrics := httptest.NewRecorder()
	promhttp.HandlerFor(registry, promhttp.HandlerOpts{}).ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := metrics.Body.String()
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/templates/{id}",status_class="2xx"} 2`)
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="/api/chrome-service/v1/templates/{id}",status_class="5xx"} 1`)
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="GET",route="unmatched",status_class="4xx"} 2`)
	require.Contains(t, body, `chrome_service_http_request_duration_seconds_count{method="OTHER",route="unmatched",status_class="4xx"} 2`)
	require.NotContains(t, body, "missing-123")
	require.NotContains(t, body, "CUSTOM-")
}
