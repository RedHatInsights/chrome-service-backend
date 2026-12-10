package models

// ApiDocs stores the last successfully published aggregate as a single row.
type ApiDocs struct {
	ID      uint   `gorm:"primaryKey;autoIncrement:false"`
	Content string `gorm:"type:text;not null"`
}
