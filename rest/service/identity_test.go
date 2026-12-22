package service

import (
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/stretchr/testify/assert"
)

func TestAddVisitedBundleReadAfterWrite(t *testing.T) {
	t.Run("Should evict the cached identity and persist the visited bundle", func(t *testing.T) {
		previousCache := util.UsersCache
		util.InitUserIdentitiesCache()
		t.Cleanup(func() { util.UsersCache = previousCache })

		user, err := CreateIdentity(t.Name(), false)
		if !assert.NoError(t, err) {
			return
		}
		t.Cleanup(func() { assert.NoError(t, database.DB.Unscoped().Delete(&user).Error) })
		before, err := GetVisitedBundles(user)
		if !assert.NoError(t, err) || !assert.NotContains(t, before, "insights") {
			return
		}

		// Inspect the backing entry without Get, which removes expired entries.
		cache := util.UsersCache
		hasCacheEntry := func() bool {
			cache.Lock()
			defer cache.Unlock()
			_, exists := cache.Identities[user.AccountId]
			return exists
		}
		if !assert.True(t, hasCacheEntry(), "the initial identity read should populate the cache") {
			return
		}
		_, err = AddVisitedBundle(user, "insights")
		if !assert.NoError(t, err) {
			return
		}
		assert.False(t, hasCacheEntry(), "the write should evict the cached identity")

		var persisted models.UserIdentity
		if !assert.NoError(t, database.DB.First(&persisted, user.ID).Error) {
			return
		}
		persistedBundles, err := GetVisitedBundles(persisted)
		if assert.NoError(t, err) {
			assert.True(t, persistedBundles["insights"], "the write should persist the visited bundle")
		}

		got, err := CreateIdentity(user.AccountId, false)
		if !assert.NoError(t, err) {
			return
		}
		bundles, err := GetVisitedBundles(got)
		if assert.NoError(t, err) {
			assert.True(t, bundles["insights"], "the next identity read should see the visited bundle without bypassing the cache")
		}
	})
}

func TestWorkspaceUpdateDoesNotRestoreStaleBundles(t *testing.T) {
	t.Run("Should reload the written bundle after a workspace update from an older snapshot", func(t *testing.T) {
		previousCache := util.UsersCache
		util.InitUserIdentitiesCache()
		t.Cleanup(func() { util.UsersCache = previousCache })
		user, err := CreateIdentity(t.Name(), false)
		if !assert.NoError(t, err) {
			return
		}
		t.Cleanup(func() { assert.NoError(t, database.DB.Unscoped().Delete(&user).Error) })
		_, err = AddVisitedBundle(user, "insights")
		if !assert.NoError(t, err) || !assert.NoError(t, UpdateActiveWorkspace(&user, "new-workspace")) {
			return
		}
		got, err := CreateIdentity(user.AccountId, false)
		if !assert.NoError(t, err) {
			return
		}
		bundles, err := GetVisitedBundles(got)
		if assert.NoError(t, err) {
			assert.True(t, bundles["insights"])
			assert.Equal(t, "new-workspace", got.ActiveWorkspace)
		}
	})
}

func TestAddVisitedBundleWithStaleIdentities(t *testing.T) {
	t.Run("Should preserve distinct writes, existing bundles, and idempotency", func(t *testing.T) {
		previousCache := util.UsersCache
		util.InitUserIdentitiesCache()
		t.Cleanup(func() { util.UsersCache = previousCache })
		user, err := CreateIdentity(t.Name(), false)
		if !assert.NoError(t, err) {
			return
		}
		t.Cleanup(func() { assert.NoError(t, database.DB.Unscoped().Delete(&user).Error) })
		original, err := AddVisitedBundle(user, "openshift")
		if !assert.NoError(t, err) {
			return
		}
		// Both request identities are captured before either new bundle is written.
		first, second := original, original
		if _, err := AddVisitedBundle(first, "insights"); !assert.NoError(t, err) {
			return
		}
		want := map[string]bool{"openshift": true, "insights": true, "ansible": true}
		for range 2 {
			updated, err := AddVisitedBundle(second, "ansible")
			if !assert.NoError(t, err) {
				return
			}
			bundles, err := GetVisitedBundles(updated)
			if assert.NoError(t, err) {
				assert.Equal(t, want, bundles, "the write response should contain all committed visits")
			}
		}
		var persisted models.UserIdentity
		if !assert.NoError(t, database.DB.First(&persisted, user.ID).Error) {
			return
		}
		bundles, err := GetVisitedBundles(persisted)
		if assert.NoError(t, err) {
			assert.Equal(t, want, bundles)
		}
	})
}
