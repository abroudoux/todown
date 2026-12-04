// Package cli is the command line of todown: give it a Letterboxd film
// link, it fetches the matching YTS torrent, downloads it, then builds an
// MKV with synced FR/EN subtitles. The work is done by internal/core. The
// todown CLI and the desktop app (one binary) both run it.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"github.com/abroudoux/todown/internal/archive"
	"github.com/abroudoux/todown/internal/client"
	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
	"github.com/abroudoux/todown/internal/migrate"
	"github.com/abroudoux/todown/internal/transmission"
	"github.com/abroudoux/todown/internal/yts"
)

var (
	okStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("10")).Bold(true)
	warnStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("11")).Bold(true)
	errStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Bold(true)
	dimStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

// defaultOutDir is the default folder of the films (~/films unless changed
// with todown config films-dir or in the app settings).
func defaultOutDir() string { return config.FilmsDir() }

// Run runs the todown command line with args (without the program name)
// and returns the exit code.
func Run(args []string) int {
	if !migrateFirst(args) {
		return 1
	}
	if len(args) > 0 {
		switch args[0] {
		case "finish":
			return finishCmd(args[1:])
		case "status", "st":
			return statusCmd()
		case "watch":
			return watchCmd()
		case "__serve", "__watch": // __watch: launchd agents of older versions
			return serveCmd()
		case "clean":
			return cleanCmd()
		case "retry":
			return retryCmd()
		case "subs":
			return subsCmd(args[1:])
		case "install":
			return installCmd()
		case "uninstall":
			return uninstallCmd()
		case "list", "lists":
			return listCmd(args[1:])
		case "config":
			return configCmd(args[1:])
		case "json":
			return jsonCmd(args[1:])
		}
	}
	return downloadCmd(args)
}

type downloadOpts struct {
	quality string
	outDir  string
	noStart bool
	wait    bool
	upload  int
}

