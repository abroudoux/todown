// Package subsync aligns an SRT subtitle file on the audio of a video, using
// only the ffmpeg binary to decode the audio.
//
// Voice activity is estimated from the energy of 10 ms windows, the subtitles
// are turned into an on/off sequence at the same step, and the best offset is
// found by FFT cross-correlation, for a few framerate ratios.
package subsync

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"gonum.org/v1/gonum/dsp/fourier"

	"github.com/abroudoux/todown/internal/proc"
)

// Result describes the correction applied to every timing: t' = t*Ratio + Offset.
// Score is the normalized correlation of the chosen alignment; 0 means no
// reliable alignment was found and the subtitles were copied as is.
//
// Prominence and PeakRatio measure how clearly the best alignment stands out
// (they are filled even when the subtitles are kept): Prominence is the
// robust z-score of the best correlation among all searched shifts (median
// and MAD), PeakRatio the best correlation over the best one found more than
// 1 s away from it.
type Result struct {
	Offset     time.Duration
	Ratio      float64
	Score      float64
	Prominence float64
	PeakRatio  float64
}

const (
	sampleRate = 8000
	step       = 10 * time.Millisecond
	window     = sampleRate / 100 // samples per 10 ms
	maxShift   = int(10 * time.Minute / step)
	percentile = 0.60
	peakGuard  = int(time.Second / step) // second peak searched outside ±1 s
	maxCue     = 30 * time.Second        // longer cues are ignored for the alignment

	// Confidence thresholds, calibrated on two real films (see live_test.go):
	// below either one, the subtitles are kept as is. Measured: correct
	// subtitles prominence 4.50–8.55, peak ratio 1.70–2.03; subtitles of
	// another film prominence 1.83–3.23, peak ratio 1.04–1.11.
	minProminence = 3.8
	minPeakRatio  = 1.35
)

// ratios are the framerate conversions tried: identity, PAL/NTSC film and PAL/24.
var ratios = []float64{1, 25 / 23.976, 23.976 / 25, 25.0 / 24, 24.0 / 25}

// Sync aligns the subtitles of srtIn on the audio of video and writes them to
// srtOut (UTF-8). When no reliable alignment exists, srtIn is copied as is
// and Result.Score is 0.
func Sync(ctx context.Context, ffmpeg, video, srtIn, srtOut string) (Result, error) {
	raw, err := os.ReadFile(srtIn)
	if err != nil {
		return Result{}, err
	}
	cues, err := parseSRT(raw)
	if err != nil {
		return Result{}, err
	}
	energy, err := audioEnergy(ctx, ffmpeg, video)
	if err != nil {
		return Result{}, err
	}

	res, ok := align(voice(energy), cues)
	if !ok {
		kept := Result{Ratio: 1, Prominence: res.Prominence, PeakRatio: res.PeakRatio}
		return kept, os.WriteFile(srtOut, keepAsIs(raw), 0o644)
	}
	return res, os.WriteFile(srtOut, renderSRT(cues, res.Ratio, res.Offset), 0o644)
}

