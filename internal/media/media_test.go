package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func makeVideo(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg absent")
	}
	v := filepath.Join(dir, "Film (2001) [1080p] [YTS]", "Film.2001.1080p.mp4")
	os.MkdirAll(filepath.Dir(v), 0o755)
	out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=5:size=320x240:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=5",
		"-c:v", "libx264", "-c:a", "aac", "-shortest", v).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	// A sample file that must be ignored by FindVideo.
	os.WriteFile(filepath.Join(filepath.Dir(v), "sample.mp4"), []byte("x"), 0o644)
	return v
}

func TestFindVideoAndRemux(t *testing.T) {
	dir := t.TempDir()
	v := makeVideo(t, dir)

	got, err := FindVideo(filepath.Dir(v))
	if err != nil || got != v {
		t.Fatalf("FindVideo = %q, %v; want %q", got, err, v)
	}

	fr := filepath.Join(dir, "fr.srt")
	en := filepath.Join(dir, "en.srt")
	os.WriteFile(fr, []byte("1\n00:00:01,000 --> 00:00:02,000\nBonjour é à ç\n"), 0o644)
	os.WriteFile(en, []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), 0o644)

	out := filepath.Join(dir, "out.mkv")
	err = Remux(v, []Track{
		{Path: fr, Language: "fre", Title: "Français", Default: true},
		{Path: en, Language: "eng", Title: "English"},
	}, out)
	if err != nil {
		t.Fatal(err)
	}

	probe, err := exec.Command("ffprobe", "-v", "error", "-show_entries",
		"stream=codec_type,codec_name:stream_tags=language,title:stream_disposition=default",
		"-of", "compact", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	p := string(probe)
	t.Log("\n" + p)
	for _, want := range []string{"codec_type=video", "codec_type=audio", "tag:language=fre", "tag:language=eng", "tag:title=Français"} {
		if !strings.Contains(p, want) {
			t.Errorf("mkv sans %q", want)
		}
	}
	if _, err := os.Stat(out + ".part.mkv"); err == nil {
		t.Error("fichier temporaire laissé")
	}
}
