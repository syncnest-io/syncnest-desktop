package main

import (
	"embed"
	"log"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"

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

//go:embed frontend/public/brand/syncnest-mark.png
var menuBarIcon []byte

func previewAssetHandler(assetFiles http.Handler, resolve func(string) (string, bool)) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if !strings.HasPrefix(request.URL.Path, drive.VideoPreviewPathPrefix) {
			assetFiles.ServeHTTP(response, request)
			return
		}
		token := strings.TrimPrefix(request.URL.Path, drive.VideoPreviewPathPrefix)
		if len(token) != 32 || strings.Contains(token, "/") {
			http.NotFound(response, request)
			return
		}
		path, ok := resolve(token)
		if !ok {
			http.NotFound(response, request)
			return
		}
		response.Header().Set("Cache-Control", "private, max-age=300")
		http.ServeFile(response, request, path)
	})
}

func main() {
	injector := do.New()
	if err := config.Init(injector); err != nil {
		log.Fatalf("configure application: %v", err)
	}
	appConfig, err := do.Invoke[config.AppConfig](injector)
	if err != nil {
		log.Fatalf("configure application: %v", err)
	}
	var driveService drive.Service
	assetFiles := application.AssetFileServerFS(assets)
	assetHandler := previewAssetHandler(assetFiles, func(token string) (string, bool) {
		if driveService == nil {
			return "", false
		}
		return driveService.ResolveVideoPreview(token)
	})
	app := application.New(application.Options{
		Name:        appConfig.Name,
		Description: appConfig.Description,
		Assets: application.AssetOptions{
			Handler: assetHandler,
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	do.ProvideValue(injector, app)
	auth.Init(injector)
	do.Provide(injector, func(i do.Injector) (drive.Credentials, error) {
		return do.Invoke[*auth.AuthService](i)
	})
	driveservice.Init(injector)
	driveService, err = do.Invoke[drive.Service](injector)
	if err != nil {
		log.Fatalf("configure drive service: %v", err)
	}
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
			// macOS uses the native drag area. The matching frontend drag
			// regions are disabled there to avoid starting a second drag through
			// the asynchronous Wails bridge for the same mouse gesture.
			InvisibleTitleBarHeight: 52,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(246, 247, 249),
		URL:              "/",
		EnableFileDrop:   true,
	})

	var quitting atomic.Bool
	var menuBarVisible atomic.Bool
	menuBarVisible.Store(true)
	showWindow := func() {
		// Restore the Dock icon before showing the window so the app is a
		// regular foreground app again when it returns from the menu bar.
		setDockIconVisible(true)
		window.UnMinimise()
		window.Show()
		window.Focus()
	}
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if quitting.Load() {
			return
		}
		window.Hide()
		event.Cancel()
		// Closing the window only hides it to the menu bar. Hide the Dock icon
		// as well, unless the user turned the menu bar icon off; otherwise the
		// app would be unreachable while still running.
		if menuBarVisible.Load() {
			setDockIconVisible(false)
		}
	})

	menuBar := app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		menuBar.SetTemplateIcon(menuBarIcon)
	} else {
		menuBar.SetIcon(menuBarIcon)
	}
	menuBar.SetIconPosition(application.NSImageOnly)
	menuBar.SetTooltip(appConfig.Name)
	menuBar.OnClick(func() {
		showWindow()
	})
	menu := app.Menu.New()
	menu.Add("打开 SyncNest").OnClick(func(ctx *application.Context) {
		showWindow()
	})
	menu.Add("设置").OnClick(func(ctx *application.Context) {
		showWindow()
		app.Event.Emit("syncnest:open-settings", nil)
	})
	menu.AddSeparator()
	autoSyncItem := menu.AddCheckbox("自动同步", false)
	autoSyncItem.OnClick(func(ctx *application.Context) {
		enabled := ctx.IsChecked()
		if driveService != nil {
			driveService.SetAutoSyncEnabled(enabled)
		}
		app.Event.Emit("syncnest:auto-sync-toggled", enabled)
	})
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(ctx *application.Context) {
		quitting.Store(true)
		app.Quit()
	})
	menuBar.SetMenu(menu)

	systemService := transport.NewSystemService(func(visible bool) {
		menuBarVisible.Store(visible)
		if visible {
			menuBar.Show()
			return
		}
		menuBar.Hide()
	}, func(enabled bool) {
		autoSyncItem.SetChecked(enabled)
	})
	app.RegisterService(application.NewService(systemService))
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
