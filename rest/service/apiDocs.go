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

// PublishApiDocs atomically replaces the shared snapshot after a successful refresh.
func PublishApiDocs(db *gorm.DB, docs ApiDocs) error {
	if len(docs) == 0 {
		return errors.New("refusing to publish empty API docs")
	}
	content, err := json.Marshal(docs)
	if err != nil {
		return fmt.Errorf("marshal API docs: %w", err)
	}
	row := models.ApiDocs{ID: 1, Content: string(content)}
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"content"})}).Create(&row).Error
}

func LoadApiDocs(db *gorm.DB) (ApiDocs, error) {
	var row models.ApiDocs
	if err := db.First(&row, 1).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ApiDocs{}, nil
		}
		return nil, err
	}
	var docs ApiDocs
	if err := json.Unmarshal([]byte(row.Content), &docs); err != nil {
		return nil, fmt.Errorf("parse API docs: %w", err)
	}
	return docs, nil
}
