// Package transmission is a minimal client for the Transmission RPC API.
package transmission

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

const DefaultURL = "http://localhost:9091/transmission/rpc"

// ErrUnreachable means nothing answered on the RPC URL (app closed or remote access disabled).
var ErrUnreachable = errors.New("API Transmission injoignable")

type Client struct {
	HTTP      *http.Client
	URL       string
	User      string
	Password  string
	sessionID string
}

func New(httpClient *http.Client, url string) *Client {
	return &Client{HTTP: httpClient, URL: url}
}

type request struct {
	Method    string         `json:"method"`
	Arguments map[string]any `json:"arguments"`
}

type response struct {
	Result    string `json:"result"`
	Arguments struct {
		Added     *addedTorrent `json:"torrent-added"`
		Duplicate *addedTorrent `json:"torrent-duplicate"`
	} `json:"arguments"`
}

type addedTorrent struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	HashString string `json:"hashString"`
}

// AddResult reports what Transmission did with the torrent.
type AddResult struct {
	ID        int
	Name      string
	Hash      string
	Duplicate bool
}

// AddFile sends a .torrent file to Transmission and starts it immediately.
// downloadDir is optional (empty = Transmission's default folder).
func (c *Client) AddFile(path, downloadDir string) (AddResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return AddResult{}, err
	}
	return c.AddMetainfo(data, downloadDir)
}

// AddMetainfo adds a torrent from the content of a .torrent file.
func (c *Client) AddMetainfo(data []byte, downloadDir string) (AddResult, error) {
	return c.add(map[string]any{"metainfo": base64.StdEncoding.EncodeToString(data)}, downloadDir)
}

// AddMagnet adds a torrent from a magnet link; Transmission gets the file
// list from the peers.
func (c *Client) AddMagnet(uri, downloadDir string) (AddResult, error) {
	return c.add(map[string]any{"filename": uri}, downloadDir)
}

func (c *Client) add(args map[string]any, downloadDir string) (AddResult, error) {
	args["paused"] = false
	if downloadDir != "" {
		args["download-dir"] = downloadDir
	}

	var resp response
	if err := c.call(request{Method: "torrent-add", Arguments: args}, &resp); err != nil {
		return AddResult{}, err
	}
	if resp.Result != "success" {
		return AddResult{}, fmt.Errorf("Transmission: %s", resp.Result)
	}
	switch {
	case resp.Arguments.Added != nil:
		a := resp.Arguments.Added
		return AddResult{ID: a.ID, Name: a.Name, Hash: a.HashString}, nil
	case resp.Arguments.Duplicate != nil:
		d := resp.Arguments.Duplicate
		return AddResult{ID: d.ID, Name: d.Name, Hash: d.HashString, Duplicate: true}, nil
	}
	return AddResult{}, nil
}

// Status is the state of a torrent in Transmission.
type Status struct {
	ID          int     `json:"id"`
	Hash        string  `json:"hashString"`
	Name        string  `json:"name"`
	PercentDone float64 `json:"percentDone"`
	RateDown    int64   `json:"rateDownload"`
	ETA         int64   `json:"eta"`
	Peers       int     `json:"peersSendingToUs"`
	State       int     `json:"status"` // 0 stopped, 1-2 checking, 3-4 downloading, 5-6 seeding
	DownloadDir string  `json:"downloadDir"`
	Error       int     `json:"error"`
	ErrorString string  `json:"errorString"`
	RateUp      int64   `json:"rateUpload"`
	Size        int64   `json:"sizeWhenDone"`
	Left        int64   `json:"leftUntilDone"`
	Ratio       float64 `json:"uploadRatio"`
	PeersTotal  int     `json:"peersConnected"`
	AddedDate   int64   `json:"addedDate"`
}

var statusFields = []string{
	"id", "hashString", "name", "percentDone", "rateDownload", "rateUpload", "eta",
	"peersSendingToUs", "peersConnected", "status", "downloadDir", "error", "errorString",
	"sizeWhenDone", "leftUntilDone", "uploadRatio", "addedDate",
}

