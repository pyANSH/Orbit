// SPDX-License-Identifier: GPL-3.0-or-later

// Package cider talks to Cider, an Apple Music player (cider.sh, version 4 or newer), over the API it serves on this
// computer only (127.0.0.1:10767; the docs are at taproom.cider.sh/docs/api):
//
//   - /ws, a WebSocket that says what changed: the song, play and pause, and the position about once a second, a seek
//     included. It needs no token, and says nothing about the song that is already playing when Orbit connects.
//   - /api/v2, for that song and for the controls. It needs a token, which Cider gives when the user allows Orbit in
//     Cider's own dialog (Request), unless the user turned tokens off in Cider.
package cider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/wsclient"
)

// Addr is where Cider serves its API.
const Addr = "127.0.0.1:10767"

const (
	apiWait = 4 * time.Second
	// askWait is a little more than the 2 minutes Cider's dialog waits for the user.
	askWait = 125 * time.Second
	maxBody = 1 << 20
	// seekJump: a position this far from where the song should be is a seek, not a late event.
	seekJump = 1500 * time.Millisecond
)

// ErrToken: Cider wants a token Orbit doesn't have, or no longer takes the one it has.
var ErrToken = errors.New("Cider hasn't allowed Orbithread yet")

// Now is what Cider plays. State is "" until Cider said it.
type Now struct {
	Title, Artist, Album string
	State                string // playing | paused | stopped
	Position, Duration   time.Duration
	At                   time.Time // when Position was right
	ArtURL               string
	Modes
}

// Modes belong to the player, not the song. A missing field does not mean off.
type Modes struct {
	HasShuffle, Shuffle bool
	HasRepeat           bool
	RepeatMode          int // 0 none, 1 one, 2 all
}

// GET /playback returns a boolean and a name. playerStatus events use numbers.
func (m *Modes) shuffle(data json.RawMessage) bool {
	before := *m
	switch string(data) {
	case "false", "0":
		m.Shuffle = false
	case "true", "1":
		m.Shuffle = true
	default:
		return false
	}
	m.HasShuffle = true
	return *m != before
}

func (m *Modes) repeat(data json.RawMessage) bool {
	before := *m
	switch string(data) {
	case `"none"`, "0":
		m.RepeatMode = 0
	case `"one"`, "1":
		m.RepeatMode = 1
	case `"all"`, "2":
		m.RepeatMode = 2
	default:
		return false
	}
	m.HasRepeat = true
	return *m != before
}

// PositionAt is the position at t: a playing song moved on since At.
func (n Now) PositionAt(t time.Time) time.Duration {
	pos := n.Position
	if n.State == model.MediaPlaying && t.After(n.At) {
		pos += t.Sub(n.At)
	}
	if n.Duration > 0 {
		pos = min(pos, n.Duration)
	}
	return pos
}

func (n Now) sameSong(o Now) bool {
	return n.Title == o.Title && n.Artist == o.Artist && n.Album == o.Album
}

// Client follows and controls the Cider on this computer.
type Client struct {
	Addr    string        // Addr but in tests
	Token   func() string // the token from Request ("" = none)
	Changed func()        // called after Now changed in a way a listener should show at once; not on every position

	mu      sync.Mutex
	now     Now
	allowed bool // Cider answered the last API request (with a token, or because it asks for none)
}

// Now is what Cider plays; false when it isn't connected, has no song, or plays one Orbit doesn't know yet.
func (c *Client) Now() (Now, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.now
	return n, n.Title != "" && (n.State == model.MediaPlaying || n.State == model.MediaPaused)
}

// Allowed reports whether Cider takes Orbit's API requests, so whether the controls work.
func (c *Client) Allowed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.allowed
}

