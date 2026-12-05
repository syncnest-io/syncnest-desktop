package main

import (
	"embed"
	"log"

	"github.com/samber/do/v2"
	"github.com/syncnest-io/syncnest-desktop/internal/auth"
	"github.com/syncnest-io/syncnest-desktop/internal/config"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	driveservice "github.com/syncnest-io/syncnest-desktop/internal/drive/service"
	"github.com/syncnest-io/syncnest-desktop/internal/transport"
	"github.com/syncnest-io/syncnest-desktop/internal/update"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	injector := do.New()
	if err := config.Init(injector); err != nil {
		log.Fatalf("configure application: %v", err)
	}
	appConfig, err := do.Invoke[config.AppConfig](injector)
	if err != nil {
		log.Fatalf("configure application: %v", err)
	}
	app := application.New(application.Options{
		Name:        appConfig.Name,
		Description: appConfig.Description,
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	do.ProvideValue(injector, app)
	auth.Init(injector)
	do.Provide(injector, func(i do.Injector) (drive.Credentials, error) {
		return do.Invoke[*auth.AuthService](i)
	})
	driveservice.Init(injector)
	update.Init(injector)
	transport.Init(injector)

	authService, err := do.Invoke[*transport.AuthService](injector)
	if err != nil {
		log.Fatalf("configure auth service: %v", err)
	}
	folderService, err := do.Invoke[*transport.FolderService](injector)
	if err != nil {
		log.Fatalf("configure local database: %v", err)
	}
	updateService, err := do.Invoke[*transport.UpdateService](injector)
	if err != nil {
		log.Fatalf("configure updater: %v", err)
	}
	app.RegisterService(application.NewService(authService))
	app.RegisterService(application.NewService(folderService))
	app.RegisterService(application.NewService(updateService))

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     appConfig.Name,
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
		EnableFileDrop:   true,
	})
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		details := event.Context().DropTargetDetails()
		if details == nil {
			return
		}
		rootPath := details.Attributes["data-root-path"]
		destinationPath := details.Attributes["data-destination-path"]
		files := event.Context().DroppedFiles()
		if rootPath == "" || destinationPath == "" || len(files) == 0 {
			return
		}
		app.Event.Emit("syncnest:external-files-dropped", map[string]any{
			"rootPath":        rootPath,
			"destinationPath": destinationPath,
			"files":           files,
		})
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