// List returns every torrent known to Transmission.
func (c *Client) List() ([]Status, error) {
	var resp struct {
		Result    string `json:"result"`
		Arguments struct {
			Torrents []Status `json:"torrents"`
		} `json:"arguments"`
	}
	if err := c.call(request{Method: "torrent-get", Arguments: map[string]any{"fields": statusFields}}, &resp); err != nil {
		return nil, err
	}
	if resp.Result != "success" {
		return nil, fmt.Errorf("Transmission: %s", resp.Result)
	}
	return resp.Arguments.Torrents, nil
}

// Start resumes a torrent.
func (c *Client) Start(hash string) error { return c.simple("torrent-start", hash, nil) }

// Stop pauses a torrent.
func (c *Client) Stop(hash string) error { return c.simple("torrent-stop", hash, nil) }

// SetSeeding sets how a torrent shares. With seed=false, Transmission stops it
// as soon as it is complete (ratio limit 0) and caps the upload during the
// download to uploadKBps (BitTorrent peers favour clients that upload, so 0
// would slow the download down). With seed=true it shares without limits.
func (c *Client) SetSeeding(hash string, seed bool, uploadKBps int) error {
	args := map[string]any{"uploadLimited": false, "seedRatioMode": 2, "seedIdleMode": 2}
	if !seed {
		args = map[string]any{
			"seedRatioMode":  1, // this torrent's own limit
			"seedRatioLimit": 0.0,
			"uploadLimited":  uploadKBps > 0,
			"uploadLimit":    uploadKBps,
		}
	}
	return c.simple("torrent-set", hash, args)
}

// Remove deletes a torrent from Transmission, and its files if deleteData.
func (c *Client) Remove(hash string, deleteData bool) error {
	return c.simple("torrent-remove", hash, map[string]any{"delete-local-data": deleteData})
}

// StartMany resumes several torrents at once.
func (c *Client) StartMany(hashes []string) error { return c.many("torrent-start", hashes, nil) }

// StopMany pauses several torrents at once.
func (c *Client) StopMany(hashes []string) error { return c.many("torrent-stop", hashes, nil) }

func (c *Client) simple(method, hash string, extra map[string]any) error {
	return c.many(method, []string{hash}, extra)
}

func (c *Client) many(method string, hashes []string, extra map[string]any) error {
	if len(hashes) == 0 {
		return nil
	}
	args := map[string]any{"ids": hashes}
	for k, v := range extra {
		args[k] = v
	}
	var resp struct {
		Result string `json:"result"`
	}
	if err := c.call(request{Method: method, Arguments: args}, &resp); err != nil {
		return err
	}
	if resp.Result != "success" {
		return fmt.Errorf("Transmission: %s", resp.Result)
	}
	return nil
}

// Done reports whether every wanted byte is downloaded.
func (s Status) Done() bool { return s.PercentDone >= 1 }

// Path is the location of the downloaded file or folder on disk.
func (s Status) Path() string { return filepath.Join(s.DownloadDir, s.Name) }

// Get returns the state of the torrent with the given info hash. Hashes are
// stable, unlike numeric ids which change when Transmission restarts.
func (c *Client) Get(hash string) (Status, error) {
	var resp struct {
		Result    string `json:"result"`
		Arguments struct {
			Torrents []Status `json:"torrents"`
		} `json:"arguments"`
	}
	args := map[string]any{
		"ids":    []string{hash},
		"fields": statusFields,
	}
	if err := c.call(request{Method: "torrent-get", Arguments: args}, &resp); err != nil {
		return Status{}, err
	}
	if resp.Result != "success" {
		return Status{}, fmt.Errorf("Transmission: %s", resp.Result)
	}
	if len(resp.Arguments.Torrents) == 0 {
		return Status{}, fmt.Errorf("torrent %s introuvable dans Transmission (supprimé ?)", hash)
	}
	return resp.Arguments.Torrents[0], nil
}

