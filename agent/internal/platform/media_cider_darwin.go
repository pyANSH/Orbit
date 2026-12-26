// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"orbit/internal/cider"
)

// Cider on a Mac (PROTOCOL 22.5). It has no Apple events and posts no notifications, but it serves an API on this Mac
// (internal/cider) that says at once what changed, seeks included. Orbit connects to it while Cider runs and never
// starts it. Without the user's OK in Cider, Orbit knows a song only from the next change on and can't control it.

// ciderApp is Cider's place among the players; it has no scripts.
var ciderApp = mediaApp{bundle: "sh.cider.cider", name: "Cider"}

const (
	ciderEvery   = 3 * time.Second // how often Orbit looks whether Cider runs, and connects again
	ciderArtWait = 2 * time.Second
	ciderFile    = "cider.bin" // the token, protected like the pairing tokens
)

var ciderClient = &cider.Client{Addr: cider.Addr}

func init() { ciderClient.Token, ciderClient.Changed = ciderToken.get, ciderChanged }

var ciderOnce sync.Once

func ciderRunning() bool { return bundleRunning(ciderApp.bundle) }

// ciderStart follows Cider for as long as Orbit runs.
func ciderStart() {
	ciderOnce.Do(func() {
		go func() {
			last := ""
			for ; ; time.Sleep(ciderEvery) {
				if !ciderRunning() {
					last = ""
					continue
				}
				// The same failure is logged once: its API can be off in Cider's settings.
				if err := ciderClient.Follow(context.Background()); err != nil && err.Error() != last {
					last = err.Error()
					log.Printf("media: Cider: %v", err)
				}
			}
		}()
	})
}

// ciderReading is what Cider plays as a session; nil when it has none.
func ciderReading() *MediaInfo {
	n, ok := ciderClient.Now()
	if !ok {
		return nil
	}
	can := ciderClient.Allowed()
	return &MediaInfo{AUMID: ciderApp.bundle, App: ciderApp.name, Title: n.Title, Artist: n.Artist, Album: n.Album,
		State: n.State, Position: n.Position, Duration: n.Duration, At: n.At, CanPrev: can, CanNext: can,
		CanSeek: can && n.Duration > 0}
}

// ciderChanged is Cider saying something changed.
func ciderChanged() {
	macMedia.Lock()
	macMedia.read[ciderApp.bundle] = ciderReading()
	mediaPick()
	macMedia.Unlock()
	mediaChanged()
}

// ciderArt downloads the current song's cover. Caller holds macMedia.
func ciderArt() ([]byte, error) {
	n, ok := ciderClient.Now()
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), ciderArtWait)
	defer cancel()
	return cider.Art(ctx, n.ArtURL, maxArtIn)
}

func ciderControl(action string, pos time.Duration) error {
	err := ciderClient.Do(context.Background(), action, pos)
	if errors.Is(err, cider.ErrToken) {
		return errors.New("connect Cider first in Settings → Island")
	}
	return err
}

// ReadIslandModes only decorates this Mac's Cider track. These details are not
// part of the shared now-playing protocol or available for another device.
func ReadIslandModes(item *MediaIslandItem) {
	if !item.Local || item.App != ciderApp.name || !ciderClient.Allowed() {
		return
	}
	n, ok := ciderClient.Now()
	if !ok || item.Title != n.Title || item.Artist != n.Artist || item.Album != n.Album {
		return
	}
	item.CanShuffle, item.Shuffle = n.HasShuffle, n.Shuffle
	item.CanRepeat, item.RepeatMode = n.HasRepeat, n.RepeatMode
}

func ciderMode(action string, seen MediaIslandItem) error {
	cur := MediaIslandItem{Local: seen.Local, App: seen.App, Title: seen.Title, Artist: seen.Artist, Album: seen.Album}
	ReadIslandModes(&cur)
	switch action {
	case IslandShuffle:
		if seen.CanShuffle && cur.CanShuffle && cur.Shuffle == seen.Shuffle {
			return ciderClient.SetShuffle(context.Background(), !seen.Shuffle)
		}
	case IslandRepeat:
		if seen.CanRepeat && cur.CanRepeat && cur.RepeatMode == seen.RepeatMode {
			return ciderClient.SetRepeat(context.Background(), (seen.RepeatMode+1)%3)
		}
	}
	return ErrNoMedia
}

// ---- the user's OK --------------------------------------------------------------------------------------------

// ciderToken is the token Cider gave Orbit, kept protected in DataDir.
var ciderToken ciderTokenStore

type ciderTokenStore struct {
	mu   sync.Mutex
	read bool
	tok  string
}

func (t *ciderTokenStore) path() string { return filepath.Join(DataDir(), ciderFile) }

func (t *ciderTokenStore) get() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.read {
		return t.tok
	}
	b, err := os.ReadFile(t.path())
	if err == nil {
		b, err = UnprotectSecret(b)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("media: Cider's token: %v", err)
		return "" // not read: the Keychain may answer next time
	}
	t.read, t.tok = true, string(b)
	return t.tok
}

// set keeps tok; "" forgets it.
func (t *ciderTokenStore) set(tok string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tok == "" {
		if err := os.Remove(t.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		b, err := ProtectSecret([]byte(tok))
		if err != nil {
			return err
		}
		if err := os.WriteFile(t.path(), b, 0o600); err != nil {
			return err
		}
	}
	t.read, t.tok = true, tok
	return nil
}

// Cider is the Cider app on this Mac.
func Cider() CiderStatus {
	s := CiderStatus{Running: ciderRunning(), Token: ciderToken.get() != ""}
	s.Connected = s.Running && ciderClient.Allowed()
	s.Here = s.Running || s.Token
	return s
}

// ConnectCider has Cider ask the user to allow Orbithread, waits for the answer and keeps the token.
func ConnectCider(ctx context.Context) error {
	if !ciderRunning() {
		return errors.New("open Cider first")
	}
	tok, err := ciderClient.Request(ctx, "Orbithread")
	if err != nil {
		return err
	}
	if err := ciderToken.set(tok); err != nil {
		return err
	}
	err = ciderClient.Refresh(ctx)
	if errors.Is(err, cider.ErrToken) {
		return errors.New("Cider didn't allow playback: connect again and leave Playback ticked")
	}
	return err
}

// DisconnectCider forgets the token. It stays listed in Cider's settings until the user removes it there.
func DisconnectCider() error {
	if err := ciderToken.set(""); err != nil {
		return err
	}
	ciderClient.Refresh(context.Background()) // Allowed is what Cider says without a token
	return nil
}
