package main

import (
	"embed"
	"log"

	"github.com/syncnest-io/syncnest-desktop/internal/services"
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
	authService := services.NewAuthService()
	folderService, err := services.NewFolderService(app, authService)
	if err != nil {
		log.Fatalf("configure local database: %v", err)
	}
	updateService, err := services.NewUpdateService(app)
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
