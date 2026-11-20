package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"go.etcd.io/bbolt"
	"golang.org/x/time/rate"
)

const (
	// listenPort is tried first for TCP and UDP; a random port is used if
	// it is busy.
	listenPort = 42069
	// uploadBurst is the upload limiter's bucket size. It must hold at
	// least one 16 KiB chunk; peers asking for bigger chunks while a limit
	// is set are rejected.
	uploadBurst = 64 << 10
	dbFile      = "torrents.db"
)

// unlimitedRate stands for "no limit". It is finite on purpose: anacrolix
// only rejects peer requests longer than the burst while the limit is
// finite, and panics when serving such a request after the limit becomes
// finite (ReserveN fails). Never using rate.Inf keeps that cap constant.
const unlimitedRate = rate.Limit(1 << 40) // ~1 To/s

var (
	torrentsBucket   = []byte("torrents")
	completionBucket = []byte("completion")
)

// record is what survives a restart, stored as JSON in torrents.db.
type record struct {
	Hash       string    `json:"hash"`
	Dir        string    `json:"dir"`
	Magnet     string    `json:"magnet,omitempty"`
	Metainfo   []byte    `json:"metainfo,omitempty"` // .torrent bytes, once known
	Name       string    `json:"name,omitempty"`
	Size       int64     `json:"size,omitempty"`
	Completed  int64     `json:"completed,omitempty"` // bytes done when last stopped
	Added      time.Time `json:"added"`
	Paused     bool      `json:"paused,omitempty"`
	Done       bool      `json:"done,omitempty"`
	UploadKbps int       `json:"uploadKbps,omitempty"`
}

type entry struct {
	record
	t   *torrent.Torrent // nil when paused, done, failed or removed
	err string

	down, up            int64 // bytes/s, sampled every second
	lastRead, lastWrite int64
	lastSample          time.Time
}

type embeddedEngine struct {
	mu      sync.Mutex
	cl      *torrent.Client
	db      *bbolt.DB
	pc      *boltCompletion
	limiter *rate.Limiter
	entries map[string]*entry
	closed  bool

	stop      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

// NewEmbedded starts the built-in BitTorrent engine. Its state (torrent list
// and piece completion) lives in dataDir/torrents.db; each torrent's files
// go to the directory given when it is added. Completed torrents are
// dropped at once: the engine never seeds.
func NewEmbedded(dataDir string) (Engine, error) {
	e, err := newEmbedded(dataDir, nil)
	if err != nil {
		return nil, err
	}
	return e, nil
}

func newEmbedded(dataDir string, tweak func(*torrent.ClientConfig)) (*embeddedEngine, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("création du dossier du moteur torrent : %w", err)
	}
	db, err := bbolt.Open(filepath.Join(dataDir, dbFile), 0o600, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		if errors.Is(err, bbolt.ErrTimeout) {
			return nil, errors.New("la base des torrents est déjà utilisée : todown tourne-t-il déjà ?")
		}
		return nil, fmt.Errorf("ouverture de la base des torrents : %w", err)
	}
	e := &embeddedEngine{
		db:      db,
		pc:      &boltCompletion{db},
		limiter: rate.NewLimiter(unlimitedRate, uploadBurst),
		entries: map[string]*entry{},
		stop:    make(chan struct{}),
	}
	records, err := e.load()
	if err != nil {
		db.Close()
		return nil, err
	}

	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = dataDir
	cfg.DefaultStorage = e.storageFor(dataDir) // unused: every torrent gets its own
	cfg.Seed = false
	cfg.ListenPort = listenPort
	cfg.NoDefaultPortForwarding = false // UPnP on
	cfg.UploadRateLimiter = e.limiter
	cfg.Slogger = slog.New(slog.DiscardHandler)
	if tweak != nil {
		tweak(cfg)
	}
	cl, err := torrent.NewClient(cfg)
	if err != nil && cfg.ListenPort != 0 {
		cfg.ListenPort = 0 // port busy: let the OS pick one
		cl, err = torrent.NewClient(cfg)
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("démarrage du moteur torrent : %w", err)
	}
	e.cl = cl

	e.mu.Lock()
	for _, r := range records {
		en := &entry{record: r}
		e.entries[r.Hash] = en
		if !r.Done && !r.Paused {
			if err := e.activateLocked(en); err != nil {
				en.err = err.Error()
			}
		}
	}
	e.mu.Unlock()

	e.wg.Add(1)
	go e.sampleRates()
	return e, nil
}

