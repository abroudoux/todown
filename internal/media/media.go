// Package media handles the post-download steps: locating the video file,
// syncing subtitles on the audio and remuxing everything into an MKV with ffmpeg.
package media

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/abroudoux/todown/internal/subsync"
	"github.com/abroudoux/todown/internal/tools"

	"github.com/abroudoux/todown/internal/proc"
)

var videoExts = map[string]bool{".mp4": true, ".mkv": true, ".avi": true, ".m4v": true, ".mov": true}

// FindVideo returns the main video file at path: path itself if it is a video
// file, otherwise the largest video file inside the directory (samples ignored).
func FindVideo(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		if !videoExts[strings.ToLower(filepath.Ext(path))] {
			return "", fmt.Errorf("%s n'est pas un fichier vidéo", filepath.Base(path))
		}
		return path, nil
	}

	var best string
	var bestSize int64
	err = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !videoExts[strings.ToLower(filepath.Ext(p))] || strings.Contains(strings.ToLower(d.Name()), "sample") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > bestSize {
			best, bestSize = p, info.Size()
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if best == "" {
		return "", fmt.Errorf("aucun fichier vidéo dans %s", path)
	}
	return best, nil
}

// Sync aligns subtitle srt on the audio of video and writes the result to out.
// A Result.Score of 0 means no reliable alignment was found and out is a copy of srt.
func Sync(ctx context.Context, video, srt, out string) (subsync.Result, error) {
	ffmpeg, err := tools.Path("ffmpeg")
	if err != nil {
		return subsync.Result{}, err
	}
	return subsync.Sync(ctx, ffmpeg, video, srt, out)
}

// Track is a subtitle file to embed in the MKV.
type Track struct {
	Path     string
	Language string // ISO 639-2: "eng", "fre"
	Title    string // shown in players, e.g. "Français"
	Default  bool
}

// Remux copies the video and audio streams of video (no re-encoding) and the
// given subtitle tracks into out (.mkv).
func Remux(video string, subs []Track, out string) error {
	ffmpeg, err := tools.Path("ffmpeg")
	if err != nil {
		return err
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-i", video}
	for _, s := range subs {
		args = append(args, "-sub_charenc", "UTF-8", "-i", s.Path)
	}
	args = append(args, "-map", "0:v", "-map", "0:a")
	for i := range subs {
		args = append(args, "-map", fmt.Sprintf("%d:0", i+1))
	}
	args = append(args, "-c", "copy", "-c:s", "srt")
	for i, s := range subs {
		args = append(args,
			fmt.Sprintf("-metadata:s:s:%d", i), "language="+s.Language,
			fmt.Sprintf("-metadata:s:s:%d", i), "title="+s.Title,
		)
		disp := "0"
		if s.Default {
			disp = "default"
		}
		args = append(args, fmt.Sprintf("-disposition:s:%d", i), disp)
	}

	tmp := out + ".part.mkv"
	args = append(args, tmp)

	cmd := proc.Hide(exec.Command(ffmpeg, args...))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("ffmpeg: %w\n%s", err, tail(stderr.String(), 5))
	}
	return os.Rename(tmp, out)
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Duration reads the length of a video from its own metadata (ffprobe,
// local: no network). It returns 0 when unknown.
func Duration(video string) time.Duration {
	ffprobe, err := tools.Path("ffprobe")
	if err != nil {
		return 0
	}
	out, err := proc.Hide(exec.Command(ffprobe, "-v", "error", "-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1", video)).Output()
	if err != nil {
		return 0
	}
	secs, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || secs <= 0 {
		return 0
	}
	return time.Duration(secs * float64(time.Second))
}

// SubtitleLanguages returns the language (ISO 639-2) of each subtitle track
// of video, in order ("" when a track has none).
func SubtitleLanguages(video string) ([]string, error) {
	ffprobe, err := tools.Path("ffprobe")
	if err != nil {
		return nil, err
	}
	out, err := proc.Hide(exec.Command(ffprobe, "-v", "error", "-select_streams", "s",
		"-show_entries", "stream_tags=language", "-of", "csv=p=0", video)).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}
	// One line per track, empty for a track without language.
	var langs []string
	for _, l := range strings.SplitAfter(string(out), "\n") {
		if l != "" {
			langs = append(langs, strings.TrimSpace(l))
		}
	}
	return langs, nil
}

// ExtractSubtitle writes subtitle track n (0-based, among the subtitle
// tracks) of video to out (.srt).
func ExtractSubtitle(video string, n int, out string) error {
	ffmpeg, err := tools.Path("ffmpeg")
	if err != nil {
		return err
	}
	cmd := proc.Hide(exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-y",
		"-i", video, "-map", fmt.Sprintf("0:s:%d", n), "-c:s", "srt", out))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %w\n%s", err, tail(stderr.String(), 5))
	}
	return nil
}