// Follow keeps Now up to date over one connection, until ctx ends or Cider closes it. Now is empty afterwards.
func (c *Client) Follow(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, apiWait)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dctx, "tcp", c.Addr)
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(apiWait))
	ws, err := wsclient.Handshake(conn, c.Addr, "/ws")
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	context.AfterFunc(ctx, func() { ws.Close() })
	defer func() {
		stop() // before Now is emptied: a Refresh still on its way changes nothing then
		c.set(func(n *Now) bool { *n = Now{}; return true })
	}()
	go c.Refresh(ctx) // after the WebSocket is open, so no change falls between the two
	for {
		b, err := ws.ReadMessage()
		if err != nil {
			return err
		}
		var m struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if json.Unmarshal(b, &m) == nil {
			c.set(func(n *Now) bool { return n.apply(m.Event, m.Data, time.Now()) })
		}
	}
}

// set changes Now with f and calls Changed when f says so.
func (c *Client) set(f func(*Now) bool) {
	c.mu.Lock()
	changed := f(&c.now)
	c.mu.Unlock()
	if changed && c.Changed != nil {
		c.Changed()
	}
}

// song is a track as Cider's API and events describe it.
type song struct {
	Name     string  `json:"name"`
	Artist   string  `json:"artistName"`
	Album    string  `json:"albumName"`
	Duration float64 `json:"durationInMillis"`
	Artwork  struct {
		URL string `json:"url"`
	} `json:"artwork"`
}

func seconds(s float64) time.Duration { return time.Duration(max(s, 0) * float64(time.Second)) }

func (s *song) now() Now {
	return Now{Title: s.Name, Artist: s.Artist, Album: s.Album, ArtURL: s.Artwork.URL,
		Duration: time.Duration(max(s.Duration, 0) * float64(time.Millisecond))}
}

// play makes s the song (nil or nameless = none) and reports whether it is another one. Cider announces a song twice.
func (n *Now) play(s *song, at time.Time) bool {
	next := Now{}
	if s != nil && s.Name != "" {
		next = s.now()
	}
	if next.sameSong(*n) {
		return false
	}
	next.State, next.At, next.Modes = n.State, at, n.Modes
	*n = next
	return true
}

// moveTo is Cider saying the position; true when the song isn't where it should be by now.
func (n *Now) moveTo(sec float64, at time.Time) bool {
	pos := seconds(sec)
	if n.Duration > 0 {
		pos = min(pos, n.Duration)
	}
	jump := (pos - n.PositionAt(at)).Abs() > seekJump
	n.Position, n.At = pos, at
	return jump
}

// setState takes one of the states the API names; others (MusicKit's loading, seeking…) pass by.
func (n *Now) setState(state string, at time.Time) bool {
	switch state {
	case model.MediaPlaying, model.MediaPaused, model.MediaStopped:
	default:
		return false
	}
	if n.State == state {
		return false
	}
	n.Position, n.At, n.State = n.PositionAt(at), at, state
	return true
}

// apply is one event of /ws, received at at; true when a listener should show it at once.
func (n *Now) apply(event string, data json.RawMessage, at time.Time) bool {
	switch event {
	case "playerStatus.shuffleModeDidChange":
		return n.shuffle(data)
	case "playerStatus.repeatModeDidChange":
		return n.repeat(data)
	case "playbackStatus.nowPlayingItemDidChange":
		var s *song
		if json.Unmarshal(data, &s) != nil {
			return false
		}
		return n.play(s, at)
	case "playbackStatus.playbackStateDidChange":
		var d struct {
			Attributes *song  `json:"attributes"`
			State      string `json:"state"`
			Anchor     *struct {
				Current float64 `json:"currentTime"`
			} `json:"anchor"`
		}
		if json.Unmarshal(data, &d) != nil {
			return false
		}
		changed := false
		if d.Attributes != nil && d.Attributes.Name != "" {
			changed = n.play(d.Attributes, at)
		}
		changed = n.setState(d.State, at) || changed
		if d.Anchor != nil { // after a crossfade the new song is already some seconds in
			changed = n.moveTo(d.Anchor.Current, at) || changed
		}
		return changed
	case "playbackStatus.playbackTimeDidChange":
		var d struct {
			Current *float64 `json:"currentPlaybackTime"`
			Playing *bool    `json:"isPlaying"`
		}
		if json.Unmarshal(data, &d) != nil {
			return false
		}
		changed := false
		if d.Playing != nil && n.State != model.MediaStopped {
			state := model.MediaPaused
			if *d.Playing {
				state = model.MediaPlaying
			}
			changed = n.setState(state, at)
		}
		if d.Current != nil {
			changed = n.moveTo(*d.Current, at) || changed
		}
		return changed
	}
	return false
}

