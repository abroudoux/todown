// Command todown-desktop is the desktop app of todown (Wails). It is a
// client of the todown host (todown __serve), which it starts from the
// todown program shipped next to it.
package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/icons"

	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/migrate"
	"github.com/abroudoux/todown/internal/version"
)

//go:embed all:frontend/dist
var assets embed.FS

// Events from the menus to the main window.
const (
	MenuAddEvent    = "menu:add"
	MenuDeleteEvent = "menu:delete-selection"
)

func init() {
	application.RegisterEvent[Progress](ProgressEvent)
	application.RegisterEvent[application.Void](MenuAddEvent)
	application.RegisterEvent[application.Void](MenuDeleteEvent)
}

// QuitLabel is the tray's « Quitter ». Quitting closes the app only: the
// host finishes the downloads and conversions in progress, then stops by
// itself once idle (5 minutes), so the label says the truth.
const QuitLabel = "Quitter (les téléchargements en cours continuent)"

func main() {
	// The host is the todown program shipped with the app, never the app
	// itself. An older host (or a dev build) is replaced by the one shipped
	// with this app; a newer one is kept.
	client.RequireVersion = version.Version
	if exe, err := client.BundledHost(); err == nil {
		client.HostExe = exe
	} else {
		client.StartHost = func() error { return err }
	}
	// An older todown (CLI, launchd agents) is taken over once, before the
	// host starts and before the onboarding reads the settings. When the old
	// state cannot be moved, the host is not started: the app shows why.
	if _, err := migrate.Run(log.Printf); err != nil {
		log.Printf("migration: %v", err)
		client.StartHost = func() error { return fmt.Errorf("migration de l'ancienne installation : %w", err) }
	}

	var app *application.App
	host := &sharedHost{}
	pickDir := func(title, start string) (string, error) {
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
	}
	setupService := NewSetup(
		func(ctx context.Context) (setupHost, error) { return host.get(ctx) },
		func(name string, data any) { app.Event.Emit(name, data) },
		pickDir,
		nil, // set below, once the app exists
	)
	todownService := NewTodown(
		func(ctx context.Context) (todownHost, error) { return host.get(ctx) },
		pickDir,
		func(path string) error { return app.Browser.OpenFile(path) },
	)

	app = application.New(application.Options{
		Name:        "todown",
		Description: "Télécharge les films d'une liste Letterboxd, avec sous-titres.",
		Services: []application.Service{
			application.NewService(setupService),
			application.NewService(todownService),
		},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Mac: application.MacOptions{
			// Closing the window keeps todown in the menu bar.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	setupService.autostart = app.Autostart

	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "todown",
		Width:            640,
		Height:           520,
		MinWidth:         560,
		MinHeight:        380,
		BackgroundColour: application.NewRGB(255, 255, 255),
		URL:              "/",
		Mac: application.MacWindow{
			// The interface is light only for now.
			Appearance: application.NSAppearanceNameAqua,
		},
		Windows: application.WindowsWindow{Theme: application.Light},
	})
	hideOnClose(win)
	showMain := func() { win.Show().Focus() }

	var settings *application.WebviewWindow
	showSettings := func() {
		if settings == nil {
			settings = app.Window.NewWithOptions(application.WebviewWindowOptions{
				Name:             "settings",
				Title:            "Réglages",
				Width:            520,
				Height:           600,
				MinWidth:         460,
				MinHeight:        420,
				BackgroundColour: application.NewRGB(245, 245, 247),
				URL:              "/settings.html",
				Mac:              application.MacWindow{Appearance: application.NSAppearanceNameAqua},
				Windows:          application.WindowsWindow{Theme: application.Light},
			})
			hideOnClose(settings)
		}
		settings.Show().Focus()
	}
	todownService.showSettings = func() { application.InvokeAsync(showSettings) }
	emit := func(name string) func(*application.Context) {
		return func(*application.Context) { showMain(); app.Event.Emit(name) }
	}

	// Menu bar (macOS), in French.
	if runtime.GOOS == "darwin" {
		menu := app.NewMenu()
		appMenu := menu.AddSubmenu("todown")
		appMenu.AddRole(application.About)
		appMenu.AddSeparator()
		appMenu.Add("Réglages…").SetAccelerator("CmdOrCtrl+,").OnClick(func(*application.Context) { showSettings() })
		appMenu.AddSeparator()
		appMenu.Add("Masquer todown").SetAccelerator("CmdOrCtrl+h").OnClick(func(*application.Context) { app.Hide() })
		appMenu.AddSeparator()
		appMenu.Add("Quitter todown").SetAccelerator("CmdOrCtrl+q").OnClick(func(*application.Context) { app.Quit() })

		file := menu.AddSubmenu("Fichier")
		file.Add("Ajouter un film ou une liste…").SetAccelerator("CmdOrCtrl+n").OnClick(emit(MenuAddEvent))
		file.Add("Ouvrir le dossier des films").OnClick(func(*application.Context) {
			go todownService.OpenFilmsDir(context.Background())
		})
		file.AddSeparator()
		file.Add("Fermer la fenêtre").SetAccelerator("CmdOrCtrl+w").OnClick(func(*application.Context) {
			if w := app.Window.Current(); w != nil {
				w.Hide()
			}
		})

		edit := menu.AddSubmenu("Édition")
		edit.Add("Annuler").SetRole(application.Undo).SetAccelerator("CmdOrCtrl+z")
		edit.Add("Rétablir").SetRole(application.Redo).SetAccelerator("CmdOrCtrl+Shift+z")
		edit.AddSeparator()
		edit.Add("Couper").SetRole(application.Cut).SetAccelerator("CmdOrCtrl+x")
		edit.Add("Copier").SetRole(application.Copy).SetAccelerator("CmdOrCtrl+c")
		edit.Add("Coller").SetRole(application.Paste).SetAccelerator("CmdOrCtrl+v")
		edit.Add("Tout sélectionner").SetRole(application.SelectAll).SetAccelerator("CmdOrCtrl+a")
		edit.AddSeparator()
		edit.Add("Retirer la sélection…").SetAccelerator("CmdOrCtrl+Backspace").OnClick(emit(MenuDeleteEvent))

		window := menu.AddSubmenu("Fenêtre")
		window.Add("Réduire").SetRole(application.Minimise).SetAccelerator("CmdOrCtrl+m")
		window.Add("Agrandir").SetRole(application.Zoom)
		window.AddSeparator()
		window.Add("todown").OnClick(func(*application.Context) { showMain() })
		app.Menu.Set(menu)
	}

	// Icon in the menu bar (notification area on Windows and Linux).
	tray := app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(icons.SystrayMacTemplate)
	} else {
		tray.SetIcon(icons.SystrayLight)
		tray.OnClick(showMain)
	}
	tray.SetTooltip("todown")
	trayMenu := app.NewMenu()
	trayMenu.Add("Ouvrir").OnClick(func(*application.Context) { showMain() })
	trayMenu.Add("Réglages…").OnClick(func(*application.Context) { showSettings() })
	trayMenu.AddSeparator()
	trayMenu.Add(QuitLabel).OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(trayMenu)

	// The Dock icon reopens the window.
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { showMain() })

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go setupService.keepAlive(ctx, PingEvery)
	// An engine chosen in the settings takes over as soon as the host is
	// idle, even with the window hidden.
	go todownService.watchEngine(ctx, PingEvery)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// hideOnClose hides w instead of closing it: todown stays in the menu bar.
func hideOnClose(w *application.WebviewWindow) {
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		e.Cancel()
		w.Hide()
	})
}
