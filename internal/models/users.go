package models

type User struct {
	Id           uint   `gorm:"primaryKey" json:"id"`
	Name         string `gorm:"not null" json:"name"`
	Email        string `gorm:"unique" json:"email"`
	HashPassword string `gorm:"not null" json:"-"`
}
