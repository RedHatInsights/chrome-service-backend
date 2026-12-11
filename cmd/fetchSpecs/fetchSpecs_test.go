package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/service"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func handlerClient(handler http.Handler) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		result := response.Result()
		result.Request = r
		return result, nil
	})}
}

const testIndexURL = "https://console.redhat.com/index"

func TestRefresh(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "docs.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	indexStatus := http.StatusOK
	index := `[{"frontendName":"foo","url":"/v1","bundleLabels":["a"]},{"frontendName":"foo","url":"/v2","bundleLabels":["b"]},{"frontendName":"broken","url":"/fail"}]`
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index":
			w.WriteHeader(indexStatus)
			_, _ = w.Write([]byte(index))
		case "/v1", "/v2":
			_, _ = w.Write([]byte(`{"openapi":"3.0.0","info":{"title":"Test","version":"` + r.URL.Path + `"},"paths":{}}`))
		case "/invalid":
			_, _ = w.Write([]byte(`{"error":"not a spec"}`))
		case "/incomplete":
			_, _ = w.Write([]byte(`{"openapi":"3.0.0"}`))
		case "/redirect":
			http.Redirect(w, r, "http://127.0.0.1/internal", http.StatusFound)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	require.NoError(t, refresh(db, client, testIndexURL))

	// A new DB connection represents an API replica after the job exits.
	replica, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	docs, err := service.LoadApiDocs(replica)
	require.NoError(t, err)
	require.Len(t, docs["foo"], 2)
	assert.Equal(t, "/v1", docs["foo"][0].URL)
	assert.Equal(t, []string{"a"}, docs["foo"][0].BundleLabels)
	assert.JSONEq(t, `{"openapi":"3.0.0","info":{"title":"Test","version":"/v2"},"paths":{}}`, string(docs["foo"][1].Spec))
	assert.NotContains(t, docs, "broken")

	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"index failure", http.StatusServiceUnavailable, `[]`},
		{"invalid index", http.StatusOK, `{`},
		{"empty index", http.StatusOK, `[]`},
		{"all downloads fail", http.StatusOK, `[{"frontendName":"foo","url":"/fail"}]`},
		{"invalid spec", http.StatusOK, `[{"frontendName":"foo","url":"/invalid"}]`},
		{"incomplete spec", http.StatusOK, `[{"frontendName":"foo","url":"/incomplete"}]`},
		{"unapproved origin", http.StatusOK, `[{"frontendName":"foo","url":"http://localhost/"}]`},
		{"unapproved redirect", http.StatusOK, `[{"frontendName":"foo","url":"/redirect"}]`},
		{"malformed entries only", http.StatusOK, `[{"frontendName":"foo","url":"/v1","bundleLabels":"bad"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			indexStatus, index = tc.status, tc.body
			assert.Error(t, refresh(db, client, testIndexURL))
			after, err := service.LoadApiDocs(replica)
			require.NoError(t, err)
			assert.Equal(t, docs, after)
		})
	}

	indexStatus = http.StatusOK
	index = `[{"frontendName":"new","url":"/v1","bundleLabels":["c"]}]`
	require.NoError(t, refresh(db, client, testIndexURL))
	updated, err := service.LoadApiDocs(replica)
	require.NoError(t, err)
	assert.NotContains(t, updated, "foo")
	assert.Len(t, updated["new"], 1)
	assert.True(t, json.Valid(updated["new"][0].Spec))
}

func TestRefreshSkipsMalformedEntriesAndInvalidUTF8(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "partial.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index":
			_, _ = io.WriteString(w, `[{"frontendName":"bad-index","url":"/valid","bundleLabels":"bad"},{"frontendName":"bad-utf8","url":"/invalid-utf8"},{"frontendName":"good","url":"/valid"}]`)
		case "/invalid-utf8":
			_, _ = io.WriteString(w, `{"openapi":"3.0.0","info":{"title":"`+string([]byte{0xff})+`","version":"1"},"paths":{}}`)
		default:
			_, _ = io.WriteString(w, `{"openapi":"3.0.0","info":{"title":"Test","version":"1"},"paths":{}}`)
		}
	}))
	require.NoError(t, refresh(db, client, testIndexURL))
	docs, err := service.LoadApiDocs(db)
	require.NoError(t, err)
	assert.Len(t, docs, 1)
	assert.Contains(t, docs, "good")
}

func TestRefreshResolvesRelativeURLAfterRedirect(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "redirect.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old/index":
			http.Redirect(w, r, "/new/index", http.StatusFound)
		case "/new/index":
			_, _ = io.WriteString(w, `[{"frontendName":"good","url":"spec.json"}]`)
		case "/new/spec.json":
			_, _ = io.WriteString(w, `{"openapi":"3.0.0","info":{"title":"Test","version":"1"},"paths":{}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	require.NoError(t, refresh(db, client, "https://console.redhat.com/old/index"))
	docs, err := service.LoadApiDocs(db)
	require.NoError(t, err)
	require.Len(t, docs["good"], 1)
	assert.Equal(t, "spec.json", docs["good"][0].URL)
}

func TestRefreshAggregateLimitRetainsSnapshot(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "limit.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	id, err := service.StartApiDocsRefresh(db)
	require.NoError(t, err)
	old := service.ApiDocs{"old": {{URL: "/old", Spec: json.RawMessage(`{}`)}}}
	require.NoError(t, service.PublishApiDocs(db, old, id))
	large := `{"openapi":"3.0.0","info":{"title":"` + strings.Repeat("x", maxSpecsSize/2) + `","version":"1"},"paths":{}}`
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index" {
			_, _ = io.WriteString(w, `[{"frontendName":"a","url":"/one"},{"frontendName":"b","url":"/two"}]`)
			return
		}
		_, _ = io.WriteString(w, large)
	}))
	err = refresh(db, client, testIndexURL)
	require.ErrorContains(t, err, "aggregate exceeds")
	got, err := service.LoadApiDocs(db)
	require.NoError(t, err)
	assert.Equal(t, old, got)
	oversizedIndex := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat(" ", maxIndexSize+1))
	}))
	assert.ErrorContains(t, refresh(db, oversizedIndex, testIndexURL), "response exceeds")
	got, err = service.LoadApiDocs(db)
	require.NoError(t, err)
	assert.Equal(t, old, got)
}

