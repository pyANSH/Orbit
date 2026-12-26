// SPDX-License-Identifier: GPL-3.0-or-later

package cider

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/model"
)

// The events as Cider 4.1 sends them (fields Orbit doesn't read left out).
const (
	art      = "https://is1-ssl.mzstatic.com/image/thumb/Music122/v4/58/4e/90/cover.rgb.jpg/600x600bb.png"
	itemData = `{"albumName":"Summerhits 2022","artistName":"Avicii","artwork":{"height":1200,"url":"` + art + `","width":1200},"durationInMillis":157202,"name":"SOS (feat. Aloe Blacc)"}`
	stateFmt = `{"attributes":` + itemData + `,"state":"STATE","anchor":{"startEpochMs":1798095562236,"currentTime":3.887891,"duration":157.202}}`
)

func event(n *Now, kind, data string, at time.Time) bool {
	return n.apply("playbackStatus."+kind, json.RawMessage(data), at)
}

func TestApply(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var n Now
	if !event(&n, "playbackTimeDidChange", `{"currentPlaybackTime":118,"currentPlaybackDuration":209.7,"isPlaying":true}`, t0) || n.State != model.MediaPlaying || n.Title != "" {
		t.Fatalf("connected mid-song: %+v", n)
	}
	if !event(&n, "nowPlayingItemDidChange", itemData, t0) {
		t.Fatal("a new song isn't a change")
	}
	want := Now{Title: "SOS (feat. Aloe Blacc)", Artist: "Avicii", Album: "Summerhits 2022", State: model.MediaPlaying,
		Duration: 157202 * time.Millisecond, At: t0, ArtURL: art}
	if n != want {
		t.Fatalf("song = %+v", n)
	}
	// After a crossfade the song starts some seconds in; then Cider announces it again.
	if !event(&n, "playbackStateDidChange", strings.Replace(stateFmt, "STATE", "playing", 1), t0) || n.Position != seconds(3.887891) {
		t.Fatalf("crossfade: %+v", n)
	}
	if event(&n, "nowPlayingItemDidChange", itemData, t0) || n.Position != seconds(3.887891) {
		t.Fatalf("announced twice: %+v", n)
	}
	// The position as expected is no news; a seek is.
	if event(&n, "playbackTimeDidChange", `{"currentPlaybackTime":5.9,"isPlaying":true}`, t0.Add(2*time.Second)) || n.Position != seconds(5.9) {
		t.Fatalf("tick: %+v", n)
	}
	if !event(&n, "playbackTimeDidChange", `{"currentPlaybackTime":90,"isPlaying":true}`, t0.Add(3*time.Second)) || n.Position != 90*time.Second {
		t.Fatalf("seek: %+v", n)
	}
	// Paused, it stands still.
	if !event(&n, "playbackStateDidChange", `{"state":"paused"}`, t0.Add(5*time.Second)) || n.PositionAt(t0.Add(time.Hour)) != 92*time.Second {
		t.Fatalf("paused: %+v", n)
	}
	for _, c := range [][2]string{{"playbackStateDidChange", `{"state":"loading"}`}, {"nowPlayingStatusDidChange", `{"inLibrary":true}`},
		{"playbackTimeDidChange", `"?"`}, {"nowPlayingItemDidChange", `7`}} {
		if was := n; event(&n, c[0], c[1], t0) || n != was {
			t.Errorf("%v changed it to %+v", c, n)
		}
	}
	if !event(&n, "nowPlayingItemDidChange", `null`, t0) || n.Title != "" {
		t.Fatalf("no song: %+v", n)
	}
}

