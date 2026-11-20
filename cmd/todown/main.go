// todown: give it a Letterboxd film link, it fetches the matching YTS torrent,
// downloads it, then builds an MKV with synced FR/EN subtitles. The work is
// done by internal/core; this is its command-line interface.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/jobs"
	"github.com/abroudoux/todown/internal/letterboxd"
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

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "finish":
			os.Exit(finishCmd(os.Args[2:]))
		case "status", "st":
			os.Exit(statusCmd())
		case "watch":
			if err := startWatcher(); err != nil {
				fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
				os.Exit(1)
			}
			fmt.Println(okStyle.Render("●") + " suivi en arrière-plan actif (todown status pour voir l'avancement)")
			os.Exit(0)
		case "__watch":
			os.Exit(watchCmd())
		case "clean":
			os.Exit(cleanCmd())
		case "retry":
			os.Exit(retryCmd())
		case "install":
			os.Exit(installCmd())
		case "uninstall":
			os.Exit(uninstallCmd())
		case "list", "lists":
			os.Exit(listCmd(os.Args[2:]))
		case "config":
			os.Exit(configCmd(os.Args[2:]))
		case "json":
			os.Exit(jsonCmd(os.Args[2:]))
		}
	}
	os.Exit(downloadCmd(os.Args[1:]))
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
	fs.BoolVar(&o.wait, "w", false, "attendre la fin au premier plan avec une barre de progression (au lieu de l'arrière-plan)")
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
  todown uninstall         retire la relance auto
  todown finish [-imdb tt0133093] [-o dossier] <fichier-ou-dossier-du-film>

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
  OPENSUBTITLES_API_KEY    clé API OpenSubtitles (sinon celle de l'app)
  OPENSUBTITLES_USERNAME   identifiant OpenSubtitles (sinon celui du trousseau)
  OPENSUBTITLES_PASSWORD   mot de passe OpenSubtitles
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

	client := &http.Client{Timeout: 30 * time.Second}
	api := yts.New(client)

	failed := 0
	for _, link := range fs.Args() {
		if err := download(ctx, client, api, link, o); err != nil {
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

func download(ctx context.Context, client *http.Client, api *yts.Client, link string, o downloadOpts) error {
	film, err := letterboxd.Fetch(client, link)
	if err != nil {
		return err
	}
	fmt.Printf("→ %s", film)
	if film.IMDbID != "" {
		fmt.Printf(" [%s]", film.IMDbID)
	}
	fmt.Println()

	movie, err := api.Find(film.Title, film.Year, film.IMDbID)
	if err != nil {
		return err
	}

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

	if o.wait {
		release, ok, err := jobs.TryLockWatcher()
		if err != nil {
			return err
		}
		if ok {
			err := downloadAndWait(ctx, api, &film, movie, t, o)
			release()
			// What is left (this film after Ctrl+C, other queued films) goes
			// on in the background.
			if hasPending() {
				if werr := startWatcher(); werr != nil && err == nil {
					err = werr
				}
			}
			if ctx.Err() != nil {
				return errors.New("le téléchargement continue en arrière-plan (todown status pour voir l'avancement)")
			}
			return err
		}
		fmt.Printf("%s un suivi tourne déjà en arrière-plan: le film lui est confié\n", warnStyle.Render("!"))
	}

	c, done, err := openCore(false, true)
	if err != nil {
		return err
	}
	defer done()
	c.UploadKBps = o.upload
	j, err := c.Start(api, &film, movie, t, o.outDir)
	if err != nil {
		return err
	}
	fmt.Printf("%s téléchargement demandé: %s\n", okStyle.Render("▶"), j.Name)
	if err := startWatcher(); err != nil {
		return err
	}
	fmt.Printf("%s suivi en arrière-plan: le .mkv sous-titré sera créé à la fin du téléchargement\n  %s\n",
		okStyle.Render("●"), dimStyle.Render("todown status pour voir l'avancement · journal: "+jobs.LogPath()))
	return nil
}

// downloadAndWait hosts the engine in this process (the caller holds the
// watcher lock), shows the progress and makes the mkv at the end.
func downloadAndWait(ctx context.Context, api *yts.Client, film *letterboxd.Film, movie *yts.Movie, t *yts.Torrent, o downloadOpts) error {
	c, done, err := openCore(true, true)
	if err != nil {
		return err
	}
	defer done()
	c.UploadKBps = o.upload
	j, err := c.Start(api, film, movie, t, o.outDir)
	if err != nil {
		return err
	}
	fmt.Printf("%s téléchargement démarré: %s\n", okStyle.Render("▶"), j.Name)
	if _, err := waitForDownload(ctx, c.Engine(), j.Hash); err != nil {
		return err
	}
	_, err = c.FinishNow(ctx, j.Hash)
	return err
}

func hasPending() bool {
	list, _ := jobs.List()
	for _, j := range list {
		if j.State == jobs.Pending || j.State == jobs.Running || j.State == jobs.Removing {
			return true
		}
	}
	return false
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
		if err := config.SetFilmsDir(args[1]); err != nil {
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
		return 0
	}
	fmt.Fprintln(os.Stderr, "Usage: todown config [films-dir <dossier> | engine embedded|transmission]")
	return 2
}
