// todown: give it a Letterboxd film link, it fetches the matching YTS torrent,
// downloads it with Transmission, then builds an MKV with synced EN/FR subtitles.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"

	"github.com/abroudoux/todown/internal/config"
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
	detach  bool
	wait    bool
	seed    bool
	upload  int
}

func downloadCmd(args []string) int {
	fs := flag.NewFlagSet("todown", flag.ExitOnError)
	var o downloadOpts
	fs.StringVar(&o.quality, "q", "", "qualité voulue sans menu interactif: 720p, 1080p, 1080p.x265, 2160p, 3D, ou best")
	fs.StringVar(&o.outDir, "o", defaultOutDir(), "dossier où enregistrer le .torrent et le film final")
	fs.BoolVar(&o.noStart, "n", false, "ne pas envoyer à Transmission (juste le .torrent)")
	fs.BoolVar(&o.detach, "d", false, "envoyer à Transmission seulement (pas de mkv ni sous-titres)")
	fs.BoolVar(&o.wait, "w", false, "attendre la fin au premier plan avec une barre de progression (au lieu de l'arrière-plan)")
	fs.BoolVar(&o.seed, "seed", false, "continuer à partager après le téléchargement (sinon arrêt dès la fin et suppression des fichiers bruts une fois le .mkv créé)")
	fs.IntVar(&o.upload, "up", defaultUploadKBps, "envoi max pendant le téléchargement, en Ko/s (0 = illimité; ignoré avec -seed)")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, `Usage:
  todown [-q qualité] [-o dossier] [-n] [-d] [-w] [-seed] [-up Ko/s] <lien-letterboxd>...
  todown status            films suivis et avancement
  todown config [films-dir <dossier>]   dossier par défaut des films
  todown list <lien>       télécharge d'un coup tous les films d'une liste Letterboxd
  todown list              films de listes qui n'ont pas pu être téléchargés
  todown watch             relance le suivi en arrière-plan
  todown retry             relance les films en échec
  todown clean             retire les films terminés/en échec de la liste
  todown install           relance auto du suivi par launchd (session + toutes les 30 min)
  todown uninstall         retire la relance auto
  todown finish [-imdb tt0133093] [-o dossier] <fichier-ou-dossier-du-film>

Un processus en arrière-plan attend la fin du téléchargement (même plusieurs
jours, terminal fermé), puis crée <dossier>/<Titre (Année)>/<Titre (Année)>.mkv
avec les sous-titres FR et EN synchronisés (OpenSubtitles + ffsubsync).

Par défaut, pas de partage: l'envoi est limité pendant le téléchargement,
le torrent s'arrête dès qu'il est complet et ses fichiers bruts sont supprimés
une fois le .mkv créé. -seed garde le partage illimité et les fichiers bruts.

Options:
`)
		fs.PrintDefaults()
		fmt.Fprintf(os.Stderr, `
Variables d'environnement:
  OPENSUBTITLES_API_KEY    clé API OpenSubtitles (obligatoire pour les sous-titres)
  OPENSUBTITLES_USERNAME   identifiant OpenSubtitles (recommandé: plus de téléchargements/jour)
  OPENSUBTITLES_PASSWORD   mot de passe OpenSubtitles
  TRANSMISSION_URL         défaut: %s
  TRANSMISSION_USER / TRANSMISSION_PASS   si l'accès à distance demande un mot de passe
`, transmission.DefaultURL)
	}
	fs.Parse(args)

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

	tr := newTransmission()
	res, err := addTorrent(tr, api, movie, t, o.outDir)
	if err != nil {
		return err
	}
	hash := res.Hash
	if hash == "" {
		hash = strings.ToLower(t.Hash)
	}
	if err := tr.SetSeeding(hash, o.seed, o.upload); err != nil {
		fmt.Printf("%s réglage du partage impossible: %v\n", warnStyle.Render("!"), err)
	}
	if res.Duplicate {
		fmt.Printf("%s déjà présent dans Transmission: %s\n", okStyle.Render("="), res.Name)
	} else {
		fmt.Printf("%s téléchargement démarré dans Transmission: %s\n", okStyle.Render("▶"), res.Name)
	}
	if o.detach {
		return nil
	}

	imdb := movie.IMDbCode
	if imdb == "" {
		imdb = film.IMDbID
	}
	j := job{Title: movie.Title, Year: movie.Year, IMDbID: imdb, OutDir: o.outDir, Seed: o.seed}

	if o.wait {
		st, err := waitForDownload(ctx, tr, hash)
		if err != nil {
			return err
		}
		j.Source = st.Path()
		if err := finish(ctx, j); err != nil {
			return err
		}
		if msg := dropRaw(tr, hash, j.Seed); msg != "" {
			fmt.Printf("  %s\n", dimStyle.Render(msg))
		}
		return nil
	}

	if err := jobs.Add(jobs.Job{Hash: hash, Title: j.Title, Year: j.Year, IMDbID: j.IMDbID, OutDir: j.OutDir, Seed: j.Seed}); err != nil {
		return err
	}
	if err := startWatcher(); err != nil {
		return err
	}
	fmt.Printf("%s suivi en arrière-plan: le .mkv sous-titré sera créé à la fin du téléchargement\n  %s\n",
		okStyle.Render("●"), dimStyle.Render("todown status pour voir l'avancement · journal: "+jobs.LogPath()))
	return nil
}

