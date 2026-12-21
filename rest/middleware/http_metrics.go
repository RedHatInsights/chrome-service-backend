package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
)

const chromeAPIPrefix = "/api/chrome-service/v1"

// InstrumentAPIRequests records the final response outside the recovery and identity middleware.
// Keep it on the root router so public API routes and responses short-circuited by auth are included.
func InstrumentAPIRequests(router chi.Routes, registerer prometheus.Registerer) func(http.Handler) http.Handler {
	duration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "chrome_service_http_request_duration_seconds",
		Help:    "Time spent handling Chrome Service API requests in seconds.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10, 30, 60},
	}, []string{"method", "route", "status_class"})
	registerer.MustRegister(duration)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != chromeAPIPrefix && !strings.HasPrefix(r.URL.Path, chromeAPIPrefix+"/") {
				next.ServeHTTP(w, r)
				return
			}
			start := time.Now()
			wrapped := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(wrapped, r)
			elapsed := time.Since(start)

			routeContext := chi.RouteContext(r.Context())
			route := routeContext.RoutePattern()
			if route == chromeAPIPrefix+"/*" {
				// Auth can return at the API mount before Chi resolves a leaf. Use
				// the path Chi passed to that subrouter, preserving both URLFormat
				// rewrites and escaped segments, rather than rereading the URL.
				path := chromeAPIPrefix + routeContext.RoutePath
				route = strings.TrimRight(router.Find(chi.NewRouteContext(), r.Method, path), "/")
			}
			if route == "" {
				route = "unmatched"
			}
			duration.WithLabelValues(metricMethod(r.Method), route, statusClass(wrapped.Status())).Observe(elapsed.Seconds())
		})
	}
}

func metricMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete,
		http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}

func statusClass(status int) string {
	switch status / 100 {
	case 0, 2: // A handler returning without writing sends an implicit 200.
		return "2xx"
	case 1:
		return "1xx"
	case 3:
		return "3xx"
	case 4:
		return "4xx"
	case 5:
		return "5xx"
	default:
		return "other"
	}
}
