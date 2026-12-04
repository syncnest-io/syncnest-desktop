package dao

import (
	"context"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
)

type AppMetadataDao struct {
	*db.BaseDAO[model.AppMetadataRecord, model.AppMetadataRecordFilter]
}

var _ drive.AppMetadataDAO = (*AppMetadataDao)(nil)

func NewAppMetadataDao(i do.Injector) (drive.AppMetadataDAO, error) {
	dbConn, err := do.Invoke[*gorm.DB](i)
	if err != nil {
		return nil, err
	}
	return newAppMetadataDao(dbConn), nil
}

func newAppMetadataDao(dbConn *gorm.DB) *AppMetadataDao {
	return &AppMetadataDao{
		BaseDAO: db.NewBaseDAO[model.AppMetadataRecord, model.AppMetadataRecordFilter](dbConn),
	}
}

func (d *AppMetadataDao) Value(key string) (string, bool, error) {
	record, err := d.FindOne(context.Background(), &model.AppMetadataRecordFilter{Key: db.Eq(key)})
	if db.IsRecordNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return record.Value, true, nil
}

func (d *AppMetadataDao) Set(key, value string) error {
	return d.Save(context.Background(), &model.AppMetadataRecord{Key: key, Value: value})
}
