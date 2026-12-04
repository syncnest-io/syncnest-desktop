package main

import (
	"embed"
	"log"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/auth"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	driveservice "github.com/syncnest-io/syncnest-desktop/internal/drive/service"
	"github.com/syncnest-io/syncnest-desktop/internal/transport"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := application.New(application.Options{
		Name:        "SyncNest",
		Description: "A simple desktop folder sync client",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	injector := do.New()
	do.ProvideValue(injector, app)
	auth.Init(injector)
	do.Provide(injector, func(i do.Injector) (drive.Credentials, error) {
		return do.Invoke[*auth.AuthService](i)
	})
	if err := driveservice.Init(injector); err != nil {
		log.Fatalf("configure drive services: %v", err)
	}
	transport.Init(injector)
	update.Init(injector)

	authService, err := do.Invoke[*auth.AuthService](injector)
	if err != nil {
		log.Fatalf("configure auth service: %v", err)
	}
	folderService, err := do.Invoke[*transport.FolderService](injector)
	if err != nil {
		log.Fatalf("configure local database: %v", err)
	}
	updateService, err := do.Invoke[*update.UpdateService](injector)
	if err != nil {
		log.Fatalf("configure updater: %v", err)
	}
	app.RegisterService(application.NewService(authService))
	app.RegisterService(application.NewService(folderService))
	app.RegisterService(application.NewService(updateService))

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "SyncNest",
		Width:     1080,
		Height:    700,
		MinWidth:  760,
		MinHeight: 520,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 52,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(246, 247, 249),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
