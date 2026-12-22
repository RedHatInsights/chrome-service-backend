package util

import (
	"sync"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/rest/models"
)

type CacheEntry struct {
	ExpireAt time.Time
	Identity models.UserIdentity
}

type UserIdentityCache struct {
	Identities   map[string]CacheEntry
	pendingLoads map[string]*int
	sync.Mutex
}

func (c *UserIdentityCache) Get(accountId string) (models.UserIdentity, bool) {
	// Lock the cache to prevent out of sync operations
	c.Lock()
	defer c.Unlock()
	return c.getLocked(accountId)
}

func (c *UserIdentityCache) getLocked(accountId string) (models.UserIdentity, bool) {
	entry, ok := c.Identities[accountId]
	if !ok {
		return models.UserIdentity{}, false
	}
	if entry.ExpireAt.Before(time.Now()) {
		delete(c.Identities, accountId)
		return models.UserIdentity{}, false
	}
	return entry.Identity, true
}

func (c *UserIdentityCache) Set(accountId string, identity models.UserIdentity) {
	c.Lock()
	defer c.Unlock()
	c.setLocked(accountId, identity)
}

func (c *UserIdentityCache) setLocked(accountId string, identity models.UserIdentity) {
	c.Identities[accountId] = CacheEntry{
		/**
		* Fairly short cache time is OK
		* Mainly we are looking to speed up burst traffic for a single user
		* Typically on session start where we get about 3-4 hits per user per session
		 */
		ExpireAt: time.Now().Add(time.Second * 30),
		Identity: identity,
	}
}

// GetOrLoad fills the cache only if no successful write invalidated the load
// while it was reading the database. Loads for unrelated accounts are unaffected.
func (c *UserIdentityCache) GetOrLoad(accountId string, skipCache bool, load func() (models.UserIdentity, error)) (identity models.UserIdentity, err error) {
	c.Lock()
	if !skipCache {
		if cached, ok := c.getLocked(accountId); ok {
			c.Unlock()
			return cached, nil
		}
	}
	if c.pendingLoads == nil {
		c.pendingLoads = make(map[string]*int)
	}
	generation := c.pendingLoads[accountId]
	if generation == nil {
		generation = new(int)
		c.pendingLoads[accountId] = generation
	}
	(*generation)++
	c.Unlock()

	loaded := false
	defer func() {
		c.Lock()
		defer c.Unlock()
		if c.pendingLoads[accountId] != generation {
			return // The write invalidated this generation, even if a new load finished.
		}
		(*generation)--
		if *generation == 0 {
			delete(c.pendingLoads, accountId)
		}
		if err == nil && loaded {
			c.setLocked(accountId, identity)
		}
	}()
	identity, err = load()
	loaded = true
	return identity, err
}

func (c *UserIdentityCache) Delete(accountId string) {
	c.Lock()
	defer c.Unlock()

	delete(c.Identities, accountId)
	delete(c.pendingLoads, accountId)
}

var UsersCache *UserIdentityCache

func InitUserIdentitiesCache() {
	UsersCache = &UserIdentityCache{Identities: make(map[string]CacheEntry)}
}
