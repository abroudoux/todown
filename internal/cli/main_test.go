package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/abroudoux/todown/internal/migrate"
)

func TestReportMigrationShowsWarningsEvenWhenNothingMigrated(t *testing.T) {
	var b bytes.Buffer
	reportMigration(&b, migrate.Result{Warnings: []string{migrate.ConflictWarning("/old", "/new")}})
	out := b.String()
	if !strings.Contains(out, "Une ancienne installation de todown existe encore dans /old") || strings.Contains(out, "reprise\n") {
		t.Fatalf("sortie = %q", out)
	}
	b.Reset()
	reportMigration(&b, migrate.Result{})
	if b.Len() != 0 {
		t.Fatalf("rien attendu, got %q", b.String())
	}
}

func TestRunUninstallAsksConfirmation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("TODOWN_STATE_DIR", t.TempDir())
	var stopped, ran int
	stop := func() error { stopped++; return nil }
	run := func(string) []error { ran++; return nil }

	var out, errw bytes.Buffer
	if code := runUninstall(strings.NewReader("non\n"), &out, &errw, "/x/todown", stop, run); code == 0 || stopped+ran != 0 {
		t.Fatalf("code = %d, stopped = %d, ran = %d", code, stopped, ran)
	}
	if !strings.Contains(out.String(), "Tes films (.mkv) et leur dossier sont gardés.") {
		t.Fatalf("out = %q", out.String())
	}

	out.Reset()
	if code := runUninstall(strings.NewReader("oui\n"), &out, &errw, "/x/todown", stop, run); code != 0 || stopped != 1 || ran != 1 {
		t.Fatalf("code = %d, stopped = %d, ran = %d, err = %q", code, stopped, ran, errw.String())
	}

	// A failed stop (film being converted) removes nothing.
	stopped, ran = 0, 0
	failStop := func() error {
		return errors.New("Un film est en cours de conversion : réessaie dans quelques minutes.")
	}
	if code := runUninstall(strings.NewReader("oui\n"), &out, &errw, "/x/todown", failStop, run); code == 0 || ran != 0 {
		t.Fatalf("code = %d, ran = %d", code, ran)
	}
}
