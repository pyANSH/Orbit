// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // album art comes as JPEG or PNG, rarely GIF
	"image/jpeg"
	_ "image/png"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MediaInfo is the current media session of this PC (PROTOCOL 22.1), as NowPlaying(artKey) reads it.
//
// Implemented in media_windows.go (GlobalSystemMediaTransportControlsSessionManager, in-process WinRT) and
// media_other.go (ErrUnsupported):
//
//	NowPlaying(artKey string) (*MediaInfo, error) // nil, nil = no media session; Art is read only when
//	                                               // Key() != artKey (the caller already has that track's art)
//	MediaControl(action string, pos time.Duration) error // model.Media* actions of a PC; ErrNoMedia without a session
type MediaInfo struct {
	AUMID    string // SourceAppUserModelId, e.g. "Spotify.exe", "SpotifyAB.SpotifyMusic_zpdnekdrzrea0!Spotify"
	App      string // display name
	Title    string
	Artist   string
	Album    string
	State    string // playing | paused | stopped
	Position time.Duration
	Duration time.Duration // 0 = unknown
	At       time.Time     // when Position was sampled
	CanPrev  bool
	CanNext  bool
	CanSeek  bool
	Art      string // data:image/jpeg;base64,… when read (see artKey)
	Cover    []byte // the same picture as a JPEG of at most CoverSize a side; nil when Art shows all there is
	ArtRead  bool   // Art was read for this call (it may still be empty: the track has none)
}

// Key identifies the track for the art cache.
func (n *MediaInfo) Key() string {
	if n == nil {
		return ""
	}
	return n.AUMID + "\x00" + n.Title + "\x00" + n.Artist + "\x00" + n.Album
}

// CiderStatus is the Cider app on this Mac (Settings → Island). The zero value: Orbit doesn't talk to it here.
type CiderStatus struct {
	Here      bool `json:"here"`      // it runs, or Orbit is connected to it
	Running   bool `json:"running"`   // it runs now
	Connected bool `json:"connected"` // it takes Orbit's requests: the current song and the controls work
	Token     bool `json:"token"`     // Orbit keeps a token from it (Disconnect forgets it)
}

// ErrNoMedia: no app has a media session to control.
var ErrNoMedia = errors.New("nothing is playing")

// Album art limits (PROTOCOL 22.1).
const (
	ArtSize  = 96
	ArtBytes = 24 << 10 // the whole data URI

	CoverSize  = 640
	CoverBytes = 256 << 10

	maxArtIn = 8 << 20 // thumbnail streams read at most this much
	// maxArtPixels caps the decoded size: a few KB of PNG can claim gigapixels (a web page sets the artwork).
	maxArtPixels = 16 << 20
)

// setArt makes n's Art and Cover of a player's picture (JPEG, PNG or GIF); one that can't be used leaves them empty.
func (n *MediaInfo) setArt(raw []byte) {
	src, err := decodeCover(raw)
	if err != nil {
		return
	}
	if n.Art, err = artURI(src); err == nil && src.Bounds().Dx() > ArtSize {
		n.Cover, _ = artJPEG(src, CoverSize, CoverBytes)
	}
}

// ArtDataURI turns a thumbnail (JPEG, PNG or GIF) into a square JPEG data URI of at most ArtSize×ArtSize pixels
// and ArtBytes bytes: centre-cropped to a square, box-filtered down, quality lowered until it fits.
func ArtDataURI(raw []byte) (string, error) {
	src, err := decodeCover(raw)
	if err != nil {
		return "", err
	}
	return artURI(src)
}

// decodeCover is a picture's middle square.
func decodeCover(raw []byte) (*image.RGBA, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxArtPixels {
		return nil, errors.New("art image too large")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	if side <= 0 {
		return nil, errors.New("empty image")
	}
	crop := image.Rect(0, 0, side, side).Add(image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2))
	rgba := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(rgba, rgba.Bounds(), src, crop.Min, draw.Src)
	return rgba, nil
}

func artURI(src *image.RGBA) (string, error) {
	const prefix = "data:image/jpeg;base64,"
	b, err := artJPEG(src, ArtSize, (ArtBytes-len(prefix))/4*3)
	if err != nil {
		return "", err
	}
	return prefix + base64.StdEncoding.EncodeToString(b), nil
}

