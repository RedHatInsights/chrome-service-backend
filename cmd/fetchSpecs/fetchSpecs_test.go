package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRefresh(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "docs.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	indexStatus := http.StatusOK
	index := `[{"frontendName":"foo","url":"/v1","bundleLabels":["a"]},{"frontendName":"foo","url":"/v2","bundleLabels":["b"]},{"frontendName":"broken","url":"/fail"}]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index":
			w.WriteHeader(indexStatus)
			_, _ = w.Write([]byte(index))
		case "/v1", "/v2":
			_, _ = w.Write([]byte(`{"openapi":"3.0.0","version":"` + r.URL.Path + `"}`))
		case "/invalid":
			_, _ = w.Write([]byte(`{"error":"not a spec"}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	client := server.Client()
	require.NoError(t, refresh(db, client, server.URL+"/index"))

	// A new DB connection represents an API replica after the job exits.
	replica, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	docs, err := service.LoadApiDocs(replica)
	require.NoError(t, err)
	require.Len(t, docs["foo"], 2)
	assert.Equal(t, "/v1", docs["foo"][0].URL)
	assert.Equal(t, []string{"a"}, docs["foo"][0].BundleLabels)
	assert.JSONEq(t, `{"openapi":"3.0.0","version":"/v2"}`, string(docs["foo"][1].Spec))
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			indexStatus, index = tc.status, tc.body
			assert.Error(t, refresh(db, client, server.URL+"/index"))
			after, err := service.LoadApiDocs(replica)
			require.NoError(t, err)
			assert.Equal(t, docs, after)
		})
	}

	indexStatus = http.StatusOK
	index = `[{"frontendName":"new","url":"/v1","bundleLabels":["c"]}]`
	require.NoError(t, refresh(db, client, server.URL+"/index"))
	updated, err := service.LoadApiDocs(replica)
	require.NoError(t, err)
	assert.NotContains(t, updated, "foo")
	assert.Len(t, updated["new"], 1)
	assert.True(t, json.Valid(updated["new"][0].Spec))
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