func (e *embeddedEngine) load() ([]record, error) {
	var out []record
	err := e.db.Update(func(tx *bbolt.Tx) error {
		if _, err := tx.CreateBucketIfNotExists(completionBucket); err != nil {
			return err
		}
		b, err := tx.CreateBucketIfNotExists(torrentsBucket)
		if err != nil {
			return err
		}
		return b.ForEach(func(_, v []byte) error {
			var r record
			if err := json.Unmarshal(v, &r); err != nil {
				return nil // skip a corrupt entry rather than refuse to start
			}
			out = append(out, r)
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("lecture de la base des torrents : %w", err)
	}
	return out, nil
}

func (e *embeddedEngine) saveLocked(en *entry) error {
	data, err := json.Marshal(en.record)
	if err != nil {
		return err
	}
	err = e.db.Update(func(tx *bbolt.Tx) error {
		return tx.Bucket(torrentsBucket).Put([]byte(en.Hash), data)
	})
	if err != nil {
		return fmt.Errorf("enregistrement du torrent : %w", err)
	}
	return nil
}

func (e *embeddedEngine) storageFor(dir string) storage.ClientImpl {
	return storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   dir,
		PieceCompletion: e.pc,
		UsePartFiles:    falseOpt(),
		// Files may be moved or deleted under us; mmap would crash the app.
		DisableMmap: true,
		Logger:      slog.New(slog.DiscardHandler),
	})
}

func falseOpt() g.Option[bool] { return g.Some(false) }

// activateLocked adds the entry's torrent to the client and watches it.
func (e *embeddedEngine) activateLocked(en *entry) error {
	if e.closed {
		return errors.New("le moteur torrent est arrêté")
	}
	var spec *torrent.TorrentSpec
	var err error
	if len(en.Metainfo) > 0 {
		var mi *metainfo.MetaInfo
		if mi, err = metainfo.Load(bytes.NewReader(en.Metainfo)); err == nil {
			spec, err = torrent.TorrentSpecFromMetaInfoErr(mi)
		}
	} else {
		spec, err = torrent.TorrentSpecFromMagnetUri(en.Magnet)
	}
	if err != nil {
		return fmt.Errorf("torrent illisible : %w", err)
	}
	spec.Storage = e.storageFor(en.Dir)
	t, _, err := e.cl.AddTorrentSpec(spec)
	if err != nil {
		return fmt.Errorf("ajout du torrent : %w", err)
	}
	t.SetOnWriteChunkError(func(err error) { e.fail(en, t, err) })
	en.t = t
	en.err = ""
	en.down, en.up, en.lastSample = 0, 0, time.Time{}
	e.updateLimiterLocked()
	e.wg.Add(1)
	go e.watch(en, t)
	return nil
}

// watch records the metainfo once known, downloads everything, and drops the
// torrent as soon as it is complete so that it is never seeded.
func (e *embeddedEngine) watch(en *entry, t *torrent.Torrent) {
	defer e.wg.Done()
	select {
	case <-t.GotInfo():
	case <-t.Closed():
		return
	}
	data, merr := bencode.Marshal(t.Metainfo())
	e.mu.Lock()
	if en.t == t {
		if len(en.Metainfo) == 0 && merr == nil {
			en.Metainfo = data
		}
		en.Name, en.Size = t.Name(), t.Length()
		e.saveLocked(en)
	}
	e.mu.Unlock()
	t.DownloadAll()

	select {
	case <-t.Complete().On():
	case <-t.Closed():
		return
	}
	e.mu.Lock()
	if en.t != t {
		e.mu.Unlock()
		return
	}
	en.t = nil
	en.Done, en.Paused = true, false
	en.Completed = en.Size
	en.down, en.up = 0, 0
	e.saveLocked(en)
	e.updateLimiterLocked()
	e.mu.Unlock()
	t.Drop()
}

func (e *embeddedEngine) fail(en *entry, t *torrent.Torrent, err error) {
	e.mu.Lock()
	if en.t != t {
		e.mu.Unlock()
		return
	}
	en.Completed = t.BytesCompleted()
	en.t = nil
	en.err = fmt.Sprintf("erreur d'écriture sur le disque : %v", err)
	en.down, en.up = 0, 0
	e.updateLimiterLocked()
	e.mu.Unlock()
	t.Drop()
}

// updateLimiterLocked sets the client-wide upload limit to the sum of the
// limits of the torrents being downloaded: anacrolix only rate-limits
// uploads client-wide, and summing keeps the total what per-torrent limits
// would allow (N downloads at 20 Ko/s upload up to N×20 Ko/s, as with
// Transmission). If any active torrent has no limit (0), uploads are
// unlimited. Finished torrents are dropped, so they never count.
func (e *embeddedEngine) updateLimiterLocked() {
	sumKbps := 0
	for _, en := range e.entries {
		if en.t == nil {
			continue
		}
		if en.UploadKbps <= 0 {
			e.limiter.SetLimit(unlimitedRate)
			return
		}
		sumKbps += en.UploadKbps
	}
	if sumKbps == 0 {
		e.limiter.SetLimit(unlimitedRate)
		return
	}
	e.limiter.SetLimit(rate.Limit(sumKbps * 1000))
}

func (e *embeddedEngine) sampleRates() {
	defer e.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-e.stop:
			return
		case now := <-tick.C:
			e.mu.Lock()
			for _, en := range e.entries {
				if en.t == nil {
					continue
				}
				st := en.t.Stats()
				read, write := st.BytesReadUsefulData.Int64(), st.BytesWrittenData.Int64()
				if !en.lastSample.IsZero() {
					secs := now.Sub(en.lastSample).Seconds()
					en.down = int64(float64(read-en.lastRead) / secs)
					en.up = int64(float64(write-en.lastWrite) / secs)
				}
				en.lastRead, en.lastWrite, en.lastSample = read, write, now
			}
			e.mu.Unlock()
		}
	}
}

