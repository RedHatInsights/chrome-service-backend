package service

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ApiDocEntry struct {
	URL          string          `json:"url"`
	BundleLabels []string        `json:"bundleLabels"`
	Spec         json.RawMessage `json:"spec"`
}

type ApiDocs map[string][]ApiDocEntry

var ErrStaleApiDocsRefresh = errors.New("API docs refresh is older than the published snapshot")

// StartApiDocsRefresh allocates an ordering token atomically in the shared DB.
func StartApiDocsRefresh(db *gorm.DB) (uint64, error) {
	row := models.ApiDocs{BaseModel: models.BaseModel{ID: 1}, Content: "{}", NextRefreshID: 1}
	result := db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"next_refresh_id": gorm.Expr("api_docs.next_refresh_id + 1"),
		}),
		Where: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "api_docs.deleted_at IS NULL"}}},
	}, clause.Returning{}).Create(&row)
	if result.Error != nil {
		return 0, result.Error
	}
	if result.RowsAffected != 1 {
		return 0, errors.New("API docs snapshot is deleted")
	}
	return row.NextRefreshID, nil
}

// PublishApiDocs atomically replaces the shared snapshot after a successful refresh.
func PublishApiDocs(db *gorm.DB, docs ApiDocs, refreshID uint64) error {
	if len(docs) == 0 {
		return errors.New("refusing to publish empty API docs")
	}
	if refreshID == 0 {
		return errors.New("invalid API docs refresh ID")
	}
	content, err := json.Marshal(docs)
	if err != nil {
		return fmt.Errorf("marshal API docs: %w", err)
	}
	result := db.Model(&models.ApiDocs{}).
		Where("id = ? AND published_refresh_id < ? AND next_refresh_id >= ?", 1, refreshID, refreshID).
		Updates(map[string]interface{}{"content": string(content), "published_refresh_id": refreshID})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrStaleApiDocsRefresh
	}
	return nil
}

func LoadApiDocsJSON(db *gorm.DB) (string, error) {
	var row models.ApiDocs
	if err := db.First(&row, 1).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "{}", nil
		}
		return "", err
	}
	return row.Content, nil
}

func LoadApiDocs(db *gorm.DB) (ApiDocs, error) {
	content, err := LoadApiDocsJSON(db)
	if err != nil {
		return nil, err
	}
	var docs ApiDocs
	if err := json.Unmarshal([]byte(content), &docs); err != nil {
		return nil, fmt.Errorf("parse API docs: %w", err)
	}
	return docs, nil
}