// ---- the API --------------------------------------------------------------------------------------------------

var httpClient = &http.Client{
	Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, // this computer only: never through a proxy
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // the token goes nowhere else
	},
}

// apiErr is an error of Cider's API: {"error":{"code","message"}}, or {"error":"CODE"} for a missing token.
type apiErr struct {
	status int
	code   string
	msg    string
}

func (e *apiErr) Error() string {
	if e.msg != "" {
		return "Cider: " + e.msg
	}
	if e.code != "" {
		return "Cider: " + e.code
	}
	return fmt.Sprintf("Cider answered %d", e.status)
}

func readErr(status int, body []byte) *apiErr {
	e := &apiErr{status: status}
	var flat struct {
		Error string `json:"error"`
	}
	var full struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &flat) == nil {
		e.code = flat.Error
	} else if json.Unmarshal(body, &full) == nil {
		e.code, e.msg = full.Error.Code, full.Error.Message
	}
	return e
}

func call(ctx context.Context, method, addr, path, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("apptoken", token)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return readErr(resp.StatusCode, b)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// api is call with Orbit's token; it keeps Allowed up to date.
func (c *Client) api(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, apiWait)
	defer cancel()
	token := ""
	if c.Token != nil {
		token = c.Token()
	}
	err := call(ctx, method, c.Addr, path, token, in, out)
	var ae *apiErr
	if errors.As(err, &ae) && (ae.code == "UNAUTHORIZED_APP_TOKEN" || ae.code == "INSUFFICIENT_SCOPE") {
		err = ErrToken
	}
	if err == nil || errors.Is(err, ErrToken) {
		c.mu.Lock()
		revoked := c.allowed && err != nil
		c.allowed = err == nil
		c.mu.Unlock()
		if revoked && c.Changed != nil {
			c.Changed()
		}
	}
	return err
}

// Refresh asks for the song that plays now (the events only tell of the next one).
func (c *Client) Refresh(ctx context.Context) error {
	var r struct {
		Data struct {
			State   string          `json:"state"`
			Song    *song           `json:"nowPlaying"`
			Shuffle json.RawMessage `json:"shuffleMode"`
			Repeat  json.RawMessage `json:"repeatMode"`
			Time    *struct {
				Current float64 `json:"currentTime"`
			} `json:"time"`
		} `json:"data"`
	}
	err := c.api(ctx, http.MethodGet, "/api/v2/playback", nil, &r)
	if err != nil {
		return err
	}
	at := time.Now()
	c.set(func(n *Now) bool {
		if ctx.Err() != nil {
			return false
		}
		n.play(r.Data.Song, at)
		n.setState(r.Data.State, at)
		n.Modes = Modes{}
		n.shuffle(r.Data.Shuffle)
		n.repeat(r.Data.Repeat)
		if r.Data.Time != nil {
			n.moveTo(r.Data.Time.Current, at)
		}
		return true
	})
	return nil
}

// SetShuffle and SetRepeat set an explicit state so two quick presses based on
// the same reading can't undo each other. The API only needs Playback access.
func (c *Client) SetShuffle(ctx context.Context, on bool) error {
	if err := c.api(ctx, http.MethodPut, "/api/v2/playback/shuffle", map[string]bool{"enabled": on}, nil); err != nil {
		return err
	}
	c.set(func(n *Now) bool {
		changed := n.HasShuffle && n.Shuffle != on
		if changed {
			n.Shuffle = on
		}
		return changed
	})
	return nil
}

