package torrentfile

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

const mb = 1 << 20

type spec struct {
	path []string
	size int64
	attr string
}

// build makes a .torrent with fake piece hashes; no data behind it.
func build(t *testing.T, name string, announce string, files []spec) []byte {
	t.Helper()
	info := metainfo.Info{Name: name, PieceLength: 16384}
	var total int64
	for _, f := range files {
		total += f.size
		info.Files = append(info.Files, metainfo.FileInfo{Length: f.size, Path: f.path, ExtendedFileAttrs: metainfo.ExtendedFileAttrs{Attr: f.attr}})
	}
	if len(files) == 0 {
		t.Fatal("no files")
	}
	info.Pieces = make([]byte, 20*((total+16383)/16384))
	return encode(t, info, announce)
}

func encode(t *testing.T, info metainfo.Info, announce string) []byte {
	t.Helper()
	ib, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: ib, Announce: announce, Comment: "un commentaire"}
	data, err := bencode.Marshal(mi)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func paths(fs []File) []string {
	var p []string
	for _, f := range fs {
		p = append(p, f.Path)
	}
	return p
}

func TestParseFanny(t *testing.T) {
	n := "FannyAlexandre"
	data := build(t, n, "http://bt1.archive.org:6969/announce", []spec{
		{[]string{"b.mp4"}, 886 * mb, ""},
		{[]string{".____padding_file", "1"}, 100, ""},
		{[]string{"a.mp4"}, 1188 * mb, ""},
		{[]string{"__ia_thumb.jpg"}, 20 * 1024, ""},
		{[]string{"c.mp4"}, 673 * mb, ""},
		{[]string{"x_padding"}, 10, "p"},
		{[]string{"d.mp4"}, 735 * mb, ""},
		{[]string{n + "_meta.sqlite"}, 30 * 1024, ""},
		{[]string{n + "_meta.xml"}, 2 * 1024, ""},
	})
	i, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if i.Name != n || i.Comment != "un commentaire" || len(i.Hash) != 40 || !reflect.DeepEqual(i.Data, data) {
		t.Fatalf("info = %+v", i)
	}
	if !reflect.DeepEqual(i.Announce, []string{"http://bt1.archive.org:6969/announce"}) {
		t.Fatalf("announce = %v", i.Announce)
	}
	if len(i.Files) != 7 {
		t.Fatalf("padding not excluded: %v", paths(i.Files))
	}
	v := Videos(i)
	want := []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"}
	if !reflect.DeepEqual(paths(v), want) {
		t.Fatalf("videos = %v", paths(v))
	}
	// original indexes survive the padding removal
	if v[0].Index != 2 || v[1].Index != 0 || v[3].Index != 6 {
		t.Fatalf("indexes = %+v", v)
	}
	m := MetaFiles(i)
	if !reflect.DeepEqual(paths(m), []string{n + "_meta.xml"}) {
		t.Fatalf("meta = %v", paths(m))
	}
	if got := ArchiveOrgID(i); got != n {
		t.Fatalf("archive id = %q", got)
	}
}

func TestArchiveOrgIDByMetaXML(t *testing.T) {
	i, err := Parse(build(t, "x", "http://tracker.example/announce", []spec{
		{[]string{"x.mp4"}, mb, ""}, {[]string{"x_meta.xml"}, 10, ""},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if ArchiveOrgID(i) != "x" {
		t.Fatal("meta.xml not detected")
	}
	i, _ = Parse(build(t, "y", "http://tracker.example/announce", []spec{{[]string{"y.mp4"}, mb, ""}, {[]string{"y.nfo"}, 10, ""}}))
	if ArchiveOrgID(i) != "" {
		t.Fatal("false archive.org detection")
	}
}

func TestVideosDropsSamplesAndSmall(t *testing.T) {
	i, err := Parse(build(t, "Film", "", []spec{
		{[]string{"Film.mkv"}, 1000 * mb, ""},
		{[]string{"Sample.MKV"}, 900 * mb, ""},
		{[]string{"extra.mp4"}, 99 * mb, ""},
		{[]string{"bonus.mp4"}, 100 * mb, ""},
		{[]string{"Sample", "movie.mkv"}, 1000 * mb, ""},
		{[]string{"cover.jpg"}, 1000 * mb, ""},
		{[]string{"big.nfo"}, mb, ""},
		{[]string{"small.TXT"}, mb - 1, ""},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := paths(Videos(i)); !reflect.DeepEqual(got, []string{"Film.mkv", "bonus.mp4"}) {
		t.Fatalf("videos = %v", got)
	}
	if got := paths(MetaFiles(i)); !reflect.DeepEqual(got, []string{"small.TXT"}) {
		t.Fatalf("meta = %v", got)
	}
}

func TestParseSingleFile(t *testing.T) {
	info := metainfo.Info{Name: "film.mkv", PieceLength: 16384, Length: 40000, Pieces: make([]byte, 60)}
	i, err := Parse(encode(t, info, "udp://t.example:80"))
	if err != nil {
		t.Fatal(err)
	}
	if len(i.Files) != 1 || i.Files[0].Path != "film.mkv" || i.Files[0].Size != 40000 || i.Files[0].Index != 0 {
		t.Fatalf("files = %+v", i.Files)
	}
}

func TestReadAndErrors(t *testing.T) {
	data := build(t, "n", "", []spec{{[]string{"a.mp4"}, mb, ""}})
	p := filepath.Join(t.TempDir(), "a.torrent")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if i, err := Read(p); err != nil || len(i.Files) != 1 {
		t.Fatalf("read: %v %+v", err, i)
	}
	if _, err := Read(p + ".absent"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := Parse([]byte("pas un torrent")); err == nil {
		t.Fatal("expected error")
	}
}
