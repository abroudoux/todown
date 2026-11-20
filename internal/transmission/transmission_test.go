package transmission

import (
	"encoding/json"
	"errors"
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
