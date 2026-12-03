package update

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func isolate(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("XDG_CONFIG_HOME", d+"/config")
	t.Setenv("XDG_STATE_HOME", d+"/state")
	t.Setenv("APPDATA", d)
	t.Setenv("LOCALAPPDATA", d)
	t.Setenv("TODOWN_STATE_DIR", d+"/todown-state")
}

func serve(t *testing.T, status int, body any) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github+json" || !strings.HasPrefix(r.Header.Get("User-Agent"), "todown/") {
			t.Errorf("bad headers: %v", r.Header)
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("no token expected")
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	old := APIURL
	APIURL = srv.URL
	t.Cleanup(func() { APIURL = old })
}

type jAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

func TestAssetName(t *testing.T) {
	for _, c := range []struct{ os, arch, want string }{
		{"darwin", "arm64", "todown.dmg"},
		{"windows", "amd64", "todown.exe"},
		{"linux", "amd64", "todown-linux-amd64"},
		{"freebsd", "amd64", ""},
	} {
		if got := AssetName(c.os, c.arch); got != c.want {
			t.Errorf("AssetName(%s,%s) = %q, want %q", c.os, c.arch, got, c.want)
		}
	}
}

func TestLatestParsesRelease(t *testing.T) {
	name := AssetName(runtime.GOOS, runtime.GOARCH)
	if name == "" {
		t.Skip("unsupported system")
	}
	serve(t, 200, map[string]any{
		"tag_name": "v0.2.0", "body": "Nouveautés", "html_url": "https://github.com/x/releases/v0.2.0",
		"assets": []jAsset{
			{"other.zip", "https://x/other.zip", 1},
			{name, "https://x/" + name, 1234},
			{"SHA256SUMS", "https://x/SHA256SUMS", 90},
		},
	})
	r, err := Latest(context.Background(), http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "0.2.0" || r.Notes != "Nouveautés" || r.PageURL == "" {
		t.Errorf("release = %+v", r)
	}
	if r.Asset.Name != name || r.Asset.URL != "https://x/"+name || r.Asset.Size != 1234 {
		t.Errorf("asset = %+v", r.Asset)
	}
	if r.SumsURL != "https://x/SHA256SUMS" {
		t.Errorf("SumsURL = %q", r.SumsURL)
	}
}

func TestLatestNoAssetForThisSystem(t *testing.T) {
	serve(t, 200, map[string]any{
		"tag_name": "v0.2.0",
		"assets":   []jAsset{{"other.zip", "https://x/other.zip", 1}},
	})
	_, err := Latest(context.Background(), http.DefaultClient)
	if !errors.Is(err, ErrNoAsset) {
		t.Errorf("err = %v, want ErrNoAsset", err)
	}
}

func TestLatestRateLimited(t *testing.T) {
	serve(t, 403, map[string]any{"message": "rate limit"})
	_, err := Latest(context.Background(), http.DefaultClient)
	if err == nil || errors.Is(err, ErrNoAsset) || !strings.Contains(err.Error(), "GitHub") {
		t.Errorf("err = %v", err)
	}
}

func TestOffer(t *testing.T) {
	isolate(t)
	r := func(v string) Release { return Release{Version: v} }
	if !Offer("0.1.0", r("0.2.0"), false) {
		t.Error("newer release must be offered")
	}
	if Offer("0.2.0", r("0.2.0"), false) {
		t.Error("same version must not be offered")
	}
	if Offer("0.1.0-dev.123", r("0.2.0"), false) {
		t.Error("dev build must not be offered")
	}
	if err := Skip("0.2.0"); err != nil {
		t.Fatal(err)
	}
	if Offer("0.1.0", r("0.2.0"), false) {
		t.Error("skipped version must not be offered automatically")
	}
	if !Offer("0.1.0", r("0.2.0"), true) {
		t.Error("skipped version must be offered on manual check")
	}
	if !Offer("0.1.0", r("0.3.0"), false) {
		t.Error("newer than skipped must be offered")
	}
}

func TestTarget(t *testing.T) {
	if runtime.GOOS == "darwin" {
		if got := Target("/A/todown.app/Contents/MacOS/todown"); got != "/A/todown.app" {
			t.Errorf("Target = %q", got)
		}
	}
	if got := Target("/usr/local/bin/todown"); got != "/usr/local/bin/todown" {
		t.Errorf("Target = %q", got)
	}
}
