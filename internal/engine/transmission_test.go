package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/abroudoux/todown/internal/transmission"
)

type call struct {
	Method    string         `json:"method"`
	Arguments map[string]any `json:"arguments"`
}

// fakeRPC records calls and answers with canned bodies per method.
func fakeRPC(t *testing.T, replies map[string]string) (*transmission.Client, func() []call) {
	t.Helper()
	var mu sync.Mutex
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Transmission-Session-Id") != "abc" {
			w.Header().Set("X-Transmission-Session-Id", "abc")
			w.WriteHeader(http.StatusConflict)
			return
		}
		var c call
		json.NewDecoder(r.Body).Decode(&c)
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
		body, ok := replies[c.Method]
		if !ok {
			body = `{"result":"success"}`
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return transmission.New(srv.Client(), srv.URL), func() []call {
		mu.Lock()
		defer mu.Unlock()
		return append([]call(nil), calls...)
	}
}

func newEngine(t *testing.T, replies map[string]string) (Engine, func() []call) {
	c, calls := fakeRPC(t, replies)
	e, err := NewTransmission(c)
	if err != nil {
		t.Fatal(err)
	}
	return e, calls
}

func last(t *testing.T, calls func() []call) call {
	t.Helper()
	cs := calls()
	if len(cs) == 0 {
		t.Fatal("no RPC call")
	}
	return cs[len(cs)-1]
}

func TestTransmissionEngineDisablesQueueOnOpen(t *testing.T) {
	_, calls := newEngine(t, nil)
	cs := calls()
	if len(cs) != 1 || cs[0].Method != "session-set" || cs[0].Arguments["download-queue-enabled"] != false {
		t.Fatalf("calls = %+v", cs)
	}
}

func TestTransmissionEngineUnreachable(t *testing.T) {
	c := transmission.New(http.DefaultClient, "http://127.0.0.1:1/transmission/rpc")
	_, err := NewTransmission(c)
	if !errors.Is(err, transmission.ErrUnreachable) {
		t.Fatalf("want ErrUnreachable, got %v", err)
	}
}

func TestTransmissionEngineAdd(t *testing.T) {
	e, calls := newEngine(t, map[string]string{
		"torrent-add": `{"result":"success","arguments":{"torrent-duplicate":{"name":"Film","hashString":"ABCDEF"}}}`,
	})
	h, err := e.AddMagnet("magnet:?xt=urn:btih:abcdef", "/films")
	if err != nil || h != "abcdef" {
		t.Fatalf("hash=%q err=%v", h, err)
	}
	c := last(t, calls)
	if c.Method != "torrent-add" || c.Arguments["filename"] != "magnet:?xt=urn:btih:abcdef" || c.Arguments["download-dir"] != "/films" {
		t.Fatalf("call = %+v", c)
	}
	h, err = e.AddMetainfo([]byte("d4:infoe"), "/films")
	if err != nil || h != "abcdef" {
		t.Fatalf("hash=%q err=%v", h, err)
	}
	if c := last(t, calls); c.Arguments["metainfo"] == nil || c.Arguments["metainfo"] == "" {
		t.Fatalf("call = %+v", c)
	}
}

func TestTransmissionEngineGetMapping(t *testing.T) {
	cases := []struct {
		name string
		json string
		want State
	}{
		{"error", `"status":4,"percentDone":0.5,"error":3,"errorString":"boom"`, Error},
		{"done seeding", `"status":6,"percentDone":1`, Done},
		{"done stopped", `"status":0,"percentDone":1`, Done},
		{"checking", `"status":2,"percentDone":0.2`, Checking},
		{"queued", `"status":3,"percentDone":0.2`, Queued},
		{"paused", `"status":0,"percentDone":0.2`, Paused},
		{"downloading", `"status":4,"percentDone":0.2`, Downloading},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, calls := newEngine(t, map[string]string{
				"torrent-get": `{"result":"success","arguments":{"torrents":[{"hashString":"h","name":"Film","downloadDir":"/d",` + tc.json +
					`,"rateDownload":10,"rateUpload":2,"eta":60,"peersSendingToUs":3,"peersConnected":7,"sizeWhenDone":1000,"leftUntilDone":400,"addedDate":1700000000}]}}`,
			})
			got, err := e.Get("h")
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tc.want {
				t.Fatalf("state = %v, want %v", got.State, tc.want)
			}
			if got.Hash != "h" || got.Name != "Film" || got.Path != "/d/Film" || got.Down != 10 || got.Up != 2 ||
				got.ETA != 60 || got.Seeders != 3 || got.Peers != 7 || got.Size != 1000 || got.Left != 400 ||
				got.Added.Unix() != 1700000000 {
				t.Fatalf("torrent = %+v", got)
			}
			if tc.want == Error && got.Error != "boom" {
				t.Fatalf("error = %q", got.Error)
			}
			if c := last(t, calls); c.Method != "torrent-get" || c.Arguments["ids"].([]any)[0] != "h" {
				t.Fatalf("call = %+v", c)
			}
		})
	}
}

