package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
)

func finishCmd(args []string) int {
	fs := flag.NewFlagSet("todown finish", flag.ExitOnError)
	imdb := fs.String("imdb", "", "identifiant IMDb du film (ex: tt0133093), sinon déduit du nom du dossier")
	outDir := fs.String("o", defaultOutDir(), "dossier où créer le film final")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: todown finish [-imdb tt0133093] [-o dossier] <fichier-ou-dossier-du-film>\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}

	src, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	title, year := core.TitleFromPath(src)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	c := core.New(config.Load(), nil)
	c.Logf = func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	if _, err := c.Finish(ctx, core.Film{Title: title, Year: year, IMDbID: *imdb, Source: src, OutDir: *outDir}); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", errStyle.Render("✗"), err)
		return 1
	}
	return 0
}

func firstLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}
