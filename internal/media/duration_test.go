package media

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/abroudoux/todown/internal/paths"
)

// fakeProbe installs a fake ffprobe printing out in todown's tools folder.
func fakeProbe(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("script shell")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	dir := paths.ToolsDir()
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDurationReadsFFprobe(t *testing.T) {
	fakeProbe(t, `echo 7040.4`)
	if got, want := Duration("film.mkv"), 7040400*time.Millisecond; got != want {
		t.Fatalf("Duration = %v, want %v", got, want)
	}
}

func TestDurationUnknown(t *testing.T) {
	fakeProbe(t, `echo N/A`)
	if got := Duration("film.mkv"); got != 0 {
		t.Fatalf("Duration = %v, want 0", got)
	}
	fakeProbe(t, `exit 1`)
	if got := Duration("film.mkv"); got != 0 {
		t.Fatalf("Duration = %v, want 0", got)
	}
}
