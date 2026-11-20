//go:build live

package subsync

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Calibration on real films with well-synced embedded subtitles. The films
// are only read; tracks are extracted into t.TempDir().
//
//	go test -tags live -run Live -v ./internal/subsync/

const liveFFmpeg = "/opt/homebrew/bin/ffmpeg"

var liveFilms = []struct{ name, path string }{
	{"A", "/Volumes/LaCie/films/directors/sydney pollack/(1972) Jeremiah Johnson - 1h56.mkv"},
	{"B", "/Volumes/LaCie/films/directors/sydney pollack/(1975) Three Days of the Condor - 2h.mkv"},
}

func extractTrack(t *testing.T, video, lang string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), lang+".srt")
	cmd := exec.Command(liveFFmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-i", video, "-map", "0:s:m:language:"+lang, "-c:s", "srt", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("extraction %s: %v\n%s", lang, err, b)
	}
	return out
}

func TestLiveCalibration(t *testing.T) {
	for _, f := range liveFilms {
		if _, err := os.Stat(f.path); err != nil {
			t.Skipf("film %s absent: %v", f.name, err)
		}
	}
	ctx := context.Background()
	tracks := map[string]map[string]string{} // film → lang → srt path

	for _, f := range liveFilms {
		start := time.Now()
		energy, err := audioEnergy(ctx, liveFFmpeg, f.path)
		if err != nil {
			t.Fatal(err)
		}
		v := voice(energy)
		t.Logf("%s: audio en %v", f.name, time.Since(start))
		tracks[f.name] = map[string]string{}
		for _, lang := range []string{"eng", "fre"} {
			srt := extractTrack(t, f.path, lang)
			tracks[f.name][lang] = srt
			truth := readCues(t, srt)
			for _, shift := range []time.Duration{3 * time.Second, -2500 * time.Millisecond} {
				shifted, err := parseSRT(renderSRT(truth, 1, shift))
				if err != nil {
					t.Fatal(err)
				}
				res, ok := align(v, shifted)
				t.Logf("MATCH %s %s %+v: ok=%v offset=%v ratio=%v score=%.3f prominence=%.2f peakRatio=%.3f",
					f.name, lang, shift, ok, res.Offset, res.Ratio, res.Score, res.Prominence, res.PeakRatio)
				if !ok || res.Ratio != 1 || (res.Offset+shift).Abs() > 150*time.Millisecond {
					t.Errorf("%s %s %v: non recalé", f.name, lang, shift)
				}
			}
		}
	}

	// Subtitles of one film on the audio of the other must be kept as is.
	for _, c := range []struct{ audio, subs, lang string }{
		{"A", "B", "eng"}, {"B", "A", "eng"}, {"A", "B", "fre"}, {"B", "A", "fre"},
	} {
		video := liveFilms[0].path
		if c.audio == "B" {
			video = liveFilms[1].path
		}
		in := tracks[c.subs][c.lang]
		out := filepath.Join(t.TempDir(), "out.srt")
		start := time.Now()
		res, err := Sync(ctx, liveFFmpeg, video, in, out)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("MISMATCH audio %s, sous-titres %s %s: score=%.3f prominence=%.2f peakRatio=%.3f (%v)",
			c.audio, c.subs, c.lang, res.Score, res.Prominence, res.PeakRatio, time.Since(start))
		a, _ := os.ReadFile(in)
		b, _ := os.ReadFile(out)
		if res.Score != 0 || !bytes.Equal(a, b) {
			t.Errorf("audio %s / sous-titres %s %s: devraient être gardés tels quels", c.audio, c.subs, c.lang)
		}
	}
}
