package model

import "github.com/syncnest-io/syncnest-desktop/pkg/db"

type AppMetadataRecord struct {
	Key   string `gorm:"column:key;primaryKey"`
	Value string `gorm:"column:value"`
}

func (AppMetadataRecord) TableName() string { return "app_metadata" }

type AppMetadataRecordFilter struct {
	Key db.F[string]
}