func normHash(h string) string { return strings.ToLower(strings.TrimSpace(h)) }

func (e *embeddedEngine) lookupLocked(hash string) (*entry, error) {
	en, ok := e.entries[normHash(hash)]
	if !ok {
		return nil, fmt.Errorf("torrent introuvable : %s", hash)
	}
	return en, nil
}

func (e *embeddedEngine) add(r record) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return "", errors.New("le moteur torrent est arrêté")
	}
	if _, ok := e.entries[r.Hash]; ok {
		return r.Hash, nil // already there: same as Transmission's duplicate
	}
	r.Added = time.Now()
	en := &entry{record: r}
	// Saved first, so an active torrent is always one that survives a restart.
	if err := e.saveLocked(en); err != nil {
		return "", err
	}
	e.entries[r.Hash] = en
	if err := e.activateLocked(en); err != nil {
		delete(e.entries, r.Hash)
		e.db.Update(func(tx *bbolt.Tx) error {
			return tx.Bucket(torrentsBucket).Delete([]byte(r.Hash))
		})
		return "", err
	}
	return r.Hash, nil
}

func (e *embeddedEngine) AddMetainfo(data []byte, dir string) (string, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("fichier .torrent illisible : %w", err)
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return "", fmt.Errorf("fichier .torrent illisible : %w", err)
	}
	return e.add(record{
		Hash:     mi.HashInfoBytes().HexString(),
		Dir:      dir,
		Metainfo: data,
		Name:     info.BestName(),
		Size:     info.TotalLength(),
	})
}

func (e *embeddedEngine) AddMagnet(uri, dir string) (string, error) {
	spec, err := torrent.TorrentSpecFromMagnetUri(uri)
	if err != nil {
		return "", fmt.Errorf("lien magnet invalide : %w", err)
	}
	return e.add(record{
		Hash:   spec.InfoHash.HexString(),
		Dir:    dir,
		Magnet: uri,
		Name:   spec.DisplayName,
	})
}

