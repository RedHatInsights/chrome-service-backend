package util_test

import (
	"testing"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/stretchr/testify/assert"
)

func TestCache(t *testing.T) {
	util.InitUserIdentitiesCache()
	t.Run("Test Cache Set", func(t *testing.T) {
		testIdentity := models.UserIdentity{
			AccountId: "test",
		}
		util.UsersCache.Set("test", testIdentity)

		identity, ok := util.UsersCache.Get("test")
		assert.True(t, ok)
		assert.Equal(t, "test", identity.AccountId)
		assert.Equal(t, identity, testIdentity)
	})

	t.Run("Test Cache Delete", func(t *testing.T) {
		util.UsersCache.Delete("test")
		identity, ok := util.UsersCache.Get("test")
		assert.False(t, ok)
		assert.Equal(t, models.UserIdentity{}, identity)
	})

	t.Run("Test Cache Expire", func(t *testing.T) {
		testIdentity := models.UserIdentity{
			AccountId: "expired",
		}
		util.UsersCache.Set("expired", testIdentity)

		identity, ok := util.UsersCache.Get("expired")
		assert.True(t, ok)
		assert.Equal(t, "expired", identity.AccountId)
		assert.Equal(t, identity, testIdentity)

		// Expire the cache by force
		util.UsersCache.Identities["expired"] = util.CacheEntry{
			ExpireAt: util.UsersCache.Identities["expired"].ExpireAt.Add(-time.Minute * 2),
			Identity: testIdentity,
		}

		identity, ok = util.UsersCache.Get("expired")
		assert.False(t, ok)
		assert.Equal(t, models.UserIdentity{}, identity)
	})
}

func TestCacheLoadInvalidation(t *testing.T) {
	t.Run("Should not restore an invalidated snapshot after a newer fill", func(t *testing.T) {
		cache := &util.UserIdentityCache{Identities: make(map[string]util.CacheEntry)}
		const account = "test"
		stale := models.UserIdentity{AccountId: account, ActiveWorkspace: "old"}
		fresh := models.UserIdentity{AccountId: account, ActiveWorkspace: "new"}
		started, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			_, _ = cache.GetOrLoad(account, false, func() (models.UserIdentity, error) {
				close(started)
				<-resume
				return stale, nil
			})
		}()
		<-started
		cache.Delete(account)
		_, err := cache.GetOrLoad(account, false, func() (models.UserIdentity, error) { return fresh, nil })
		close(resume)
		<-done
		assert.NoError(t, err)
		got, hit := cache.Get(account)
		assert.True(t, hit)
		assert.Equal(t, fresh, got)
	})

	t.Run("Should leave unrelated in-flight loads cacheable", func(t *testing.T) {
		cache := &util.UserIdentityCache{Identities: make(map[string]util.CacheEntry)}
		const account = "test"
		want := models.UserIdentity{AccountId: account}
		_, err := cache.GetOrLoad(account, false, func() (models.UserIdentity, error) {
			cache.Delete("unrelated")
			return want, nil
		})
		assert.NoError(t, err)
		got, hit := cache.Get(account)
		assert.True(t, hit)
		assert.Equal(t, want, got)
	})
}