// audioEnergy decodes the audio of video to 8 kHz mono and returns the energy
// of each 10 ms window, streaming the PCM so only the energies stay in memory.
func audioEnergy(ctx context.Context, ffmpeg, video string) ([]float64, error) {
	cmd := proc.Hide(exec.CommandContext(ctx, ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", video, "-vn", "-ac", "1", "-ar", strconv.Itoa(sampleRate), "-f", "s16le", "-"))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}

	var energy []float64
	r := bufio.NewReaderSize(out, 1<<16)
	buf := make([]byte, 2*window*512)
	for {
		n, err := io.ReadFull(r, buf)
		for w := 0; w+2*window <= n; w += 2 * window { // a partial last window is dropped
			var e float64
			for i := w; i < w+2*window; i += 2 {
				s := float64(int16(binary.LittleEndian.Uint16(buf[i:])))
				e += s * s
			}
			energy = append(energy, e)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			cmd.Process.Kill() // ffmpeg would otherwise block on a full pipe
			cmd.Wait()
			return nil, err
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("extraction de l'audio: %w\n%s", err, lastLines(stderr.String(), 5))
	}
	if len(energy) == 0 {
		return nil, errors.New("aucune piste audio exploitable")
	}
	return energy, nil
}

// voice marks the windows whose energy reaches the 60th percentile. Silent
// windows are never voice, so pure silence gives an all-zero sequence.
func voice(energy []float64) []float64 {
	sorted := slices.Clone(energy)
	slices.Sort(sorted)
	thr := sorted[int(percentile*float64(len(sorted)-1))]
	v := make([]float64, len(energy))
	for i, e := range energy {
		if e > 0 && e >= thr {
			v[i] = 1
		}
	}
	return v
}

// align finds the ratio and offset that best match the subtitles to the voice
// sequence v. ok is false when there is no usable signal or when the best
// peak does not stand out clearly (Prominence or PeakRatio too low); res
// still carries those measures when they could be computed.
func align(v []float64, cues []cue) (res Result, ok bool) {
	n := len(v)
	var mean float64
	for _, x := range v {
		mean += x
	}
	ones := mean
	mean /= float64(n)
	if ones == 0 || ones == float64(n) {
		return Result{}, false
	}
	vc := make([]float64, n)
	var vnorm float64
	for i, x := range v {
		vc[i] = x - mean
		vnorm += vc[i] * vc[i]
	}
	vnorm = math.Sqrt(vnorm)

	// Absurd cues (negative or zero length, longer than maxCue) would only
	// drag the correlation: they are left out of the indicator.
	var valid []cue
	var last time.Duration
	for _, c := range cues {
		if c.end > c.start && c.end-c.start <= maxCue {
			valid = append(valid, c)
			last = max(last, c.end)
		}
	}
	if len(valid) == 0 {
		return Result{}, false
	}
	// Cues past the audio plus the maximum shift can never match: a bogus
	// timing (e.g. 99:00:00) must not blow up the FFT size.
	slen := min(int(float64(last)*slices.Max(ratios)/float64(step))+2, n+maxShift)
	size := 1
	for size < n+slen {
		size <<= 1
	}
	fft := fourier.NewFFT(size)
	padded := make([]float64, size)
	copy(padded, vc)
	V := fft.Coefficients(nil, padded)

	S := make([]complex128, len(V))
	corr := make([]float64, size)
	lo, hi := max(-maxShift, -slen), min(maxShift, n)
	scores := make([]float64, hi-lo+1)         // normalized correlation per lag, current ratio
	bestScores := make([]float64, len(scores)) // same, for the winning ratio
	best, bestIdx := math.Inf(-1), -1
	for _, r := range ratios {
		clear(padded)
		var k float64
		for _, c := range valid {
			from := int(math.Round(float64(c.start) * r / float64(step)))
			to := int(math.Round(float64(c.end) * r / float64(step)))
			for i := max(from, 0); i < to && i < slen; i++ {
				if padded[i] == 0 {
					padded[i] = 1
					k++
				}
			}
		}
		if k == 0 || k >= float64(n) {
			continue
		}
		// Pearson-like normalization, so ratios with more or fewer
		// subtitle windows compare fairly.
		norm := vnorm * math.Sqrt(k-k*k/float64(n)) * float64(size)
		if !(norm > 0) {
			continue
		}
		fft.Coefficients(S, padded)
		for i := range S {
			S[i] = V[i] * complex(real(S[i]), -imag(S[i]))
		}
		fft.Sequence(corr, S)

		// corr[L] = Σ vc[i+L]·s[i]: shifting the subtitles by L windows.
		improved := false
		for i := range scores {
			lag := lo + i
			scores[i] = corr[(lag+size)%size] / norm
			if scores[i] > best {
				best, bestIdx, improved = scores[i], i, true
				res = Result{Offset: time.Duration(lag) * step, Ratio: r, Score: scores[i]}
			}
		}
		if improved {
			scores, bestScores = bestScores, scores
		}
	}
	if bestIdx < 0 || !(best > 0) {
		return Result{}, false
	}
	res.Prominence = prominence(bestScores, best)
	res.PeakRatio = peakRatio(bestScores, bestIdx)
	if res.Prominence < minProminence || res.PeakRatio < minPeakRatio {
		return res, false
	}
	return res, true
}

// prominence is the robust z-score of best among scores: (best − median) / (1.4826·MAD).
func prominence(scores []float64, best float64) float64 {
	sorted := slices.Clone(scores)
	slices.Sort(sorted)
	med := sorted[len(sorted)/2]
	for i, x := range sorted {
		sorted[i] = math.Abs(x - med)
	}
	slices.Sort(sorted)
	mad := 1.4826 * sorted[len(sorted)/2]
	if mad == 0 {
		if best > med {
			return math.Inf(1)
		}
		return 0
	}
	return (best - med) / mad
}

// peakRatio is scores[at] over the highest score more than peakGuard lags away.
func peakRatio(scores []float64, at int) float64 {
	second := math.Inf(-1)
	for i, x := range scores {
		if (i < at-peakGuard || i > at+peakGuard) && x > second {
			second = x
		}
	}
	if !(second > 0) {
		return math.Inf(1)
	}
	return scores[at] / second
}

// cue is one subtitle: its timings, what follows the timings on the same line
// (position hints), and its text lines joined by "\n".
type cue struct {
	start, end time.Duration
	tail       string
	text       string
}

var timing = regexp.MustCompile(`^\s*(\d+):(\d{1,2}):(\d{1,2})[,.](\d{1,3})\s*-->\s*(\d+):(\d{1,2}):(\d{1,2})[,.](\d{1,3})(.*)$`)
var index = regexp.MustCompile(`^\s*\d+\s*$`)

// parseSRT reads an SRT in UTF-8 (with or without BOM), UTF-16 with BOM, or
// Windows-1252/Latin-1, with any line endings.
func parseSRT(data []byte) ([]cue, error) {
	text := strings.ReplaceAll(decode(data), "\r\n", "\n")
	lines := strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n")

	var cues []cue
	for i := 0; i < len(lines); {
		m := timing.FindStringSubmatch(lines[i])
		i++
		if m == nil {
			continue
		}
		c := cue{start: stampOf(m[1:5]), end: stampOf(m[5:9]), tail: strings.TrimRight(m[9], " \t")}
		var body []string
		for ; i < len(lines) && strings.TrimSpace(lines[i]) != ""; i++ {
			if timing.MatchString(lines[i]) || (index.MatchString(lines[i]) && i+1 < len(lines) && timing.MatchString(lines[i+1])) {
				break // next cue without a blank line in between
			}
			body = append(body, lines[i])
		}
		c.text = strings.Join(body, "\n")
		cues = append(cues, c)
	}
	if len(cues) == 0 {
		return nil, errors.New("aucune réplique dans le fichier de sous-titres")
	}
	return cues, nil
}

func stampOf(m []string) time.Duration {
	h, _ := strconv.Atoi(m[0])
	mi, _ := strconv.Atoi(m[1])
	s, _ := strconv.Atoi(m[2])
	ms, _ := strconv.Atoi((m[3] + "00")[:3]) // "5" means 500 ms
	return time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute +
		time.Duration(s)*time.Second + time.Duration(ms)*time.Millisecond
}

// renderSRT writes cues renumbered from 1, with t' = t*ratio + offset clamped at 0.
func renderSRT(cues []cue, ratio float64, offset time.Duration) []byte {
	var b bytes.Buffer
	for i, c := range cues {
		fmt.Fprintf(&b, "%d\n%s --> %s%s\n%s\n\n", i+1,
			formatStamp(shift(c.start, ratio, offset)), formatStamp(shift(c.end, ratio, offset)), c.tail, c.text)
	}
	return b.Bytes()
}

func shift(t time.Duration, ratio float64, offset time.Duration) time.Duration {
	return max(time.Duration(math.Round(float64(t)*ratio))+offset, 0)
}

func formatStamp(t time.Duration) string {
	ms := t.Round(time.Millisecond).Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// keepAsIs returns the original file, converted to UTF-8 only when it was
// in another encoding (the MKV muxer reads subtitles as UTF-8).
func keepAsIs(data []byte) []byte {
	if utf8.Valid(data) {
		return data
	}
	return []byte(decode(data))
}

// decode returns data as a UTF-8 string without BOM.
func decode(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		data = data[3:]
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}), bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		var order binary.ByteOrder = binary.LittleEndian
		if data[0] == 0xFE {
			order = binary.BigEndian
		}
		u := make([]uint16, (len(data)-2)/2)
		for i := range u {
			u[i] = order.Uint16(data[2+2*i:])
		}
		return string(utf16.Decode(u))
	}
	if utf8.Valid(data) {
		return string(data)
	}
	var b strings.Builder
	for _, c := range data {
		if c >= 0x80 && c < 0xA0 && cp1252[c-0x80] != 0 {
			b.WriteRune(cp1252[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

// cp1252 maps the 0x80–0x9F range of Windows-1252 (œ, ’, … are common in
// French subtitles); the rest of the code page matches Latin-1.
var cp1252 = [32]rune{
	'€', 0, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0, 'Ž', 0,
	0, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0, 'ž', 'Ÿ',
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
