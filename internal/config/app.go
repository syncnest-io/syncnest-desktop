package config

const (
	ApplicationName        = "SyncNest"
	ApplicationDescription = "A simple desktop folder sync client"
	ProductIdentifier      = "io.syncnest.desktop"
)

type AppConfig struct {
	Name              string
	Description       string
	ProductIdentifier string
}

func defaultAppConfig() AppConfig {
	return AppConfig{
		Name:              ApplicationName,
		Description:       ApplicationDescription,
		ProductIdentifier: ProductIdentifier,
	}
}