func TestFetchURLLimit(t *testing.T) {
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "12345")
	}))
	for _, tc := range []struct {
		limit int
		ok    bool
	}{{5, true}, {4, false}, {0, false}} {
		body, err := fetchURLLimit(client, "https://console.redhat.com/spec", tc.limit)
		if tc.ok {
			require.NoError(t, err)
			assert.Equal(t, "12345", string(body))
		} else {
			var sizeErr *bodySizeError
			assert.ErrorAs(t, err, &sizeErr)
		}
	}
}

func TestRefreshOverlappingJobs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "overlap.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	started := make(chan struct{})
	release := make(chan struct{})
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/old-index":
			close(started)
			<-release
			_, _ = io.WriteString(w, `[{"frontendName":"old","url":"/spec"}]`)
		case "/new-index":
			_, _ = io.WriteString(w, `[{"frontendName":"new","url":"/spec"}]`)
		default:
			_, _ = io.WriteString(w, `{"openapi":"3.0.0","info":{"title":"Test","version":"1"},"paths":{}}`)
		}
	}))
	done := make(chan error, 1)
	go func() { done <- runRefresh(db, client, "https://console.redhat.com/old-index") }()
	<-started
	newErr := refresh(db, client, "https://console.redhat.com/new-index")
	close(release)
	oldErr := <-done
	require.NoError(t, newErr)
	assert.NoError(t, oldErr)
	docs, err := service.LoadApiDocs(db)
	require.NoError(t, err)
	assert.Contains(t, docs, "new")
	assert.NotContains(t, docs, "old")
}

func TestRunRefreshFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "failure.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	assert.Error(t, runRefresh(db, client, testIndexURL))
}