func (e *embeddedEngine) Get(hash string) (Torrent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, err := e.lookupLocked(hash)
	if err != nil {
		return Torrent{}, err
	}
	return e.toTorrentLocked(en), nil
}

func (e *embeddedEngine) List() ([]Torrent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Torrent, 0, len(e.entries))
	for _, en := range e.entries {
		out = append(out, e.toTorrentLocked(en))
	}
	return out, nil
}

func (e *embeddedEngine) toTorrentLocked(en *entry) Torrent {
	tr := Torrent{
		Hash:  en.Hash,
		Name:  en.Name,
		Size:  en.Size,
		ETA:   -1,
		Added: en.Added,
	}
	done := en.Completed
	t := en.t
	switch {
	case en.err != "":
		tr.State, tr.Error = Error, en.err
	case en.Done:
		tr.State, done = Done, en.Size
	case t == nil:
		tr.State = Paused
	default:
		tr.State = Downloading
		st := t.Stats()
		if t.Info() != nil {
			tr.Name, tr.Size = t.Name(), t.Length()
			done = t.BytesCompleted()
			// Hashing before any data arrived is the initial check of what is
			// already on disk; later hashing is just new pieces being verified.
			if st.BytesReadUsefulData.Int64() == 0 && hashing(t) {
				tr.State = Checking
			}
		} else if tr.Name == "" {
			tr.Name = t.Name()
		}
		tr.Peers, tr.Seeders = st.ActivePeers, st.ConnectedSeeders
		tr.Down, tr.Up = en.down, en.up
	}
	if tr.Name != "" {
		tr.Path = filepath.Join(en.Dir, tr.Name)
	}
	if tr.Size > 0 {
		tr.Left = max(tr.Size-done, 0)
		tr.Progress = float64(done) / float64(tr.Size)
		if tr.State == Downloading && tr.Down > 0 {
			tr.ETA = tr.Left / tr.Down
		}
	}
	return tr
}

// hashing reports whether some pieces are being checked against their hash.
func hashing(t *torrent.Torrent) bool {
	for _, r := range t.PieceStateRuns() {
		if r.Hashing || r.QueuedForHash {
			return true
		}
	}
	return false
}

func (e *embeddedEngine) Start(hashes ...string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, h := range hashes {
		en, err := e.lookupLocked(h)
		if err != nil {
			return err
		}
		if en.Done || en.t != nil {
			continue // never restart a finished torrent: that would seed
		}
		en.Paused = false
		if err := e.activateLocked(en); err != nil {
			en.err = err.Error()
			return err
		}
		if err := e.saveLocked(en); err != nil {
			return err
		}
	}
	return nil
}

func (e *embeddedEngine) Stop(hashes ...string) error {
	var drop []*torrent.Torrent
	defer func() {
		for _, t := range drop {
			t.Drop()
		}
	}()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, h := range hashes {
		en, err := e.lookupLocked(h)
		if err != nil {
			return err
		}
		if en.Done {
			continue
		}
		if en.t != nil {
			en.Completed = en.t.BytesCompleted()
			drop = append(drop, en.t)
			en.t = nil
		}
		en.Paused, en.err = true, ""
		en.down, en.up = 0, 0
		if err := e.saveLocked(en); err != nil {
			return err
		}
	}
	e.updateLimiterLocked()
	return nil
}

func (e *embeddedEngine) SetUploadLimit(hash string, kbps int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en, err := e.lookupLocked(hash)
	if err != nil {
		return err
	}
	en.UploadKbps = max(kbps, 0)
	e.updateLimiterLocked()
	return e.saveLocked(en)
}