// defaultUploadKBps caps the upload while downloading when not seeding.
const defaultUploadKBps = 20

// dropRaw removes a finished torrent and its raw files from Transmission once
// the mkv exists, unless the film is kept for seeding. It returns what was done.
func dropRaw(tr *transmission.Client, hash string, seed bool) string {
	if seed {
		return "fichiers bruts conservés: Transmission continue à partager"
	}
	if err := tr.Remove(hash, true); err != nil {
		return "fichiers bruts non supprimés: " + err.Error()
	}
	return "torrent arrêté et fichiers bruts supprimés (seul le .mkv reste)"
}

func newTransmission() *transmission.Client {
	rpcURL := os.Getenv("TRANSMISSION_URL")
	if rpcURL == "" {
		rpcURL = transmission.DefaultURL
	}
	tr := transmission.New(&http.Client{Timeout: 10 * time.Second}, rpcURL)
	tr.User = os.Getenv("TRANSMISSION_USER")
	tr.Password = os.Getenv("TRANSMISSION_PASS")
	return tr
}

// downloadsDir is where Transmission writes the raw files of films going to
// outDir: a hidden folder out of the films folder, removed once the mkv is
// made. By default ~/.local/share/todown/downloads; when outDir is on another
// disk (an external drive), <outDir>/.todown-downloads, so the download fills
// that disk and not the Mac's. TODOWN_DOWNLOAD_DIR overrides it.
func downloadsDir(outDir string) string {
	if d := os.Getenv("TODOWN_DOWNLOAD_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	def := filepath.Join(home, ".local", "share", "todown", "downloads")
	if outDir == "" || sameDisk(outDir, home) {
		return def
	}
	return filepath.Join(outDir, ".todown-downloads")
}

// disk identifies the volume of path (or of its nearest existing parent).
func disk(path string) (uint64, bool) {
	for p := path; ; p = filepath.Dir(p) {
		var st syscall.Stat_t
		if err := syscall.Stat(p, &st); err == nil {
			return uint64(st.Dev), true
		}
		if p == filepath.Dir(p) {
			return 0, false
		}
	}
}

func sameDisk(a, b string) bool {
	da, oka := disk(a)
	db, okb := disk(b)
	return !oka || !okb || da == db
}

// addTorrent sends t to transmission-daemon (headless, no UI). It uses the
// .torrent file, fetched in memory and never written to disk, or the magnet
// link when the file cannot be fetched (e.g. the YTS domain is blocked by the
// ISP): only the info hash is needed. If the daemon does not answer, it
// starts the Homebrew service and retries for a few seconds.
//
// outDir is where the film will go: the raw files are downloaded on its disk.
func addTorrent(tr *transmission.Client, api *yts.Client, movie *yts.Movie, t *yts.Torrent, outDir string) (transmission.AddResult, error) {
	dir := downloadsDir(outDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return transmission.AddResult{}, err
	}
	add := func() (transmission.AddResult, error) { return tr.AddMagnet(yts.Magnet(movie, t), dir) }
	if data, err := api.FetchTorrent(t); err == nil {
		add = func() (transmission.AddResult, error) { return tr.AddMetainfo(data, dir) }
	}

	res, err := add()
	if !errors.Is(err, transmission.ErrUnreachable) {
		return res, err
	}
	if err := startDaemon(); err != nil {
		return res, fmt.Errorf("%w; démarrage de transmission-daemon impossible: %v", transmission.ErrUnreachable, err)
	}
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		time.Sleep(500 * time.Millisecond)
		if res, err = add(); !errors.Is(err, transmission.ErrUnreachable) {
			return res, err
		}
	}
	return res, fmt.Errorf("%w: transmission-daemon ne répond pas (journal: /opt/homebrew/var/transmission/transmission-daemon.log)", err)
}

// startDaemon starts transmission-daemon through `brew services`.
func startDaemon() error {
	brew, err := exec.LookPath("brew")
	if err != nil {
		brew = "/opt/homebrew/bin/brew"
	}
	out, err := exec.Command(brew, "services", "start", "transmission-cli").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v %s (installe-le avec: brew install transmission-cli)", err, strings.TrimSpace(string(out)))
	}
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
	if best, err := yts.Pick(movie.Torrents, "1080p"); err == nil {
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
		return 0
	case len(args) == 2 && args[0] == "films-dir":
		if err := config.SetFilmsDir(args[1]); err != nil {
			fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
			return 1
		}
		fmt.Printf("%s dossier des films: %s\n", okStyle.Render("✓"), defaultOutDir())
		return 0
	}
	fmt.Fprintln(os.Stderr, "Usage: todown config [films-dir <dossier>]")
	return 2
}
