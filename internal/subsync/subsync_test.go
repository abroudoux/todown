package subsync

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// span is a test cue in seconds.
type span struct{ start, end float64 }

// dialogue is an irregular pattern of lines spread over 60 s, so that only
// one alignment matches it well.
var dialogue = []span{
	{1.0, 2.2}, {3.1, 3.9}, {5.0, 7.0}, {8.4, 9.0}, {10.2, 11.7}, {13.0, 15.2},
	{16.1, 17.0}, {18.0, 19.7}, {21.3, 21.8}, {23.0, 25.4}, {26.7, 27.8}, {29.0, 29.7},
	{31.2, 33.1}, {34.5, 35.5}, {37.0, 39.1}, {40.3, 41.1}, {42.0, 43.3}, {44.9, 46.9},
	{48.2, 48.8}, {50.0, 51.6}, {52.8, 54.0}, {55.1, 57.1},
}

func needFFmpeg(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg absent: test ignoré")
	}
	return p
}

func ffmpegRun(t *testing.T, ffmpeg string, args ...string) {
	t.Helper()
	cmd := exec.Command(ffmpeg, append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
	}
}

// beepWAV generates with ffmpeg a 60 s mono WAV with a tone during each span
// and silence elsewhere.
func beepWAV(t *testing.T, ffmpeg string, spans []span) string {
	t.Helper()
	terms := make([]string, len(spans))
	for i, s := range spans {
		terms[i] = fmt.Sprintf("between(t,%.3f,%.3f)", s.start, s.end)
	}
	expr := fmt.Sprintf("0.5*sin(2*PI*440*t)*gt(%s,0)", strings.Join(terms, "+"))
	out := filepath.Join(t.TempDir(), "beeps.wav")
	ffmpegRun(t, ffmpeg, "-f", "lavfi", "-i", "aevalsrc=exprs='"+expr+"':s=16000:d=60", "-ac", "1", out)
	return out
}

func stamp(sec float64) string {
	ms := int64(math.Round(sec * 1000))
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// srtOf renders spans as an SRT, each time mapped through f.
func srtOf(spans []span, f func(float64) float64) string {
	var b strings.Builder
	for i, s := range spans {
		fmt.Fprintf(&b, "%d\n%s --> %s\nRéplique numéro %d\n- et sa suite <i>en italique</i>\n\n", i+1, stamp(f(s.start)), stamp(f(s.end)), i+1)
	}
	return b.String()
}

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func readCues(t *testing.T, path string) []cue {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cues, err := parseSRT(data)
	if err != nil {
		t.Fatal(err)
	}
	return cues
}

// checkAligned verifies every output cue is within tol of the original span.
func checkAligned(t *testing.T, got []cue, want []span, tol time.Duration) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d répliques, attendu %d", len(got), len(want))
	}
	var worst time.Duration
	for i, c := range got {
		for _, d := range []time.Duration{
			c.start - time.Duration(want[i].start*float64(time.Second)),
			c.end - time.Duration(want[i].end*float64(time.Second)),
		} {
			worst = max(worst, d.Abs())
		}
	}
	t.Logf("écart max: %v", worst)
	if worst > tol {
		t.Errorf("écart max %v > %v", worst, tol)
	}
}