func (e *embeddedEngine) Remove(hash string, deleteData bool) error {
	e.mu.Lock()
	en, err := e.lookupLocked(hash)
	if err != nil {
		e.mu.Unlock()
		return err
	}
	t := en.t
	en.t = nil
	delete(e.entries, en.Hash)
	e.updateLimiterLocked()
	var info *metainfo.Info
	if t != nil && t.Info() != nil {
		info = t.Info()
	} else if len(en.Metainfo) > 0 {
		if mi, err := metainfo.Load(bytes.NewReader(en.Metainfo)); err == nil {
			if i, err := mi.UnmarshalInfo(); err == nil {
				info = &i
			}
		}
	}
	e.mu.Unlock()
	if t != nil {
		t.Drop()
	}

	err = e.db.Update(func(tx *bbolt.Tx) error {
		if err := tx.Bucket(torrentsBucket).Delete([]byte(en.Hash)); err != nil {
			return err
		}
		ih := metainfo.NewHashFromHex(en.Hash)
		if tx.Bucket(completionBucket).Bucket(ih[:]) != nil {
			return tx.Bucket(completionBucket).DeleteBucket(ih[:])
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("suppression du torrent de la base : %w", err)
	}
	if deleteData && info != nil {
		return deleteTorrentFiles(en.Dir, info)
	}
	return nil
}

// deleteTorrentFiles removes the files listed in info under dir, then the
// directories they leave empty. Nothing else is ever touched.
func deleteTorrentFiles(dir string, info *metainfo.Info) error {
	base, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("suppression des fichiers : %w", err)
	}
	inside := func(p string) bool {
		rel, err := filepath.Rel(base, p)
		return err == nil && rel != "." && !filepath.IsAbs(rel) &&
			rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	var errs []error
	dirs := map[string]bool{}
	for _, f := range info.UpvertedFiles() {
		parts := []string{base}
		if info.BestName() != metainfo.NoName {
			parts = append(parts, info.BestName())
		}
		p := filepath.Join(append(parts, f.BestPath()...)...)
		if !inside(p) {
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("suppression de %s : %w", p, err))
		}
		for d := filepath.Dir(p); inside(d); d = filepath.Dir(d) {
			dirs[d] = true
		}
	}
	// Deepest first; os.Remove only deletes empty directories.
	ordered := make([]string, 0, len(dirs))
	for d := range dirs {
		ordered = append(ordered, d)
	}
	for len(ordered) > 0 {
		deepest := 0
		for i, d := range ordered {
			if len(d) > len(ordered[deepest]) {
				deepest = i
			}
		}
		os.Remove(ordered[deepest])
		ordered = append(ordered[:deepest], ordered[deepest+1:]...)
	}
	return errors.Join(errs...)
}

func (e *embeddedEngine) Close() error {
	e.closeOnce.Do(func() {
		e.mu.Lock()
		e.closed = true
		for _, en := range e.entries {
			if en.t != nil && en.t.Info() != nil {
				en.Completed = en.t.BytesCompleted()
				e.saveLocked(en)
			}
		}
		e.mu.Unlock()
		close(e.stop)
		errs := e.cl.Close()
		e.wg.Wait()
		errs = append(errs, e.db.Close())
		e.closeErr = errors.Join(errs...)
	})
	return e.closeErr
}

// boltCompletion stores piece completion in torrents.db, next to the torrent
// list, using the same layout as anacrolix's own bolt store. Its Close is a
// no-op: the engine owns the database.
type boltCompletion struct{ db *bbolt.DB }

var _ storage.PieceCompletion = (*boltCompletion)(nil)

func pieceKey(i int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(i)) }

func (c *boltCompletion) Get(pk metainfo.PieceKey) (cn storage.Completion, err error) {
	err = c.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket(completionBucket)
		if b == nil {
			return nil
		}
		if b = b.Bucket(pk.InfoHash[:]); b == nil {
			return nil
		}
		switch string(b.Get(pieceKey(pk.Index))) {
		case "c":
			cn.Ok, cn.Complete = true, true
		case "i":
			cn.Ok = true
		}
		return nil
	})
	return
}

func (c *boltCompletion) Set(pk metainfo.PieceKey, complete g.Option[bool]) error {
	return c.db.Update(func(tx *bbolt.Tx) error {
		b, err := tx.Bucket(completionBucket).CreateBucketIfNotExists(pk.InfoHash[:])
		if err != nil {
			return err
		}
		if !complete.Ok {
			return b.Delete(pieceKey(pk.Index))
		}
		v := "i"
		if complete.Value {
			v = "c"
		}
		return b.Put(pieceKey(pk.Index), []byte(v))
	})
}

func (c *boltCompletion) Persistent() bool { return true }
func (c *boltCompletion) Close() error     { return nil }