// artJPEG is a square image as a JPEG of at most size a side and most bytes: its quality is lowered until it fits.
func artJPEG(src *image.RGBA, size, most int) ([]byte, error) {
	if src.Bounds().Dx() > size {
		src = shrink(src, size)
	}
	for q := 85; q >= 25; q -= 15 {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if buf.Len() <= most {
			return buf.Bytes(), nil
		}
	}
	return nil, errors.New("art too large")
}

// shrink box-filters a square RGBA image down to n×n.
func shrink(src *image.RGBA, n int) *image.RGBA {
	side := src.Bounds().Dx()
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		y0, y1 := y*side/n, max((y+1)*side/n, y*side/n+1)
		for x := range n {
			x0, x1 := x*side/n, max((x+1)*side/n, x*side/n+1)
			var r, g, bl, a, cnt uint32
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride:]
				for sx := x0; sx < x1; sx++ {
					p := row[sx*4 : sx*4+4]
					r, g, bl, a = r+uint32(p[0]), g+uint32(p[1]), bl+uint32(p[2]), a+uint32(p[3])
					cnt++
				}
			}
			o := dst.Pix[y*dst.Stride+x*4:]
			o[0], o[1], o[2], o[3] = uint8(r/cnt), uint8(g/cnt), uint8(bl/cnt), uint8(a/cnt)
		}
	}
	return dst
}

// DemoArt is a two-colour diagonal gradient as album art (demo mode).
func DemoArt(a, b color.RGBA) string {
	img := image.NewRGBA(image.Rect(0, 0, ArtSize, ArtSize))
	for y := range ArtSize {
		for x := range ArtSize {
			t := (x + y) * 255 / (2 * (ArtSize - 1))
			mix := func(p, q uint8) uint8 { return uint8((int(p)*(255-t) + int(q)*t) / 255) }
			img.SetRGBA(x, y, color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255})
		}
	}
	s, _ := artURI(img)
	return s
}

// knownApps names common media apps by their AppUserModelID (lower case) when the shell has no name for it.
var knownApps = map[string]string{
	"spotify": "Spotify", "chrome": "Chrome", "msedge": "Edge", "firefox": "Firefox", "308046b0af4a39cb": "Firefox",
	"6f193ccc56814779": "Firefox", "vlc": "VLC", "brave": "Brave", "opera": "Opera", "itunes": "iTunes",
	"foobar2000": "foobar2000", "musicbee": "MusicBee", "aimp": "AIMP", "tidal": "TIDAL", "deezer": "Deezer",
	"microsoft.zunemusic_8wekyb3d8bbwe!microsoft.zunemusic": "Media Player",
	"microsoft.zunevideo_8wekyb3d8bbwe!microsoft.zunevideo": "Films & TV",
	"appleinc.applemusicwin_nzyj5cx40ttqa!app":              "Apple Music",
}

// AppFromAUMID is the best name for a media app from its AppUserModelID alone: a known app, the exe name
// ("Spotify.exe" → "Spotify"), or the application id of a packaged app ("SpotifyAB.SpotifyMusic_…!Spotify").
func AppFromAUMID(aumid string) string {
	id := strings.TrimSpace(aumid)
	if id == "" {
		return ""
	}
	if n, ok := knownApps[strings.ToLower(id)]; ok {
		return n
	}
	if pkg, app, ok := strings.Cut(id, "!"); ok {
		if app != "" && !strings.EqualFold(app, "app") {
			return pretty(app)
		}
		pkg, _, _ = strings.Cut(pkg, "_")
		return pretty(pkg[strings.LastIndex(pkg, ".")+1:])
	}
	base := path.Base(strings.ReplaceAll(id, `\`, "/"))
	if strings.EqualFold(path.Ext(base), ".exe") {
		base = base[:len(base)-4]
	}
	if n, ok := knownApps[strings.ToLower(base)]; ok {
		return n
	}
	return pretty(base)
}

// pretty capitalises the first letter of an id-like name ("vlc" stays "Vlc" unless known).
func pretty(s string) string {
	s = strings.TrimSpace(s)
	if n, ok := knownApps[strings.ToLower(s)]; ok {
		return n
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// ArtSkip as NowPlaying's artKey: read no art at all (Orbit power saver, PROTOCOL 18).
const ArtSkip = "\x00skip"
