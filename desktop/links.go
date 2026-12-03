package main

import (
	"log"
	"sync"
	"time"

	"github.com/abroudoux/todown/internal/deeplink"
)

// LinkEvent tells the main window that a todown link arrived: it takes it
// with Todown.TakeLink and opens the add sheet on it.
const LinkEvent = "link:open"

// linkInbox holds the Letterboxd link of the last todown link received
// (browser click: at launch, from a second instance, or an Apple event)
// until the window takes it: a link that comes before the window is ready
// is not lost.
type linkInbox struct {
	mu      sync.Mutex
	pending string
	last    string
	lastAt  time.Time
	notify  func() // emits LinkEvent and shows the window
}

// put parses raw (a todown link) and keeps its Letterboxd link. The same
// link twice within a few seconds (two OS paths for one click) counts once.
func (b *linkInbox) put(raw string) {
	link, err := deeplink.Parse(raw)
	if err != nil {
		log.Printf("lien ignoré : %v", err)
		return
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
