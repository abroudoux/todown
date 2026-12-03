package transmission

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAddFileHandshakeAndStart(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Transmission-Session-Id") != "abc" {
			w.Header().Set("X-Transmission-Session-Id", "abc")
			w.WriteHeader(http.StatusConflict)
			return
		}
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		got = req.Arguments
		w.Write([]byte(`{"result":"success","arguments":{"torrent-added":{"name":"Film"}}}`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "f.torrent")
	os.WriteFile(path, []byte("d4:infoe"), 0o644)

	res, err := New(srv.Client(), srv.URL).AddFile(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Name != "Film" || res.Duplicate {
		t.Fatalf("unexpected result %+v", res)
	}
	if got["paused"] != false || got["metainfo"] == "" {
		t.Fatalf("bad arguments %+v", got)
	}
}

func TestAddFileDuplicate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"result":"success","arguments":{"torrent-duplicate":{"name":"Film"}}}`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "f.torrent")
	os.WriteFile(path, []byte("x"), 0o644)
	res, err := New(srv.Client(), srv.URL).AddFile(path, "")
	if err != nil || !res.Duplicate {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestAddFileUnreachable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.torrent")
	os.WriteFile(path, []byte("x"), 0o644)
	_, err := New(http.DefaultClient, "http://127.0.0.1:1/transmission/rpc").AddFile(path, "")
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("want ErrUnreachable, got %v", err)
	}
}

func rpcServer(t *testing.T, reply string, got *[]request) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		json.NewDecoder(r.Body).Decode(&req)
		*got = append(*got, req)
		w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return New(srv.Client(), srv.URL)
}

func TestTransmissionSetWanted(t *testing.T) {
	var got []request
	c := rpcServer(t, `{"result":"success"}`, &got)
	if err := c.SetWanted("ABC", []int{1}, []int{0, 2}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Method != "torrent-set" {
		t.Fatalf("requêtes = %+v", got)
	}
	b, _ := json.Marshal(got[0].Arguments)
	var args struct {
		IDs      []string `json:"ids"`
		Wanted   []int    `json:"files-wanted"`
		Unwanted []int    `json:"files-unwanted"`
	}
	json.Unmarshal(b, &args)
	if len(args.IDs) != 1 || args.IDs[0] != "ABC" || fmt.Sprint(args.Wanted) != "[1]" || fmt.Sprint(args.Unwanted) != "[0 2]" {
		t.Fatalf("arguments = %s", b)
	}
	// An empty list means "every file" to Transmission: it is left out.
	got = nil
	if err := c.SetWanted("ABC", nil, []int{0, 1}); err != nil {
		t.Fatal(err)
	}
	if _, ok := got[0].Arguments["files-wanted"]; ok {
		t.Fatalf("files-wanted vide envoyé : %+v", got[0].Arguments)
	}
}

func TestTransmissionFiles(t *testing.T) {
	var got []request
	c := rpcServer(t, `{"result":"success","arguments":{"torrents":[{
		"files":[{"name":"Pack/a.nfo","length":10,"bytesCompleted":10},{"name":"Pack/b.mkv","length":200,"bytesCompleted":50}],
		"fileStats":[{"bytesCompleted":10,"wanted":true,"priority":0},{"bytesCompleted":50,"wanted":false,"priority":0}]}]}}`, &got)
	files, err := c.Files("ABC")
	if err != nil {
		t.Fatal(err)
	}
	want := []FileStat{
		{Name: "Pack/a.nfo", Length: 10, BytesCompleted: 10, Wanted: true},
		{Name: "Pack/b.mkv", Length: 200, BytesCompleted: 50, Wanted: false},
	}
	if fmt.Sprint(files) != fmt.Sprint(want) {
		t.Fatalf("Files = %+v", files)
	}
	if got[0].Method != "torrent-get" || fmt.Sprint(got[0].Arguments["ids"]) != "[ABC]" {
		t.Fatalf("requête = %+v", got[0])
	}
}
