package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManualInstallPerOS(t *testing.T) {
	for goos, want := range map[string]string{"windows": "winget install Gyan.FFmpeg", "darwin": "brew install ffmpeg", "linux": "apt install ffmpeg"} {
		if got := ManualInstall(goos); !strings.HasSuffix(got.Command, want) || got.Steps == "" || !strings.Contains(got.After, "Réessayer") {
			t.Errorf("%s: %q", goos, got)
		}
	}
}

func TestFindWinget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	if _, ok := findWinget("ffmpeg.exe"); ok {
		t.Fatal("trouvé dans un dossier vide")
	}
	bin := filepath.Join(dir, "Microsoft", "WinGet", "Packages", "Gyan.FFmpeg_Microsoft.Winget.Source_8wekyb3d8bbwe", "ffmpeg-7.1-full_build", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(bin, "ffmpeg.exe"), nil, 0o755)
	if p, ok := findWinget("ffmpeg.exe"); !ok || p != filepath.Join(bin, "ffmpeg.exe") {
		t.Fatalf("%q %v", p, ok)
	}
}
