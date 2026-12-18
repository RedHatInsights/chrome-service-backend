package service

import (
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/stretchr/testify/require"
)

func TestAddVisitedBundleReadAfterWrite(t *testing.T) {
	previousCache := util.UsersCache
	util.InitUserIdentitiesCache()
	t.Cleanup(func() { util.UsersCache = previousCache })
	user, err := CreateIdentity(t.Name(), false)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, database.DB.Unscoped().Delete(&user).Error) })
	before, err := GetVisitedBundles(user)
	require.NoError(t, err)
	require.NotContains(t, before, "insights")

	_, err = AddVisitedBundle(user, "insights")
	require.NoError(t, err)

	var persisted models.UserIdentity
	require.NoError(t, database.DB.First(&persisted, user.ID).Error)
	persistedBundles, err := GetVisitedBundles(persisted)
	require.NoError(t, err)
	require.True(t, persistedBundles["insights"], "the write should persist the visited bundle")

	got, err := CreateIdentity(user.AccountId, false)
	require.NoError(t, err)
	bundles, err := GetVisitedBundles(got)
	require.NoError(t, err)
	require.True(t, bundles["insights"], "the next identity read should see the visited bundle without bypassing the cache")
}
