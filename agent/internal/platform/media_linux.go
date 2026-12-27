// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Now playing and media control on Linux through MPRIS (org.mpris.MediaPlayer2.* on the session bus): Spotify,
// browsers (Chrome, Firefox), VLC, Rhythmbox, mpv with mpv-mpris, … The player shown is the first one playing,
// else the first paused one, in bus-name order.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"orbit/internal/model"
)

const (
	mprisPrefix = "org.mpris.MediaPlayer2."
	mprisPath   = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	mprisPlayer = "org.mpris.MediaPlayer2.Player"
)

type mprisReading struct {
	bus   string
	props map[string]dbus.Variant
	state string
}

// mprisPlayers reads every player's Player properties.
func mprisPlayers() ([]mprisReading, error) {
	conn, err := sessionBus()
	if err != nil {
		return nil, ErrUnsupported
	}
	names, err := dbusNames(conn)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []mprisReading
	for _, n := range names {
		if !strings.HasPrefix(n, mprisPrefix) {
			continue
		}
		p, err := dbusProps(conn, n, mprisPath, mprisPlayer)
		if err != nil {
			continue
		}
		out = append(out, mprisReading{bus: n, props: p, state: mprisState(vString(p["PlaybackStatus"]))})
	}
	return out, nil
}

// activePlayer is the player to show and control (nil = none).
func activePlayer() (*mprisReading, error) {
	players, err := mprisPlayers()
	if err != nil {
		return nil, err
	}
	states := make([]string, len(players))
	for i, p := range players {
		states[i] = p.state
	}
	i := mprisPick(states)
	if i < 0 {
		return nil, nil
	}
	return &players[i], nil
}

// NowPlaying reads the active player; nil, nil when there is none. Art is read only when the track changed.
func NowPlaying(artKey string) (*MediaInfo, error) {
	p, err := activePlayer()
	if err != nil || p == nil {
		return nil, err
	}
	raw, _ := p.props["Metadata"].Value().(map[string]dbus.Variant)
	plain := make(map[string]any, len(raw))
	for k, v := range raw {
		plain[k] = v.Value()
	}
	meta := parseMprisMeta(plain)
	info := &MediaInfo{AUMID: p.bus, Title: CleanDisplay(meta.Title, 200), Artist: CleanDisplay(strings.Join(meta.Artists, ", "), 200),
		Album: CleanDisplay(meta.Album, 200), State: p.state, Duration: meta.Length, At: time.Now(),
		CanPrev: vBool(p.props["CanGoPrevious"]), CanNext: vBool(p.props["CanGoNext"]), CanSeek: vBool(p.props["CanSeek"])}
	if conn, err := sessionBus(); err == nil {
		if v, err := dbusProp(conn, p.bus, mprisPath, "org.mpris.MediaPlayer2", "Identity"); err == nil {
			info.App = CleanDisplay(vString(v), 40)
		}
		// Position isn't cached by most players' PropertiesChanged, so it is read on its own.
		if v, err := dbusProp(conn, p.bus, mprisPath, mprisPlayer, "Position"); err == nil {
			if us := vInt64(v); us > 0 {
				info.Position = time.Duration(us) * time.Microsecond
			}
		}
	}
	if info.App == "" {
		info.App = mprisApp(p.bus)
	}
	if artKey != ArtSkip && info.Key() != artKey && meta.ArtURL != "" {
		info.ArtRead = true
		if raw, err := readArt(meta.ArtURL); err == nil {
			info.setArt(raw)
		}
	}
	return info, nil
}

// readArt reads a player's mpris:artUrl: a local file (browsers and most players) or an https URL (Spotify).
func readArt(raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "file":
		f, err := os.Open(u.Path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
			return nil, errors.New("art: not a file")
		}
		return io.ReadAll(io.LimitReader(f, maxArtIn))
	case "https":
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New("art: " + resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, maxArtIn))
	}
	return nil, errors.New("art: unsupported URL")
}

// MediaControl controls the active player (model.Media* actions); ErrNoMedia without one.
func MediaControl(action string, pos time.Duration) error {
	p, err := activePlayer()
	if err != nil {
		return err
	}
	if p == nil {
		return ErrNoMedia
	}
	conn, err := sessionBus()
	if err != nil {
		return err
	}
	call := func(method string, args ...any) error {
		return dbusCall(conn, p.bus, mprisPath, mprisPlayer+"."+method, nil, args...)
	}
	switch action {
	case model.MediaPlayPause:
		return call("PlayPause")
	case model.MediaPlay:
		return call("Play")
	case model.MediaPause:
		return call("Pause")
	case model.MediaStop:
		return call("Stop")
	case model.MediaNext:
		return call("Next")
	case model.MediaPrevious:
		return call("Previous")
	case model.MediaSeek:
		raw, _ := p.props["Metadata"].Value().(map[string]dbus.Variant)
		track, _ := raw["mpris:trackid"].Value().(dbus.ObjectPath)
		if track == "" {
			if s, ok := raw["mpris:trackid"].Value().(string); ok {
				track = dbus.ObjectPath(s)
			}
		}
		if track.IsValid() && track != "" {
			if err := call("SetPosition", track, pos.Microseconds()); err == nil {
				return nil
			}
		}
		var cur int64
		if v, err := dbusProp(conn, p.bus, mprisPath, mprisPlayer, "Position"); err == nil {
			cur = vInt64(v)
		}
		return call("Seek", pos.Microseconds()-cur)
	}
	return ErrUnsupported
}
