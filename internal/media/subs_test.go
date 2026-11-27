package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// Adding a track in place keeps the existing one (Remux onto its source).
func TestExtractAndAddSubtitleInPlace(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	dir := t.TempDir()
	fr, en := filepath.Join(dir, "fr.srt"), filepath.Join(dir, "en.srt")
	os.WriteFile(fr, []byte("1\n00:00:00,500 --> 00:00:01,500\nBonjour\n"), 0o644)
	os.WriteFile(en, []byte("1\n00:00:00,500 --> 00:00:01,500\nHello\n"), 0o644)
	mkv := filepath.Join(dir, "film.mkv")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=160x120",
		"-f", "lavfi", "-i", "sine=d=2", "-i", fr, "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "mpeg4", "-c:a", "aac", "-c:s", "srt", "-metadata:s:s:0", "language=fre", mkv).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	if l, err := SubtitleLanguages(mkv); err != nil || !slices.Equal(l, []string{"fre"}) {
		t.Fatalf("pistes %q %v", l, err)
	}
	kept := filepath.Join(dir, "kept.srt")
	if err := ExtractSubtitle(mkv, 0, kept); err != nil {
		t.Fatal(err)
	}
	tracks := []Track{{Path: kept, Language: "fre", Title: "Français", Default: true}, {Path: en, Language: "eng", Title: "English"}}
	if err := Remux(mkv, tracks, mkv); err != nil {
		t.Fatal(err)
	}
	if l, err := SubtitleLanguages(mkv); err != nil || !slices.Equal(l, []string{"fre", "eng"}) {
		t.Fatalf("pistes après ajout %q %v", l, err)
	}
}