func TestArtURL(t *testing.T) {
	small := "https://is1-ssl.mzstatic.com/image/thumb/Music122/v4/58/4e/90/cover.rgb.jpg/192x192bb.jpg"
	for in, want := range map[string]string{
		art: small,
		"https://is1-ssl.mzstatic.com/image/thumb/Music122/v4/58/4e/90/cover.rgb.jpg/{w}x{h}{c}.{f}": small,
		"http://is1-ssl.mzstatic.com/a/600x600bb.png":                                                "",
		"https://mzstatic.com.example.org/a/600x600bb.png":                                           "",
		"https://user@is1-ssl.mzstatic.com/a/600x600bb.png":                                          "",
		"https://127.0.0.1/a.png":                                                                    "", "file:///etc/passwd": "", "": "",
	} {
		if got := ArtURL(in); got != want {
			t.Errorf("ArtURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// fake is a Cider that wants token "good" and plays one song.
type fake struct {
	mu    sync.Mutex
	calls []string
	send  chan string // WebSocket messages; closed = Cider quits
	auth  string      // the answer to a token request
	code  int
	modes string // optional GET /playback fields
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/ws":
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		conn, brw, _ := w.(http.Hijacker).Hijack()
		defer conn.Close()
		brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
			base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
		brw.Flush()
		for m := range f.send {
			writeFrame(brw.Writer, m)
		}
	case "/api/v2/auth/request":
		w.WriteHeader(f.code)
		io.WriteString(w, f.auth)
	default:
		if r.Header.Get("apptoken") != "good" {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":"UNAUTHORIZED_APP_TOKEN"}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path+" "+string(b))
		f.mu.Unlock()
		io.WriteString(w, `{"data":{"state":"paused","nowPlaying":`+itemData+`,"time":{"currentTime":45.2,"duration":157.2}`+f.modes+`}}`)
	}
}

func writeFrame(w *bufio.Writer, m string) {
	w.Write([]byte{0x81, 126, byte(len(m) >> 8), byte(len(m))})
	w.WriteString(m)
	w.Flush()
}

func start(t *testing.T, token string) (*fake, *Client, chan struct{}) {
	f := &fake{send: make(chan string)}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	changed := make(chan struct{}, 32)
	c := &Client{Addr: srv.Listener.Addr().String(), Token: func() string { return token }, Changed: func() { changed <- struct{}{} }}
	return f, c, changed
}

func wait(t *testing.T, changed chan struct{}, what string, ok func() bool) {
	t.Helper()
	for end := time.After(5 * time.Second); !ok(); {
		select {
		case <-changed:
		case <-end:
			t.Fatal("never: " + what)
		}
	}
}

func TestFollow(t *testing.T) {
	f, c, changed := start(t, "good")
	done := make(chan error, 1)
	go func() { done <- c.Follow(context.Background()) }()
	wait(t, changed, "the song that already played", func() bool { n, ok := c.Now(); return ok && n.Position == seconds(45.2) })
	if n, _ := c.Now(); n.State != model.MediaPaused || n.Artist != "Avicii" || !c.Allowed() {
		t.Fatalf("now = %+v, allowed %v", n, c.Allowed())
	}
	f.send <- `{"event":"playbackStatus.playbackStateDidChange","data":` + strings.Replace(stateFmt, "STATE", "playing", 1) + `}`
	wait(t, changed, "playing", func() bool { n, _ := c.Now(); return n.State == model.MediaPlaying })
	close(f.send)
	if err := <-done; err == nil {
		t.Fatal("Cider quit without an error")
	}
	if n, ok := c.Now(); ok || n != (Now{}) {
		t.Fatalf("after Cider quit: %+v", n)
	}
}

func TestFollowWithoutToken(t *testing.T) {
	f, c, changed := start(t, "")
	go c.Follow(context.Background())
	f.send <- `{"event":"playbackStatus.playbackStateDidChange","data":` + strings.Replace(stateFmt, "STATE", "playing", 1) + `}`
	wait(t, changed, "the next song", func() bool { _, ok := c.Now(); return ok })
	if err := c.Do(context.Background(), model.MediaNext, 0); !errors.Is(err, ErrToken) || c.Allowed() {
		t.Fatalf("next without a token: %v, allowed %v", err, c.Allowed())
	}
	close(f.send)
}

func TestDo(t *testing.T) {
	f, c, _ := start(t, "good")
	for _, a := range model.MediaActions {
		if err := c.Do(context.Background(), a, 90500*time.Millisecond); err != nil {
			t.Fatalf("%s: %v", a, err)
		}
	}
	want := "POST /api/v2/playback/toggle {}|POST /api/v2/playback/play {}|POST /api/v2/playback/pause {}|POST /api/v2/playback/next {}|" +
		`POST /api/v2/playback/previous {}|POST /api/v2/playback/seek {"position":90.5}|POST /api/v2/playback/stop {}`
	if got := strings.Join(f.calls, "|"); got != want {
		t.Errorf("calls\n%s\nwant\n%s", got, want)
	}
	if c.Do(context.Background(), "volume", 0) == nil {
		t.Error("an unknown action ran")
	}
}

func TestPlayerModes(t *testing.T) {
	ctx := context.Background()
	f, c, _ := start(t, "good")
	f.modes = `,"shuffleMode":false,"repeatMode":"all"`
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	n, ok := c.Now()
	if !ok || n.Modes != (Modes{HasShuffle: true, HasRepeat: true, RepeatMode: 2}) {
		t.Fatalf("playback modes: %+v", n)
	}
	if !n.apply("playerStatus.shuffleModeDidChange", json.RawMessage("1"), n.At) ||
		!n.apply("playerStatus.repeatModeDidChange", json.RawMessage("0"), n.At) ||
		!n.Shuffle || n.RepeatMode != 0 {
		t.Fatalf("player events: %+v", n.Modes)
	}
	if n.apply("playerStatus.repeatModeDidChange", json.RawMessage("3"), n.At) ||
		n.apply("playerStatus.shuffleModeDidChange", json.RawMessage("null"), n.At) {
		t.Fatal("accepted an unknown mode")
	}
	if !n.play(&song{Name: "Another track"}, n.At) || !n.Shuffle || !n.HasRepeat || n.RepeatMode != 0 {
		t.Fatal("changing tracks lost the player's modes")
	}
	if err := c.SetShuffle(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetRepeat(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if n, _ = c.Now(); !n.Shuffle || n.RepeatMode != 1 || c.SetRepeat(ctx, 3) == nil {
		t.Fatalf("set modes: %+v", n.Modes)
	}
	want := `PUT /api/v2/playback/shuffle {"enabled":true}|PUT /api/v2/playback/repeat {"mode":"one"}`
	if got := strings.Join(f.calls[1:], "|"); got != want {
		t.Fatalf("commands %q, want %q", got, want)
	}
	f.modes = ""
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.Now(); n.HasRepeat || n.HasShuffle {
		t.Fatalf("absent capabilities are still shown: %+v", n.Modes)
	}
}

func TestModePermissionRevoked(t *testing.T) {
	_, c, changed := start(t, "good")
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Token = func() string { return "revoked" }
	if err := c.SetShuffle(context.Background(), true); !errors.Is(err, ErrToken) || c.Allowed() || len(changed) != 2 {
		t.Fatalf("revocation: err %v, allowed %v, changes %d", err, c.Allowed(), len(changed))
	}
}

func TestRequest(t *testing.T) {
	f, c, _ := start(t, "")
	f.code, f.auth = 200, `{"data":{"token":"good","scopes":["playback"]}}`
	if tok, err := c.Request(context.Background(), "Orbithread"); err != nil || tok != "good" {
		t.Fatalf("allowed: %q, %v", tok, err)
	}
	f.code, f.auth = 403, `{"error":{"code":"AUTH_REQUEST_DENIED","message":"User denied"}}`
	if tok, err := c.Request(context.Background(), "Orbithread"); err == nil || tok != "" || !strings.Contains(err.Error(), "no") {
		t.Fatalf("denied: %q, %v", tok, err)
	}
}
