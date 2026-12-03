package main

import (
	"log"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/deeplink"
)

// LinkEvent tells the main window that a todown link or a .torrent file
// arrived: it takes it with Todown.TakeLink and opens the add sheet on it.
const LinkEvent = "link:open"

// linkInbox holds the Letterboxd link of the last todown link received
// (browser click: at launch, from a second instance, or an Apple event), or
// the path of the last .torrent file opened with the app (« Ouvrir avec
// todown »), until the window takes it: what comes before the window is
// ready is not lost. The window tells them apart by the .torrent suffix.
type linkInbox struct {
	mu      sync.Mutex
	pending string
	last    string
	lastAt  time.Time
	notify  func() // emits LinkEvent and shows the window
}

// put keeps the Letterboxd link of raw (a todown link) or, when raw is an
// existing .torrent file, its absolute path. The same link twice within a
// few seconds (two OS paths for one click) counts once.
func (b *linkInbox) put(raw string) {
	link := deeplink.FindTorrent([]string{raw})
	if link == "" {
		l, err := deeplink.Parse(raw)
		if err != nil {
			log.Printf("lien ignoré : %v", err)
			return
		}
		link = l
	}
	b.mu.Lock()
	if link == b.last && time.Since(b.lastAt) < 3*time.Second {
		b.mu.Unlock()
		return
	}
	b.pending, b.last, b.lastAt = link, link, time.Now()
	notify := b.notify
	b.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// take returns the pending link ("" when none) and forgets it.
func (b *linkInbox) take() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.pending
	b.pending = ""
	return l
}
