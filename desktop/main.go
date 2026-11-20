// Command todown-desktop is the desktop app of todown (Wails). It is a
// client of the todown host (todown __serve), which it starts from the
// todown program shipped next to it.
package main

import (
	"context"
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/version"
)

//go:embed all:frontend/dist
var assets embed.FS

func init() {
	application.RegisterEvent[Progress](ProgressEvent)
}

func main() {
	// The host is the todown program shipped with the app, never the app
	// itself.
	// A host of another version (an older todown still running) is
	// replaced by the one shipped with this app.
	client.RequireVersion = version.Version
	if exe, err := client.BundledHost(); err == nil {
		client.HostExe = exe
	} else {
		client.StartHost = func() error { return err }
	}

	var app *application.App
	setupService := NewSetup(
		func(name string, data any) { app.Event.Emit(name, data) },
		func(title, start string) (string, error) {
			d := app.Dialog.OpenFile().
				CanChooseFiles(false).
				CanChooseDirectories(true).
				CanCreateDirectories(true).
				SetTitle(title).
				SetButtonText("Choisir")
			if start != "" {
				d.SetDirectory(start)
			}
			return d.PromptForSingleSelection()
		},
	)

	app = application.New(application.Options{
		Name:        "todown",
		Description: "Télécharge les films d'une liste Letterboxd, avec sous-titres.",
		Services:    []application.Service{application.NewService(setupService)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "todown",
		Width:            640,
		Height:           520,
		MinWidth:         560,
		MinHeight:        460,
		BackgroundColour: application.NewRGB(255, 255, 255),
		URL:              "/",
		Mac: application.MacWindow{
			// The interface is light only for now.
			Appearance: application.NSAppearanceNameAqua,
		},
		Windows: application.WindowsWindow{Theme: application.Light},
	})

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go setupService.keepAlive(ctx, PingEvery)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