func downloadCmd(args []string) int {
	fs := flag.NewFlagSet("todown", flag.ExitOnError)
	var o downloadOpts
	fs.StringVar(&o.quality, "q", "", "qualité voulue sans menu interactif: 720p, 1080p, 1080p.x265, 2160p, 3D, ou best")
	fs.StringVar(&o.outDir, "o", defaultOutDir(), "dossier où enregistrer le .torrent et le film final")
	fs.BoolVar(&o.noStart, "n", false, "ne pas télécharger (juste le .torrent)")
	fs.BoolVar(&o.wait, "w", false, "attendre la fin avec une barre de progression (Ctrl+C: le téléchargement continue en arrière-plan)")
	fs.IntVar(&o.upload, "up", core.DefaultUploadKBps, "envoi max pendant le téléchargement, en Ko/s (0 = illimité)")
	var seed, detachOnly bool
	fs.BoolVar(&seed, "seed", false, "obsolète, sans effet: todown ne partage jamais après le téléchargement")
	fs.BoolVar(&detachOnly, "d", false, "obsolète, sans effet: le .mkv est toujours créé à la fin")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `Usage:
  todown [-q qualité] [-o dossier] [-n] [-w] [-up Ko/s] <lien-letterboxd>...
  todown status            films suivis et avancement
  todown config [films-dir <dossier> | engine embedded|transmission]
                           dossier par défaut des films, moteur de téléchargement
  todown list <lien>       télécharge d'un coup tous les films d'une liste Letterboxd
  todown list              films de listes qui n'ont pas pu être téléchargés
  todown watch             relance le suivi en arrière-plan
  todown retry             relance les films en échec
  todown clean             retire les films terminés/en échec de la liste
  todown install           relance auto du suivi par launchd (macOS: session + toutes les 30 min)
  todown uninstall         désinstalle todown (garde les films)
  todown finish [-imdb tt0133093] [-o dossier] <fichier-ou-dossier-du-film>
  todown subs <film.mkv>...
                           ajoute à un film terminé les sous-titres FR/EN qui manquent

Un processus en arrière-plan attend la fin du téléchargement (même plusieurs
jours, terminal fermé), puis crée <dossier>/(Année) Titre - 1h57.mkv avec les
sous-titres FR et EN synchronisés (OpenSubtitles, calés sur l'audio).

Pas de partage: l'envoi est limité pendant le téléchargement, le torrent
s'arrête dès qu'il est complet et ses fichiers bruts sont supprimés une fois
le .mkv créé.

Options:
`)
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, `
Variables d'environnement:
  TRANSMISSION_URL         moteur Transmission seulement, défaut: %s
  TRANSMISSION_USER / TRANSMISSION_PASS   si l'accès à distance demande un mot de passe
`, transmission.DefaultURL)
	}
	fs.Parse(args)
	if seed {
		fmt.Fprintf(os.Stderr, "%s -seed est obsolète et sans effet: todown ne partage jamais après le téléchargement\n", warnStyle.Render("!"))
	}
	if detachOnly {
		fmt.Fprintf(os.Stderr, "%s -d est obsolète et sans effet: le .mkv sous-titré est toujours créé à la fin\n", warnStyle.Render("!"))
	}

	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	hc := &http.Client{Timeout: 30 * time.Second}
	api := yts.New(hc)

	failed := 0
	for _, link := range fs.Args() {
		if err := download(ctx, hc, api, link, o); err != nil {
			fmt.Fprintf(os.Stderr, "%s %s: %v\n", errStyle.Render("✗"), link, err)
			failed++
		}
		if ctx.Err() != nil {
			break
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func download(ctx context.Context, hc *http.Client, api *yts.Client, link string, o downloadOpts) error {
	film, err := letterboxd.Fetch(hc, link)
	if err != nil {
		return err
	}
	fmt.Printf("→ %s", film)
	if film.IMDbID != "" {
		fmt.Printf(" [%s]", film.IMDbID)
	}
	fmt.Println()

	hash := ""
	movie, err := api.Find(film.Title, film.Year, film.IMDbID)
	if errors.Is(err, yts.ErrNotFound) {
		// YTS has nothing: Internet Archive (-q does not apply there).
		ia, msg, aerr := archiveFind(ctx, hc, film)
		if aerr != nil {
			return aerr
		}
		fmt.Println(okStyle.Render("✓") + " " + msg)
		hash = ia
		if o.noStart {
			fmt.Printf("  %s\n", dimStyle.Render(archive.TorrentURL(strings.TrimPrefix(ia, core.ArchivePrefix))))
			return nil
		}
	} else if err != nil {
		return err
	} else {
		var t *yts.Torrent
		if o.quality != "" {
			t, err = yts.Pick(movie.Torrents, o.quality)
		} else {
			t, err = choose(movie)
		}
		if err != nil {
			return err
		}

		fmt.Printf("%s %s %s (%s, %d seeds)\n", okStyle.Render("✓"), t.Quality, t.Type, t.Size, t.Seeds)

		if o.noStart {
			if path, err := api.Download(movie, t, o.outDir); err == nil {
				fmt.Printf("  %s\n", path)
			} else {
				fmt.Printf("  %s %v\n", warnStyle.Render("!"), err)
			}
			fmt.Printf("  %s\n", dimStyle.Render(yts.Magnet(movie, t)))
			return nil
		}
		hash = t.Hash
	}

	if err := ensureEngine(); err != nil {
		return err
	}
	cl, err := client.Connect(ctx)
	if err != nil {
		return err
	}
	j, err := cl.Add(ctx, link, hash, client.AddOptions{OutDir: o.outDir, UploadKBps: &o.upload})
	if err != nil {
		return err
	}
	fmt.Printf("%s téléchargement demandé: %s\n", okStyle.Render("▶"), j.Name)
	if o.wait {
		err := waitForFilm(ctx, cl, j.Hash)
		if ctx.Err() != nil {
			return errors.New("le téléchargement continue en arrière-plan (todown status pour voir l'avancement)")
		}
		return err
	}
	fmt.Printf("%s suivi en arrière-plan: le .mkv sous-titré sera créé à la fin du téléchargement\n  %s\n",
		okStyle.Render("●"), dimStyle.Render("todown status pour voir l'avancement · journal: "+jobs.LogPath()))
	return nil
}

// choose shows an interactive picker listing every torrent of the movie.
func choose(movie *yts.Movie) (*yts.Torrent, error) {
	if len(movie.Torrents) == 0 {
		return nil, fmt.Errorf("aucun torrent disponible pour ce film")
	}

	opts := make([]huh.Option[int], len(movie.Torrents))
	for i, t := range movie.Torrents {
		label := fmt.Sprintf("%-10s %-7s %-5s %10s   ▲ %-4d ▼ %d",
			t.Quality, t.Type, t.Codec, t.Size, t.Seeds, t.Peers)
		opts[i] = huh.NewOption(label, i)
	}

	idx := 0
	if best, err := yts.Pick(movie.Torrents, "best"); err == nil {
		for i := range movie.Torrents {
			if &movie.Torrents[i] == best {
				idx = i
			}
		}
	}

	err := huh.NewSelect[int]().
		Title(movie.TitleLong).
		Description("Choisis le torrent à télécharger").
		Options(opts...).
		Value(&idx).
		Run()
	if err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return nil, fmt.Errorf("annulé")
		}
		return nil, err
	}
	return &movie.Torrents[idx], nil
}