func (c *Client) SetRepeat(ctx context.Context, mode int) error {
	modes := [...]string{"none", "one", "all"}
	if mode < 0 || mode >= len(modes) {
		return errors.New("unknown repeat mode")
	}
	if err := c.api(ctx, http.MethodPut, "/api/v2/playback/repeat", map[string]string{"mode": modes[mode]}, nil); err != nil {
		return err
	}
	c.set(func(n *Now) bool {
		changed := n.HasRepeat && n.RepeatMode != mode
		if changed {
			n.RepeatMode = mode
		}
		return changed
	})
	return nil
}

// Do runs a media action (model.Media*); pos is for a seek. ErrToken when Cider hasn't allowed Orbit.
func (c *Client) Do(ctx context.Context, action string, pos time.Duration) error {
	path, ok := map[string]string{model.MediaPlayPause: "toggle", model.MediaPlay: "play", model.MediaPause: "pause",
		model.MediaStop: "stop", model.MediaNext: "next", model.MediaPrevious: "previous", model.MediaSeek: "seek"}[action]
	if !ok {
		return fmt.Errorf("unknown media action %q", action)
	}
	in := map[string]any{}
	if action == model.MediaSeek {
		in["position"] = max(pos, 0).Seconds()
	}
	return c.api(ctx, http.MethodPost, "/api/v2/playback/"+path, in, nil)
}

// Request asks Cider for a token. Cider shows the user its own dialog, naming app, and this waits for the answer.
func (c *Client) Request(ctx context.Context, app string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askWait)
	defer cancel()
	var r struct {
		Data struct {
			Token  string   `json:"token"`
			Scopes []string `json:"scopes"`
		} `json:"data"`
	}
	in := map[string]any{"app_name": app, "scopes": []string{"playback"}}
	err := call(ctx, http.MethodPost, c.Addr, "/api/v2/auth/request", "", in, &r)
	var ae *apiErr
	switch {
	case errors.As(err, &ae):
		switch ae.code {
		case "AUTH_REQUEST_DENIED":
			return "", errors.New("Cider's question was answered with no")
		case "AUTH_REQUEST_TIMEOUT":
			return "", errors.New("nobody answered Cider's question in time")
		case "AUTH_REQUEST_BUSY":
			return "", errors.New("Cider is already asking about an app: answer that first")
		case "AUTH_REQUEST_COOLDOWN", "AUTH_REQUEST_BANNED":
			return "", errors.New("Cider was asked too often: try again later")
		}
		return "", err
	case err != nil:
		return "", err
	case r.Data.Token == "" || len(r.Data.Token) > 1024:
		return "", errors.New("Cider gave no token")
	}
	return r.Data.Token, nil
}

// ---- cover art ------------------------------------------------------------------------------------------------

// artSize is the last part of an Apple Music cover's address: its size, crop and format.
var artSize = regexp.MustCompile(`/(\d+x\d+|\{w\}x\{h\})[^/]*$`)

// ArtURL is the address of a 640×640 JPEG (platform.CoverSize) of a cover, or "" when raw isn't on Apple's cover servers.
func ArtURL(raw string) string {
	raw = artSize.ReplaceAllString(raw, "/640x640bb.jpg")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !strings.HasSuffix(u.Hostname(), ".mzstatic.com") {
		return ""
	}
	return u.String()
}

// Art downloads a song's cover (at most max bytes) from Apple's cover servers, where Cider itself gets it. nil, nil
// when it has none there.
func Art(ctx context.Context, raw string, max int64) ([]byte, error) {
	addr := ArtURL(raw)
	if addr == "" {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	resp, err := artClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("cover: " + resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

var artClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