func TestTransmissionEngineList(t *testing.T) {
	e, _ := newEngine(t, map[string]string{
		"torrent-get": `{"result":"success","arguments":{"torrents":[{"hashString":"a","status":4},{"hashString":"b","status":6,"percentDone":1}]}}`,
	})
	l, err := e.List()
	if err != nil || len(l) != 2 || l[0].State != Downloading || l[1].State != Done {
		t.Fatalf("l=%+v err=%v", l, err)
	}
}

func TestTransmissionEngineStartStopRemove(t *testing.T) {
	e, calls := newEngine(t, nil)
	if err := e.Stop("a", "b"); err != nil {
		t.Fatal(err)
	}
	if c := last(t, calls); c.Method != "torrent-stop" || len(c.Arguments["ids"].([]any)) != 2 {
		t.Fatalf("call = %+v", c)
	}
	if err := e.Start("a", "b"); err != nil {
		t.Fatal(err)
	}
	if c := last(t, calls); c.Method != "torrent-start" || len(c.Arguments["ids"].([]any)) != 2 {
		t.Fatalf("call = %+v", c)
	}
	if err := e.Remove("a", true); err != nil {
		t.Fatal(err)
	}
	if c := last(t, calls); c.Method != "torrent-remove" || c.Arguments["delete-local-data"] != true {
		t.Fatalf("call = %+v", c)
	}
}

func TestTransmissionEngineSetUploadLimit(t *testing.T) {
	e, calls := newEngine(t, nil)
	if err := e.SetUploadLimit("a", 50); err != nil {
		t.Fatal(err)
	}
	c := last(t, calls)
	if c.Method != "torrent-set" || c.Arguments["seedRatioLimit"] != 0.0 || c.Arguments["uploadLimited"] != true || c.Arguments["uploadLimit"] != 50.0 {
		t.Fatalf("call = %+v", c)
	}
	if err := e.SetUploadLimit("a", 0); err != nil {
		t.Fatal(err)
	}
	if c := last(t, calls); c.Arguments["uploadLimited"] != false {
		t.Fatalf("call = %+v", c)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWrapTransmissionLeavesDaemonAlone(t *testing.T) {
	c, calls := fakeRPC(t, map[string]string{"torrent-get": `{"result":"success","arguments":{"torrents":[]}}`})
	e := WrapTransmission(c)
	if cs := calls(); len(cs) != 0 {
		t.Fatalf("appels à l'ouverture: %+v", cs)
	}
	if _, err := e.List(); err != nil {
		t.Fatal(err)
	}
	dead := WrapTransmission(transmission.New(http.DefaultClient, "http://127.0.0.1:1/transmission/rpc"))
	if _, err := dead.List(); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("want ErrUnreachable, got %v", err)
	}
}

const filesReply = `{"result":"success","arguments":{"torrents":[{
	"files":[{"name":"Pack/a.nfo","length":10,"bytesCompleted":10},{"name":"Pack/sub/b.mkv","length":200,"bytesCompleted":50},{"name":"Pack/c.txt","length":5,"bytesCompleted":0}],
	"fileStats":[{"bytesCompleted":10,"wanted":true},{"bytesCompleted":50,"wanted":true},{"bytesCompleted":0,"wanted":true}]}]}}`

func TestTransmissionEngineFiles(t *testing.T) {
	e, _ := newEngine(t, map[string]string{"torrent-get": filesReply})
	files, err := e.Files("abc")
	if err != nil {
		t.Fatal(err)
	}
	want := []File{{0, "a.nfo", 10, 10}, {1, "sub/b.mkv", 200, 50}, {2, "c.txt", 5, 0}}
	if len(files) != len(want) {
		t.Fatalf("Files = %+v", files)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Fatalf("Files = %+v", files)
		}
	}
	// A single-file torrent keeps its name.
	e, _ = newEngine(t, map[string]string{"torrent-get": `{"result":"success","arguments":{"torrents":[{
		"files":[{"name":"film.mkv","length":7,"bytesCompleted":1}],"fileStats":[{"bytesCompleted":1,"wanted":true}]}]}}`})
	if files, _ := e.Files("abc"); len(files) != 1 || files[0].Path != "film.mkv" {
		t.Fatalf("Files = %+v", files)
	}
}

func TestTransmissionEngineSetWanted(t *testing.T) {
	e, calls := newEngine(t, map[string]string{"torrent-get": filesReply})
	if err := e.SetWanted("abc", []int{1}); err != nil {
		t.Fatal(err)
	}
	c := last(t, calls)
	b, _ := json.Marshal(c.Arguments)
	if c.Method != "torrent-set" || !bytes.Contains(b, []byte(`"files-wanted":[1]`)) || !bytes.Contains(b, []byte(`"files-unwanted":[0,2]`)) {
		t.Fatalf("appel = %s %s", c.Method, b)
	}
	if err := e.SetWanted("abc", nil); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(last(t, calls).Arguments)
	if !bytes.Contains(b, []byte(`"files-wanted":[0,1,2]`)) || bytes.Contains(b, []byte("files-unwanted")) {
		t.Fatalf("tout voulu : %s", b)
	}
	if err := e.SetWanted("abc", []int{5}); err == nil {
		t.Fatal("index hors du torrent accepté")
	}
}
