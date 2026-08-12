package models

import "time"

type Image struct {
	Id           uint      `gorm:"primaryKey" json:"id"`
	UserEmail    string    `gorm:"index;not null" json:"user_email"`
	Key          string    `gorm:"uniqueIndex;not null" json:"key"`
	OriginalName string    `json:"original_name"`
	ContentType  string    `json:"content_type"`
	Size         int64     `json:"size"`
	CreatedAt    time.Time `json:"created_at"`
}
