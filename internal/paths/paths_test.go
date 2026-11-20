package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// isolate points every directory lookup at a temp home.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("TODOWN_STATE_DIR", "")
	return home
}

func TestStateDirHonoursEnv(t *testing.T) {
	isolate(t)
	x := filepath.Join(t.TempDir(), "x")
	t.Setenv("TODOWN_STATE_DIR", x)
	if got := StateDir(); got != x {
		t.Fatalf("StateDir() = %q, want %q", got, x)
	}
}

func TestMigrateLegacyMovesOnce(t *testing.T) {
	home := isolate(t)
	// On linux the new state dir is the legacy one: force a distinct target.
	state := filepath.Join(home, "newstate", "todown")
	t.Setenv("TODOWN_STATE_DIR", state)

	legacy := filepath.Join(home, ".local", "state", "todown")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "jobs.json"), []byte("[]"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := MigrateLegacy(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, "jobs.json")); err != nil {
		t.Fatalf("jobs.json not moved: %v", err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy dir still there: %v", err)
	}

	// Second call: legacy is back but state exists, nothing must change.
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "other"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigrateLegacy(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(legacy, "other")); err != nil {
		t.Fatalf("second call touched legacy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "other")); err == nil {
		t.Fatal("second call moved files again")
	}
}

func TestSameDiskSameDir(t *testing.T) {
	if !SameDisk(t.TempDir(), t.TempDir()) {
		t.Fatal("two temp dirs should share a disk")
	}
}

func TestFreeBytes(t *testing.T) {
	if n := FreeBytes(t.TempDir()); n <= 0 {
		t.Fatalf("FreeBytes = %d, want > 0", n)
	}
	if n := FreeBytes(filepath.Join(t.TempDir(), "missing")); n != -1 {
		t.Fatalf("FreeBytes(missing) = %d, want -1", n)
	}
}

func TestDerivedDirs(t *testing.T) {
	isolate(t)
	if got, want := ToolsDir(), filepath.Join(DataDir(), "tools"); got != want {
		t.Fatalf("ToolsDir = %q, want %q", got, want)
	}
	if got, want := DownloadsDir(), filepath.Join(DataDir(), "downloads"); got != want {
		t.Fatalf("DownloadsDir = %q, want %q", got, want)
	}
	t.Setenv("TODOWN_DOWNLOAD_DIR", "/dl")
	if got := DownloadsDir(); got != "/dl" {
		t.Fatalf("DownloadsDir override = %q", got)
	}
}

func TestVideosDir(t *testing.T) {
	home := isolate(t)
	t.Setenv("XDG_VIDEOS_DIR", "")
	want := map[string]string{
		"darwin":  filepath.Join(home, "Movies"),
		"windows": filepath.Join(home, "Videos"),
		"linux":   filepath.Join(home, "Videos"),
	}[runtime.GOOS]
	if want == "" {
		want = filepath.Join(home, "Videos")
	}
	if got := VideosDir(); got != want {
		t.Fatalf("VideosDir() = %q, want %q", got, want)
	}
	if runtime.GOOS == "linux" {
		x := filepath.Join(home, "Vidéos")
		t.Setenv("XDG_VIDEOS_DIR", x)
		if got := VideosDir(); got != x {
			t.Fatalf("VideosDir() avec XDG_VIDEOS_DIR = %q, want %q", got, x)
		}
	}
}
