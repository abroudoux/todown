// Package media handles the post-download steps: locating the video file,
// syncing subtitles with ffsubsync and remuxing everything into an MKV with ffmpeg.
package media

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// ErrNoSyncTool means ffsubsync is not installed.
var ErrNoSyncTool = errors.New("ffsubsync introuvable (installe-le avec: pipx install ffsubsync)")

// SyncTool returns the path of the ffsubsync executable.
func SyncTool() (string, error) {
	if p, err := exec.LookPath("ffsubsync"); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".local", "bin", "ffsubsync")
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	return "", ErrNoSyncTool
}

// Sync aligns subtitle srt on the audio of video and writes the result to out.
func Sync(video, srt, out string) error {
	tool, err := SyncTool()
	if err != nil {
		return err
	}
	cmd := exec.Command(tool, video, "-i", srt, "-o", out)
	var stderr bytes.Buffer
	cmd.Stdout = &stderr
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffsubsync: %w\n%s", err, tail(stderr.String(), 5))
	}
	if _, err := os.Stat(out); err != nil {
		return fmt.Errorf("ffsubsync n'a pas produit de fichier: %w", err)
	}
	return nil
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
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return fmt.Errorf("ffmpeg introuvable (installe-le avec: brew install ffmpeg)")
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

	cmd := exec.Command("ffmpeg", args...)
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