func configCmd(args []string) int {
	switch {
	case len(args) == 0:
		fmt.Printf("films-dir  %s\n", defaultOutDir())
		fmt.Printf("engine     %s\n", config.Load().EngineName())
		return 0
	case len(args) == 2 && args[0] == "films-dir":
		// Through the host when it runs, so it uses the new folder at once.
		var err error
		if cl, derr := client.Dial(context.Background()); derr == nil {
			_, err = cl.SetFilmsDir(context.Background(), args[1])
		} else {
			err = config.SetFilmsDir(args[1])
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		fmt.Printf("%s dossier des films: %s\n", okStyle.Render("✓"), defaultOutDir())
		return 0
	case len(args) == 2 && args[0] == "engine" && (args[1] == config.EngineEmbedded || args[1] == config.EngineTransmission):
		c := config.Load()
		c.Engine = args[1]
		if err := config.Save(c); err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		fmt.Printf("%s moteur de téléchargement: %s\n", okStyle.Render("✓"), args[1])
		if _, err := client.Dial(context.Background()); err == nil {
			fmt.Println(dimStyle.Render("  pris en compte au prochain démarrage de l'hôte (il s'arrête seul une fois inactif)"))
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "Usage: todown config [films-dir <dossier> | engine embedded|transmission]")
	return 2
}

// migrateFirst takes over the installation of an older todown (once), before
// anything creates the new state folder. The host logs to todown.log; the
// other commands print to the terminal. It returns false when the command
// must not go on (the old state could not be moved).
func migrateFirst(args []string) bool {
	if len(args) == 0 || args[0] == "-h" || args[0] == "-help" || args[0] == "--help" || args[0] == "help" {
		return true
	}
	serve := args[0] == "__serve" || args[0] == "__watch"
	logf := func(format string, a ...any) {
		if serve {
			logLine(format, a...)
		}
	}
	progress := func(msg string) {
		if serve {
			logLine("%s", msg)
		} else {
			fmt.Fprintln(os.Stderr, dimStyle.Render(msg))
		}
	}
	res, err := migrate.Run(logf, progress)
	if err != nil {
		if serve {
			logLine("erreur: migration: %v", err)
		} else {
			fmt.Fprintf(os.Stderr, "%s migration de l'ancienne installation: %v\n", errStyle.Render("✗"), err)
		}
		return false
	}
	// The host logs the warnings through logf.
	if !serve {
		reportMigration(os.Stderr, res)
	}
	return true
}

// reportMigration prints what the migration did and, each time there are
// some, its warnings (on stderr: stdout may be JSON).
func reportMigration(w io.Writer, res migrate.Result) {
	if res.Migrated {
		fmt.Fprintf(w, "%s ancienne installation de todown reprise\n", okStyle.Render("✓"))
	}
	for _, m := range res.Warnings {
		fmt.Fprintf(w, "%s %s\n", warnStyle.Render("!"), m)
	}
}
