package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"gorm.io/datatypes"
)

func TestVisitedBundlesReadAcrossReplicas(t *testing.T) {
	user := models.UserIdentity{AccountId: t.Name(), VisitedBundles: datatypes.JSON(`{"openshift":true}`), ActiveWorkspace: "cached-workspace"}
	if !assert.NoError(t, database.DB.Create(&user).Error) {
		return
	}
	t.Cleanup(func() { assert.NoError(t, database.DB.Unscoped().Delete(&user).Error) })

	writer := &util.UserIdentityCache{Identities: make(map[string]util.CacheEntry)}
	reader := &util.UserIdentityCache{Identities: make(map[string]util.CacheEntry)}
	writer.Set(user.AccountId, user)
	reader.Set(user.AccountId, user)

	// Simulate the committed write and process-local eviction on a different replica.
	persisted := datatypes.JSON(`{"openshift":true,"insights":true}`)
	if !assert.NoError(t, database.DB.Model(&user).UpdateColumns(map[string]any{
		"visited_bundles": persisted, "active_workspace": "updated-workspace",
	}).Error) {
		return
	}
	writer.Delete(user.AccountId)
	stale, hit := reader.Get(user.AccountId)
	if !assert.True(t, hit) || !assert.JSONEq(t, `{"openshift":true}`, string(stale.VisitedBundles)) {
		return
	}
	want := map[string]bool{"openshift": true, "insights": true}
	router := chi.NewRouter()
	router.Route("/user", MakeUserIdentityRoutes)
	get := func(t *testing.T, path string, response any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req = req.WithContext(context.WithValue(req.Context(), util.USER_CTX_KEY, stale))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if assert.Equal(t, http.StatusOK, w.Code) {
			assert.NoError(t, json.Unmarshal(w.Body.Bytes(), response))
		}
	}

	t.Run("Should serve persisted bundles in the identity response without reloading unrelated fields", func(t *testing.T) {
		var response util.EntityResponse[struct {
			VisitedBundles  map[string]bool `json:"visitedBundles"`
			ActiveWorkspace string          `json:"activeWorkspace"`
		}]
		get(t, "/user", &response)
		assert.Equal(t, want, response.Data.VisitedBundles)
		assert.Equal(t, "cached-workspace", response.Data.ActiveWorkspace)
	})
	t.Run("Should serve persisted bundles at the dedicated bundle endpoint", func(t *testing.T) {
		var response util.EntityResponse[map[string]bool]
		get(t, "/user/visited-bundles", &response)
		assert.Equal(t, want, response.Data)
	})
}
