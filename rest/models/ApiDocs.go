package models

// ApiDocs stores the last successfully published aggregate as a single row.
type ApiDocs struct {
	BaseModel
	Content            string `gorm:"type:text;not null"`
	NextRefreshID      uint64 `gorm:"not null;default:0"`
	PublishedRefreshID uint64 `gorm:"not null;default:0"`
}
