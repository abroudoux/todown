// Command todown is the desktop app of todown (Wails) and, in the same
// binary, its command line: the app is a client of the todown host, which
// it starts as « todown __serve » from its own executable.
package main

import (
	"context"
	"embed"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/abroudoux/todown/internal/cli"
	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/deeplink"
	"github.com/abroudoux/todown/internal/migrate"
	"github.com/abroudoux/todown/internal/update"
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
	application.RegisterEvent[application.Void](LinkEvent)
	application.RegisterEvent[UpdateOffer](UpdateOfferEvent)
	application.RegisterEvent[UpdateProgress](UpdateProgressEvent)
}

// QuitLabel is the tray's « Quitter ». Quitting closes the app only: the
// host finishes the downloads and conversions in progress, then stops by
// itself once idle (5 minutes), so the label says the truth.
const QuitLabel = "Quitter (les téléchargements en cours continuent)"

func main() {
	// One binary: with arguments it is the todown command line (the host
	// runs as « todown __serve »), without it is the app. A todown link or a
	// .torrent file (Windows, Linux: the OS passes it as argument) opens the
	// app on it.
	startLink := findLink(os.Args[1:], "")
	if args := cliArgs(os.Args[1:]); startLink == "" && len(args) > 0 {
		os.Exit(cli.Run(args))
	}
	// Built from its sources and they changed: rebuild, open the new one.
	if selfUpdate() {
		return
	}
	// The host is this same binary (client.HostExe empty). An older host (or
	// a dev build) is replaced by this one; a newer one is kept.
	client.RequireVersion = version.Version
	// An older todown (CLI, launchd agents) is taken over once, in the
	// background, before the host is reached (onboarding included). When the
	// old state cannot be moved, the host is not started: the app shows why.
	mig := newMigration(migrate.Run)
	mig.start()

	var app *application.App
	// todown links: declared to the OS (Windows, Linux) at each launch, so
	// they follow the app if it moves; received at launch, from a second
	// instance or as an Apple event (macOS).
	links := &linkInbox{}
	if exe, err := os.Executable(); err == nil {
		// What a previous update left behind (the old app, the old exe):
		// the old exe goes once the old host, which runs it, is stopped.
		go func() {
			for i := 0; i < 60 && !update.CleanOld(exe); i++ {
				time.Sleep(2 * time.Second)
			}
		}()
		go func() {
			if err := deeplink.Register(exe); err != nil {
				log.Printf("liens todown:// non déclarés : %v", err)
			}
		}()
	}
	var showMainWindow func()
	updatesService := NewUpdates(
		func(name string, data any) { app.Event.Emit(name, data) },
		func(path string) error { return app.Browser.OpenFile(path) },
		func() {
			if showMainWindow != nil {
				application.InvokeAsync(showMainWindow)
			}
		},
		func() {
			// The new version starts once this process is gone: never
			// linger after an update.
			go func() {
				time.Sleep(5 * time.Second)
				os.Exit(0)
			}()
			app.Quit()
		},
	)
	host := &sharedHost{before: mig.wait}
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
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(setupService),
			application.NewService(todownService),
			application.NewService(updatesService),
		},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		// One app at a time: launching it again (a todown link on Windows or
		// Linux, the CLI without arguments) brings the window of the running
		// one, with the link.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.todown.app",
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				if l := findLink(d.Args, d.WorkingDir); l != "" {
					links.put(l)
				} else if showMainWindow != nil {
					application.InvokeAsync(showMainWindow)
				}
			},
		},
		Mac: application.MacOptions{
			// Closing the window keeps todown in the menu bar.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
	})
	setupService.autostart = app.Autostart
	setupService.holdHost = host.hold
	setupService.quit = func() { app.Quit() }
	setupService.migration = mig
	todownService.migration = mig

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
	showMainWindow = showMain
	links.notify = func() {
		application.InvokeAsync(func() { showMain(); app.Event.Emit(LinkEvent) })
	}
	todownService.links = links
	app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
		links.put(e.Context().URL())
	})
	// « Ouvrir avec todown » on a .torrent file (macOS: an Apple event, the
	// Info.plist declaring the type).
	app.Event.OnApplicationEvent(events.Common.ApplicationOpenedWithFile, func(e *application.ApplicationEvent) {
		links.put(e.Context().Filename())
	})
	if startLink != "" {
		links.put(startLink)
	}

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
		tray.SetTemplateIcon(trayTemplateIcon)
	} else {
		tray.SetIcon(trayIcon)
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
	go updatesService.watch(ctx, UpdateFirstCheck, UpdateCheckEvery)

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

// findLink returns the todown link or, failing that, the .torrent file
// among args ("" when none); a relative path is taken from dir (the second
// instance's working folder), or from this process's when dir is "".
func findLink(args []string, dir string) string {
	if l := deeplink.Find(args); l != "" {
		return l
	}
	if dir != "" {
		abs := make([]string, len(args))
		for i, a := range args {
			abs[i] = a
			if !filepath.IsAbs(a) && !strings.Contains(a, ":") {
				abs[i] = filepath.Join(dir, a)
			}
		}
		args = abs
	}
	return deeplink.FindTorrent(args)
}

// cliArgs returns the command-line arguments, without those macOS adds when
// it opens an app (-psn_…, or -NSDocumentRevisionsDebugMode YES from Xcode)
// and without a .torrent file opened with the app.
func cliArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case strings.HasPrefix(a, "-psn_"):
		case strings.HasPrefix(a, "-NS") || strings.HasPrefix(a, "-Apple"):
			i++ // its value
		case deeplink.FindTorrent([]string{a}) != "":
			// A .torrent opened with the app: for the app, not a command.
		default:
			out = append(out, a)
		}
	}
	return out
}