func TestValidateSpec(t *testing.T) {
	schemas, err := compileSpecSchemas()
	require.NoError(t, err)
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"swagger 2", `{"swagger":"2.0","info":{"title":"Test","version":"1"},"paths":{}}`, true},
		{"openapi 3.0", `{"openapi":"3.0.0","info":{"title":"Test","version":"1"},"paths":{}}`, true},
		{"openapi 3.1 components", `{"openapi":"3.1.0","info":{"title":"Test","version":"1"},"components":{}}`, true},
		{"openapi 3.2 webhooks", `{"openapi":"3.2.0","info":{"title":"Test","version":"1"},"webhooks":{}}`, true},
		{"missing paths", `{"openapi":"3.0.0","info":{"title":"Test","version":"1"}}`, false},
		{"missing info", `{"swagger":"2.0","paths":{}}`, false},
		{"invalid info", `{"openapi":"3.0.0","info":{},"paths":{}}`, false},
		{"invalid paths", `{"openapi":"3.0.0","info":{"title":"Test","version":"1"},"paths":[]}`, false},
		{"invalid operation", `{"openapi":"3.0.0","info":{"title":"Test","version":"1"},"paths":{"/test":{"get":{}}}}`, false},
		{"unknown version", `{"openapi":"4.0.0","info":{"title":"Test","version":"1"},"paths":{}}`, false},
		{"non-string swagger", `{"swagger":{},"openapi":"3.0.0"}`, false},
		{"invalid json", `{`, false},
		{"openapi 3.0 ECMA pattern", `{"openapi":"3.0.0","info":{"title":"T","version":"1"},"paths":{},"components":{"schemas":{"T":{"type":"string","pattern":"^(?!foo)"}}}}`, true},
		{"openapi 3.0 non-string pattern", `{"openapi":"3.0.0","info":{"title":"T","version":"1"},"paths":{},"components":{"schemas":{"T":{"type":"string","pattern":5}}}}`, false},
		{"openapi 3.1 link literals", `{"openapi":"3.1.0","info":{"title":"T","version":"1"},"components":{"links":{"test":{"operationId":"x","parameters":{"id":5,"value":"$request.path.id"}}}}}`, true},
		{"openapi 3.2 link literals", `{"openapi":"3.2.0","info":{"title":"T","version":"1"},"components":{"links":{"test":{"operationId":"x","parameters":{"id":5,"value":"$request.path.id"}}}}}`, true},
		{"openapi 3.1 invalid scope description", `{"openapi":"3.1.0","info":{"title":"T","version":"1"},"components":{"securitySchemes":{"oauth":{"type":"oauth2","flows":{"clientCredentials":{"tokenUrl":"https://example.com","scopes":{"test":5}}}}}}}`, false},
		{"openapi 3.2 invalid scope description", `{"openapi":"3.2.0","info":{"title":"T","version":"1"},"components":{"securitySchemes":{"oauth":{"type":"oauth2","flows":{"clientCredentials":{"tokenUrl":"https://example.com","scopes":{"test":5}}}}}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSpec([]byte(tc.body), schemas)
			if tc.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestFetchOriginAndRedirects(t *testing.T) {
	for _, tc := range []struct {
		name, address, redirect string
		wantRequests            int
		ok                      bool
	}{
		{"approved", "https://console.redhat.com/spec", "", 1, true},
		{"approved port", "https://console.redhat.com:443/spec", "", 1, true},
		{"relative redirect", "https://console.redhat.com/spec", "/other", 2, true},
		{"unapproved redirect", "https://console.redhat.com/spec", "http://127.0.0.1/admin", 1, false},
		{"https external redirect", "https://console.redhat.com/spec", "https://evil.example/", 1, false},
		{"downgrade redirect", "https://console.redhat.com/spec", "http://console.redhat.com/", 1, false},
		{"localhost", "http://127.0.0.1/", "", 0, false},
		{"host suffix", "https://console.redhat.com.evil.example/", "", 0, false},
		{"credentials", "https://console.redhat.com@evil.example/", "", 0, false},
		{"nondefault port", "https://console.redhat.com:8443/", "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if tc.redirect != "" && calls == 1 {
					http.Redirect(w, r, tc.redirect, http.StatusFound)
					return
				}
				_, _ = io.WriteString(w, "ok")
			}))
			_, err := fetchURL(client, tc.address)
			if tc.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
			assert.Equal(t, tc.wantRequests, calls)
		})
	}
}

func TestHTTPStatusLogging(t *testing.T) {
	var logs bytes.Buffer
	old := logrus.StandardLogger().Out
	logrus.SetOutput(&logs)
	t.Cleanup(func() { logrus.SetOutput(old) })
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "status.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index" {
			_, _ = io.WriteString(w, `[{"frontendName":"foo","url":"/missing"},{"frontendName":"bar","url":"/unavailable"}]`)
			return
		}
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	assert.Error(t, refresh(db, client, testIndexURL))
	assert.Contains(t, logs.String(), "http_status=404")
	assert.Contains(t, logs.String(), "http_status=503")
	_, err = fetchURL(client, "https://console.redhat.com/missing")
	var statusErr *httpStatusError
	require.True(t, errors.As(err, &statusErr))
	assert.Equal(t, 404, statusErr.status)
}

func TestRedirectCallbackCannotChangeOrigin(t *testing.T) {
	calls := 0
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.URL, _ = url.Parse("https://evil.example/")
		return nil
	}
	_, err := fetchURL(client, "https://console.redhat.com/spec")
	assert.Error(t, err)
	assert.Equal(t, 1, calls)
}

func TestGetHTTPTimeout(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{{"", defaultTimeout}, {"30", 30 * time.Second}, {"-1", defaultTimeout}, {"invalid", defaultTimeout}} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv(envHTTPTimeout, tc.value)
			assert.Equal(t, tc.want, getHTTPTimeout())
		})
	}
}
