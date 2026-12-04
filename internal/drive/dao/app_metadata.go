package dao

import (
	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	"github.com/syncnest-io/syncnest-desktop/internal/drive/model"
	"github.com/syncnest-io/syncnest-desktop/pkg/db"
	"gorm.io/gorm"
)

type AppMetadataDao struct {
	*db.BaseDAO[model.AppMetadata, model.AppMetadataFilter]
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
		BaseDAO: db.NewBaseDAO[model.AppMetadata, model.AppMetadataFilter](dbConn),
	}
}
