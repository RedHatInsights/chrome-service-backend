package service

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestApiDocsRefreshOrdering(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ordering.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ApiDocs{}))
	older, err := StartApiDocsRefresh(db)
	require.NoError(t, err)
	newer, err := StartApiDocsRefresh(db)
	require.NoError(t, err)
	assert.Greater(t, newer, older)
	newDocs := ApiDocs{"new": {{URL: "/new", Spec: json.RawMessage(`{}`)}}}
	oldDocs := ApiDocs{"old": {{URL: "/old", Spec: json.RawMessage(`{}`)}}}
	require.NoError(t, PublishApiDocs(db, newDocs, newer))
	assert.ErrorIs(t, PublishApiDocs(db, oldDocs, older), ErrStaleApiDocsRefresh)
	assert.ErrorIs(t, PublishApiDocs(db, oldDocs, newer), ErrStaleApiDocsRefresh)
	got, err := LoadApiDocs(db)
	require.NoError(t, err)
	assert.Equal(t, newDocs, got)
	var row models.ApiDocs
	require.NoError(t, db.First(&row, 1).Error)
	assert.Equal(t, uint(1), row.ID)
	assert.False(t, row.CreatedAt.IsZero())
	assert.False(t, row.UpdatedAt.IsZero())
	assert.False(t, row.DeletedAt.Valid)

	// A failed newer refresh must not prevent an older successful refresh.
	third, err := StartApiDocsRefresh(db)
	require.NoError(t, err)
	_, err = StartApiDocsRefresh(db)
	require.NoError(t, err)
	require.NoError(t, PublishApiDocs(db, oldDocs, third))
	got, err = LoadApiDocs(db)
	require.NoError(t, err)
	assert.Equal(t, oldDocs, got)
	require.NoError(t, db.Delete(&row).Error)
	_, err = StartApiDocsRefresh(db)
	assert.ErrorContains(t, err, "deleted")
	got, err = LoadApiDocs(db)
	require.NoError(t, err)
	assert.Empty(t, got)
}
