package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetApiDocs(t *testing.T) {
	require.NoError(t, database.DB.Unscoped().Where("id = ?", 1).Delete(&models.ApiDocs{}).Error)
	request := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		GetApiDocs(w, r)
		return w
	}
	assert.JSONEq(t, `{}`, request("/api-docs").Body.String())
	docs := service.ApiDocs{
		"foo": {{URL: "/v1", BundleLabels: []string{"a"}, Spec: json.RawMessage(`{"openapi":"3"}`)}, {URL: "/v2", BundleLabels: []string{"b"}, Spec: json.RawMessage(`{"openapi":"3.1"}`)}},
		"bar": {{URL: "/bar", BundleLabels: []string{"b"}, Spec: json.RawMessage(`{}`)}},
	}
	refreshID, err := service.StartApiDocsRefresh(database.DB)
	require.NoError(t, err)
	require.NoError(t, service.PublishApiDocs(database.DB, docs, refreshID))
	response := request("/api-docs")
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
	assert.Equal(t, "max-age=3600", response.Header().Get("Cache-Control"))
	assert.JSONEq(t, `{"foo":[{"url":"/v1","bundleLabels":["a"],"spec":{"openapi":"3"}},{"url":"/v2","bundleLabels":["b"],"spec":{"openapi":"3.1"}}],"bar":[{"url":"/bar","bundleLabels":["b"],"spec":{}}]}`, response.Body.String())
	assert.JSONEq(t, `{"foo":[{"url":"/v1","bundleLabels":["a"],"spec":{"openapi":"3"}}]}`, request("/api-docs?bundle=a").Body.String())
	assert.JSONEq(t, `{}`, request("/api-docs?bundle=missing").Body.String())

	require.NoError(t, database.DB.Model(&models.ApiDocs{}).Where("id = ?", 1).Update("content", "invalid").Error)
	assert.Equal(t, "invalid", request("/api-docs").Body.String())
	assert.Equal(t, http.StatusInternalServerError, request("/api-docs?bundle=a").Code)
	raw := ` { "foo" : [] } `
	require.NoError(t, database.DB.Model(&models.ApiDocs{}).Where("id = ?", 1).Update("content", raw).Error)
	assert.Equal(t, raw, request("/api-docs").Body.String())
	require.NoError(t, database.DB.Unscoped().Where("id = ?", 1).Delete(&models.ApiDocs{}).Error)
}
