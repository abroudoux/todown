// Package torrentfile reads a .torrent file and sorts its content: the
// videos worth keeping, the small metadata files, and whether it comes
// from archive.org.
package torrentfile

import (
	"bytes"
	"errors"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/anacrolix/torrent/metainfo"
)

// File is one real (non-padding) file of a torrent.
type File struct {
	// Index is the position in the metainfo's file list, the order
	// Transmission and anacrolix use. Padding files keep their slot, so
	// indexes of kept files can have gaps.
	Index int
	// Path is slash-separated and relative to the torrent root (no torrent
	// name prefix), like engine.File.Path. For a single-file torrent it is
	// the torrent name.
	Path string
	Size int64
}

// Info is the part of a .torrent that todown cares about.
type Info struct {
	Hash     string
	Name     string
	Comment  string
	Announce []string
	Files    []File
	Data     []byte // raw bytes of the .torrent
}

// metaMaxSize is the exclusive size limit of a metadata file.
const metaMaxSize = 1 << 20

// videoExts mirrors media.videoExts (internal/media).
var videoExts = map[string]bool{".mp4": true, ".mkv": true, ".avi": true, ".m4v": true, ".mov": true}

var metaExts = map[string]bool{".nfo": true, ".xml": true, ".txt": true}

// Read parses the .torrent file at path.
func Read(path string) (Info, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Info{}, err
	}
	return Parse(data)
}

// Parse parses the bytes of a .torrent file.
func Parse(data []byte) (Info, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return Info{}, err
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return Info{}, err
	}
	name := info.BestName()
	out := Info{
		Hash:    mi.HashInfoBytes().HexString(),
		Name:    name,
		Comment: mi.Comment,
		Data:    data,
	}
	for _, tier := range mi.UpvertedAnnounceList() {
		out.Announce = append(out.Announce, tier...)
	}
	if !info.IsDir() {
		out.Files = []File{{Index: 0, Path: name, Size: info.Length}}
		return out, nil
	}
	for i, fi := range info.Files {
		parts := fi.BestPath()
		if isPadding(fi, parts) {
			continue
		}
		out.Files = append(out.Files, File{
			Index: i,
			Path:  strings.Join(parts, "/"),
			Size:  fi.Length,
		})
	}
	if len(out.Files) == 0 {
		return Info{}, errors.New("torrent sans fichier")
	}
	return out, nil
}

// isPadding reports BEP 47 padding files and archive.org's
// ".____padding_file/N" ones.
func isPadding(fi metainfo.FileInfo, parts []string) bool {
	if strings.Contains(fi.Attr, "p") {
		return true
	}
	return len(parts) > 0 && parts[0] == ".____padding_file"
}

// Videos returns the files worth downloading: a video extension, no
// "sample" in the name, at least 10 % of the biggest video. Sorted by Path.
func Videos(i Info) []File {
	var vids []File
	var biggest int64
	for _, f := range i.Files {
		if !videoExts[strings.ToLower(path.Ext(f.Path))] {
			continue
		}
		if strings.Contains(strings.ToLower(path.Base(f.Path)), "sample") || inSampleDir(f.Path) {
			continue
		}
		vids = append(vids, f)
		if f.Size > biggest {
			biggest = f.Size
		}
	}
	var out []File
	for _, f := range vids {
		if f.Size*10 >= biggest {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	return out
}

// inSampleDir reports a directory component named "sample" (any case).
func inSampleDir(p string) bool {
	parts := strings.Split(p, "/")
	for _, d := range parts[:len(parts)-1] {
		if strings.EqualFold(d, "sample") {
			return true
		}
	}
	return false
}

// MetaFiles returns the small .nfo/.xml/.txt files (under 1 MB), sorted by Path.
func MetaFiles(i Info) []File {
	var out []File
	for _, f := range i.Files {
		if metaExts[strings.ToLower(path.Ext(f.Path))] && f.Size < metaMaxSize {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Path < out[b].Path })
	return out
}

// ArchiveOrgID returns the archive.org identifier (the torrent name) when
// the torrent comes from archive.org, "" otherwise.
func ArchiveOrgID(i Info) string {
	for _, a := range i.Announce {
		if strings.Contains(a, "archive.org") {
			return i.Name
		}
	}
	for _, f := range i.Files {
		if strings.HasSuffix(f.Path, "_meta.xml") {
			return i.Name
		}
	}
	return ""
}