// call performs an RPC call, handling the X-Transmission-Session-Id handshake (409).
func (c *Client) call(req request, out any) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		httpReq, err := http.NewRequest(http.MethodPost, c.URL, bytes.NewReader(body))
		if err != nil {
			return err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if c.sessionID != "" {
			httpReq.Header.Set("X-Transmission-Session-Id", c.sessionID)
		}
		if c.User != "" || c.Password != "" {
			httpReq.SetBasicAuth(c.User, c.Password)
		}

		resp, err := c.HTTP.Do(httpReq)
		if err != nil {
			return fmt.Errorf("%w (%s)", ErrUnreachable, c.URL)
		}

		switch resp.StatusCode {
		case http.StatusConflict:
			c.sessionID = resp.Header.Get("X-Transmission-Session-Id")
			resp.Body.Close()
			continue
		case http.StatusUnauthorized:
			resp.Body.Close()
			return fmt.Errorf("Transmission demande un identifiant: définis TRANSMISSION_USER et TRANSMISSION_PASS")
		case http.StatusForbidden:
			resp.Body.Close()
			return fmt.Errorf("Transmission refuse l'accès (vérifie la liste d'adresses IP autorisées dans Préférences > Distance)")
		case http.StatusOK:
			defer resp.Body.Close()
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				return fmt.Errorf("réponse Transmission illisible: %w", err)
			}
			return nil
		default:
			resp.Body.Close()
			return fmt.Errorf("Transmission a répondu %s", resp.Status)
		}
	}
	return fmt.Errorf("Transmission: échec de l'échange de session")
}

// DisableQueue turns off the daemon's download queue so that every torrent
// downloads at once instead of waiting for a free slot.
func (c *Client) DisableQueue() error {
	var resp struct {
		Result string `json:"result"`
	}
	if err := c.call(request{Method: "session-set", Arguments: map[string]any{"download-queue-enabled": false}}, &resp); err != nil {
		return err
	}
	if resp.Result != "success" {
		return fmt.Errorf("Transmission: %s", resp.Result)
	}
	return nil
}

// FileStat is one file of a torrent, in metainfo order. Name is relative to
// the download folder: it starts with the torrent's folder in a multi-file
// torrent.
type FileStat struct {
	Name           string
	Length         int64
	BytesCompleted int64
	Wanted         bool
}

// Files lists the files of a torrent (empty while a magnet's metadata is
// still unknown).
func (c *Client) Files(hash string) ([]FileStat, error) {
	var resp struct {
		Result    string `json:"result"`
		Arguments struct {
			Torrents []struct {
				Files []struct {
					Name           string `json:"name"`
					Length         int64  `json:"length"`
					BytesCompleted int64  `json:"bytesCompleted"`
				} `json:"files"`
				FileStats []struct {
					BytesCompleted int64 `json:"bytesCompleted"`
					Wanted         bool  `json:"wanted"`
				} `json:"fileStats"`
			} `json:"torrents"`
		} `json:"arguments"`
	}
	args := map[string]any{"ids": []string{hash}, "fields": []string{"files", "fileStats"}}
	if err := c.call(request{Method: "torrent-get", Arguments: args}, &resp); err != nil {
		return nil, err
	}
	if resp.Result != "success" {
		return nil, fmt.Errorf("Transmission: %s", resp.Result)
	}
	if len(resp.Arguments.Torrents) == 0 {
		return nil, fmt.Errorf("torrent %s introuvable dans Transmission (supprimé ?)", hash)
	}
	tr := resp.Arguments.Torrents[0]
	out := make([]FileStat, len(tr.Files))
	for i, f := range tr.Files {
		out[i] = FileStat{Name: f.Name, Length: f.Length, BytesCompleted: f.BytesCompleted, Wanted: true}
		if i < len(tr.FileStats) {
			out[i].BytesCompleted = tr.FileStats[i].BytesCompleted
			out[i].Wanted = tr.FileStats[i].Wanted
		}
	}
	return out, nil
}

// SetWanted marks which files of a torrent are downloaded, by index in
// metainfo order. Transmission reads an empty list as "every file", so empty
// lists are not sent.
func (c *Client) SetWanted(hash string, wanted, unwanted []int) error {
	args := map[string]any{}
	if len(wanted) > 0 {
		args["files-wanted"] = wanted
	}
	if len(unwanted) > 0 {
		args["files-unwanted"] = unwanted
	}
	if len(args) == 0 {
		return nil
	}
	return c.simple("torrent-set", hash, args)
}
