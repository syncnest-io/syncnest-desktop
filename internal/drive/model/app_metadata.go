package model

import "github.com/syncnest-io/syncnest-desktop/pkg/db"

type AppMetadata struct {
	Key   string `gorm:"column:key;primaryKey"`
	Value string `gorm:"column:value"`
}

func (AppMetadata) TableName() string { return "app_metadata" }

type AppMetadataFilter struct {
	Key db.F[string]
}
