package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/abroudoux/todown/internal/config"
	"github.com/abroudoux/todown/internal/core"
	"github.com/abroudoux/todown/internal/opensubtitles"
)

// subsCmd adds the missing FR/EN subtitles to finished films' mkv.
func subsCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: todown subs <film.mkv>...")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c := core.New(config.Load(), nil)
	c.Logf = func(format string, args ...any) { fmt.Printf(format+"\n", args...) }
	code := 0
	for _, a := range args {
		path, _ := filepath.Abs(a)
		err := c.AddSubtitles(ctx, path)
		var quota *opensubtitles.QuotaError
		switch {
		case err == nil:
		case errors.Is(err, core.ErrNoNewSubtitles):
			fmt.Printf("  %s\n", warnStyle.Render(err.Error()))
		case errors.As(err, &quota):
			fmt.Fprintf(os.Stderr, "%s %s: %v\n", errStyle.Render("✗"), filepath.Base(path), quota)
			return 3 // the next films would hit it too
		default:
			fmt.Fprintf(os.Stderr, "%s %s: %v\n", errStyle.Render("✗"), filepath.Base(path), err)
			code = 1
		}
		if ctx.Err() != nil {
			return 1
		}
	}
	return code
}