func TestSyncFindsOffset(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	wav := beepWAV(t, ffmpeg, dialogue)
	in := writeFile(t, "in.srt", srtOf(dialogue, func(s float64) float64 { return s + 3 }))
	out := filepath.Join(t.TempDir(), "out.srt")

	res, err := Sync(context.Background(), ffmpeg, wav, in, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("résultat: %+v", res)
	if d := (res.Offset + 3*time.Second).Abs(); d > 100*time.Millisecond {
		t.Errorf("Offset = %v, attendu -3s ±0,1s", res.Offset)
	}
	if res.Ratio != 1 {
		t.Errorf("Ratio = %v, attendu 1", res.Ratio)
	}
	if res.Score <= 0 {
		t.Errorf("Score = %v, attendu > 0", res.Score)
	}
	checkAligned(t, readCues(t, out), dialogue, 100*time.Millisecond)
}

func TestSyncFindsOffsetEarly(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	wav := beepWAV(t, ffmpeg, dialogue)
	// Subtitles 3 s early: the first cue (1.0–2.2 s) falls before 0 and is
	// clamped to 00:00:00,000, so it cannot be recovered and is not checked.
	in := writeFile(t, "in.srt", srtOf(dialogue, func(s float64) float64 { return max(s-3, 0) }))
	out := filepath.Join(t.TempDir(), "out.srt")

	res, err := Sync(context.Background(), ffmpeg, wav, in, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("résultat: %+v", res)
	if d := (res.Offset - 3*time.Second).Abs(); d > 100*time.Millisecond {
		t.Errorf("Offset = %v, attendu +3s ±0,1s", res.Offset)
	}
	checkAligned(t, readCues(t, out)[1:], dialogue[1:], 100*time.Millisecond)
}

func TestSyncIgnoresAbsurdCues(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	wav := beepWAV(t, ffmpeg, dialogue)
	content := srtOf(dialogue, func(s float64) float64 { return s + 3 }) +
		"99\n00:00:00,000 --> 05:00:00,000\nréplique de 5 h\n\n" +
		"100\n00:00:40,000 --> 00:00:30,000\nfin avant le début\n\n"
	in := writeFile(t, "in.srt", content)
	out := filepath.Join(t.TempDir(), "out.srt")

	res, err := Sync(context.Background(), ffmpeg, wav, in, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("résultat: %+v", res)
	if d := (res.Offset + 3*time.Second).Abs(); d > 100*time.Millisecond {
		t.Errorf("Offset = %v, attendu -3s ±0,1s", res.Offset)
	}
	got := readCues(t, out)
	if len(got) != len(dialogue)+2 {
		t.Fatalf("%d répliques, attendu %d (les absurdes sont gardées dans la sortie)", len(got), len(dialogue)+2)
	}
	checkAligned(t, got[:len(dialogue)], dialogue, 100*time.Millisecond)
}

func TestSyncFindsFramerate(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	wav := beepWAV(t, ffmpeg, dialogue)
	stretch := 25 / 23.976
	in := writeFile(t, "in.srt", srtOf(dialogue, func(s float64) float64 { return s * stretch }))
	out := filepath.Join(t.TempDir(), "out.srt")

	res, err := Sync(context.Background(), ffmpeg, wav, in, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("résultat: %+v", res)
	if want := 1 / stretch; math.Abs(res.Ratio-want) > 0.001 {
		t.Errorf("Ratio = %v, attendu %v ±0,001", res.Ratio, want)
	}
	checkAligned(t, readCues(t, out), dialogue, 100*time.Millisecond)
}

func TestSyncKeepsWhenNoSignal(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	wav := filepath.Join(t.TempDir(), "silence.wav")
	ffmpegRun(t, ffmpeg, "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "60", wav)
	content := srtOf(dialogue, func(s float64) float64 { return s + 3 })
	in := writeFile(t, "in.srt", content)
	out := filepath.Join(t.TempDir(), "out.srt")

	res, err := Sync(context.Background(), ffmpeg, wav, in, out)
	if err != nil {
		t.Fatal(err)
	}
	if res.Score != 0 {
		t.Errorf("Score = %v, attendu 0", res.Score)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("sortie différente de l'entrée:\n%s", got)
	}
}

func TestSyncMissingVideo(t *testing.T) {
	ffmpeg := needFFmpeg(t)
	in := writeFile(t, "in.srt", srtOf(dialogue, func(s float64) float64 { return s }))
	_, err := Sync(context.Background(), ffmpeg, filepath.Join(t.TempDir(), "absent.mkv"), in, filepath.Join(t.TempDir(), "out.srt"))
	if err == nil {
		t.Fatal("erreur attendue pour une vidéo absente")
	}
}

func TestParseSRTRobust(t *testing.T) {
	// BOM, CRLF, position tail, multi-line text, dot as millisecond separator,
	// no trailing blank line, missing blank line between two cues.
	in := "\ufeff1\r\n00:00:01,000 --> 00:00:02,500 X1:10 X2:20\r\n<i>Bonjour</i>\r\n  deux espaces\r\n\r\n" +
		"2\r\n00:00:03.200 --> 00:00:04,000\r\nÇa va ?\r\n" +
		"3\r\n00:01:05,040 --> 01:00:00,000\r\nFin"
	cues, err := parseSRT([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []cue{
		{time.Second, 2500 * time.Millisecond, " X1:10 X2:20", "<i>Bonjour</i>\n  deux espaces"},
		{3200 * time.Millisecond, 4 * time.Second, "", "Ça va ?"},
		{65040 * time.Millisecond, time.Hour, "", "Fin"},
	}
	if len(cues) != len(want) {
		t.Fatalf("%d répliques: %+v", len(cues), cues)
	}
	for i := range want {
		if cues[i] != want[i] {
			t.Errorf("réplique %d = %+v, attendu %+v", i, cues[i], want[i])
		}
	}
}

func TestParseSRTLatin1(t *testing.T) {
	in := []byte("1\n00:00:01,000 --> 00:00:02,000\nD\xe9j\xe0 vu\n")
	cues, err := parseSRT(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(cues) != 1 || cues[0].text != "Déjà vu" {
		t.Fatalf("got %+v", cues)
	}
}

func TestParseSRTEmpty(t *testing.T) {
	if _, err := parseSRT([]byte("pas un srt\n")); err == nil {
		t.Fatal("erreur attendue")
	}
}

func TestWriteSRT(t *testing.T) {
	cues := []cue{
		{time.Second, 2 * time.Second, " X1:1", "a\nb"},
		{3 * time.Second, 4 * time.Second, "", "c"},
	}
	got := string(renderSRT(cues, 2, -2500*time.Millisecond))
	want := "1\n00:00:00,000 --> 00:00:01,500 X1:1\na\nb\n\n2\n00:00:03,500 --> 00:00:05,500\nc\n\n"
	if got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

// TestSyncLongSynthetic stands in for the comparison on a real film: 10 min
// of speech-like noise bursts over a background bed with loud non-dialogue
// passages (music/effects), subtitles shifted by +7.3 s and stretched by
// 25/23.976.
func TestSyncLongSynthetic(t *testing.T) {
	if testing.Short() {
		t.Skip("long")
	}
	ffmpeg := needFFmpeg(t)
	rng := rand.New(rand.NewSource(1))
	const dur = 600.0
	var spans []span
	for t0 := 2.0; ; {
		d := 0.6 + rng.Float64()*3
		if t0+d > dur-5 {
			break
		}
		spans = append(spans, span{t0, t0 + d})
		t0 += d + 0.3 + rng.Float64()*4
	}
	// Loud passages without subtitles.
	effects := []span{{100, 112}, {250, 262}, {430, 437}}
	wav := filepath.Join(t.TempDir(), "long.wav")
	writeSpeechWAV(t, wav, dur, spans, effects, rng)

	stretch := 25 / 23.976
	in := writeFile(t, "in.srt", srtOf(spans, func(s float64) float64 { return s*stretch + 7.3 }))
	out := filepath.Join(t.TempDir(), "out.srt")
	start := time.Now()
	res, err := Sync(context.Background(), ffmpeg, wav, in, out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("résultat: %+v en %v", res, time.Since(start))
	if math.Abs(res.Ratio-1/stretch) > 0.001 {
		t.Errorf("Ratio = %v, attendu %v", res.Ratio, 1/stretch)
	}
	checkAligned(t, readCues(t, out), spans, 200*time.Millisecond)
}

// writeSpeechWAV writes an 8 kHz mono WAV: syllable-modulated noise during
// spans, loud noise during effects, a quiet noise floor elsewhere.
func writeSpeechWAV(t *testing.T, path string, dur float64, spans, effects []span, rng *rand.Rand) {
	t.Helper()
	const rate = 8000
	n := int(dur * rate)
	samples := make([]int16, n)
	in := func(list []span, sec float64) bool {
		for _, s := range list {
			if sec >= s.start && sec < s.end {
				return true
			}
		}
		return false
	}
	for i := range samples {
		sec := float64(i) / rate
		amp := 300.0 // noise floor
		switch {
		case in(effects, sec):
			amp = 6000
		case in(spans, sec):
			// ~4 syllables per second.
			amp = 2000 + 6000*math.Abs(math.Sin(2*math.Pi*2*sec))
		}
		samples[i] = int16(rng.NormFloat64() * amp / 3)
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+2*n))
	b.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(2 * rate), uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(2*n))
	binary.Write(&b, binary.LittleEndian, samples)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
