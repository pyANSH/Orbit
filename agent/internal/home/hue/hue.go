// SPDX-License-Identifier: GPL-3.0-or-later

// Package hue talks to a Philips Hue bridge on the home network with its local REST API (version 1, which every
// bridge since 2012 serves; docs/PROTOCOL.md 54.8): linking with the bridge's button, lights, rooms and zones (groups),
// scenes, and changing them. The bridge answers on https with a certificate it signed itself, so the certificate is not
// checked; the address is one the user picked on the home network (the caller checks it is a LAN address and dials
// only that).
package hue

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrLinkButton: the bridge's link button wasn't pressed in the last 30 seconds.
var ErrLinkButton = errors.New("press the round button on the Hue bridge, then try again within 30 seconds")

// ErrUnauthorized: the bridge doesn't know the saved user any more (it was removed in the Hue app).
var ErrUnauthorized = errors.New("the Hue bridge doesn't accept Orbithread any more: link it again")

const maxBody = 4 << 20

// Client is one linked (or about to be linked) bridge.
type Client struct {
	Host string // host or host:port on the home network
	User string // the username the bridge gave when it was linked ("" before)
	HTTP *http.Client
	// Scheme is "https" (default) or "http" (tests, very old bridges).
	Scheme string
}

// NewClient makes a client for host. dial, when set, makes every connection (the caller pins it to the LAN address).
func NewClient(host, user string, dial func(ctx context.Context, network, addr string) (net.Conn, error)) *Client {
	tr := &http.Transport{
		// The bridge's certificate is its own (CN = its bridge id); there is no CA to check it against.
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConnsPerHost:   2,
		Proxy:                 nil,
	}
	if dial != nil {
		tr.DialContext = dial
	}
	return &Client{Host: host, User: user, Scheme: "https", HTTP: &http.Client{Transport: tr, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *Client) url(path string) string {
	scheme := c.Scheme
	if scheme == "" {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: c.Host, Path: path}).String()
}

// apiErr is one entry of a v1 error answer.
type apiErr struct {
	Error *struct {
		Type        int    `json:"type"`
		Address     string `json:"address"`
		Description string `json:"description"`
	} `json:"error"`
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(path), rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("the Hue bridge can't be reached: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the Hue bridge answered %s", resp.Status)
	}
	// Errors come as 200 with [{"error": …}].
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '[' {
		var list []apiErr
		if json.Unmarshal(t, &list) == nil {
			for _, e := range list {
				if e.Error == nil {
					continue
				}
				switch e.Error.Type {
				case 1:
					return ErrUnauthorized
				case 101:
					return ErrLinkButton
				}
				return fmt.Errorf("Hue bridge: %s", e.Error.Description)
			}
		}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("the Hue bridge's answer can't be read: %w", err)
	}
	return nil
}

// Link asks the bridge for a username (POST /api {devicetype}); the link button must have been pressed.
func (c *Client) Link(ctx context.Context, deviceType string) (string, error) {
	var out []struct {
		Success *struct {
			Username string `json:"username"`
		} `json:"success"`
	}
	if err := c.do(ctx, http.MethodPost, "/api", map[string]string{"devicetype": deviceType}, &out); err != nil {
		return "", err
	}
	for _, o := range out {
		if o.Success != nil && validUser(o.Success.Username) {
			return o.Success.Username, nil
		}
	}
	return "", errors.New("the Hue bridge didn't give a username")
}

func validUser(u string) bool {
	if len(u) < 10 || len(u) > 80 {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// BridgeConfig is what GET /api/config tells anyone (no user needed).
type BridgeConfig struct {
	Name       string `json:"name"`
	BridgeID   string `json:"bridgeid"`
	ModelID    string `json:"modelid"`
	APIVersion string `json:"apiversion"`
	SWVersion  string `json:"swversion"`
}

// Config reads the bridge's public config: its name and id.
func (c *Client) Config(ctx context.Context) (BridgeConfig, error) {
	var bc BridgeConfig
	if err := c.do(ctx, http.MethodGet, "/api/config", nil, &bc); err != nil {
		return bc, err
	}
	bc.BridgeID = strings.ToUpper(strings.TrimSpace(bc.BridgeID))
	if !ValidBridgeID(bc.BridgeID) {
		return bc, errors.New("that address doesn't answer like a Hue bridge")
	}
	return bc, nil
}

// ValidBridgeID: 16 hex digits.
func ValidBridgeID(id string) bool {
	if len(id) != 16 {
		return false
	}
	for _, r := range strings.ToUpper(id) {
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

// State is a light's state, or what to change (nil fields stay).
type State struct {
	On        *bool     `json:"on,omitempty"`
	Bri       *int      `json:"bri,omitempty"` // 1–254
	Hue       *int      `json:"hue,omitempty"` // 0–65535
	Sat       *int      `json:"sat,omitempty"` // 0–254
	CT        *int      `json:"ct,omitempty"`  // mired, 153 (cool) – 500 (warm)
	XY        []float64 `json:"xy,omitempty"`
	ColorMode string    `json:"colormode,omitempty"` // hs | xy | ct
	Reachable *bool     `json:"reachable,omitempty"`
	Scene     string    `json:"scene,omitempty"` // a group action: recall this scene
	AllOn     *bool     `json:"all_on,omitempty"`
	AnyOn     *bool     `json:"any_on,omitempty"`
	Effect    string    `json:"effect,omitempty"`
	Alert     string    `json:"alert,omitempty"`
	TransTime *int      `json:"transitiontime,omitempty"`
}

// Light is GET /api/<user>/lights/<id>.
type Light struct {
	Name         string `json:"name"`
	Type         string `json:"type"` // Extended color light, Color temperature light, Dimmable light, On/Off plug-in unit, …
	ModelID      string `json:"modelid"`
	ProductName  string `json:"productname"`
	State        State  `json:"state"`
	Capabilities struct {
		Control struct {
			CT *struct {
				Min int `json:"min"`
				Max int `json:"max"`
			} `json:"ct"`
			ColorGamut [][]float64 `json:"colorgamut"`
		} `json:"control"`
	} `json:"capabilities"`
}

// Dimmable, HasCT, HasColor: what the light can do (from its type and capabilities).
func (l Light) Dimmable() bool { return l.State.Bri != nil }
func (l Light) HasCT() bool    { return l.Capabilities.Control.CT != nil || l.State.CT != nil }
func (l Light) HasColor() bool { return l.State.Hue != nil || len(l.State.XY) == 2 }

// CTRange is the light's colour temperature range in mired (153–500 when it doesn't say).
func (l Light) CTRange() (lo, hi int) {
	lo, hi = 153, 500
	if ct := l.Capabilities.Control.CT; ct != nil && ct.Min > 0 && ct.Max > ct.Min {
		lo, hi = ct.Min, ct.Max
	}
	return lo, hi
}

// Group is a room, zone or light group.
type Group struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"` // Room | Zone | LightGroup | Entertainment | …
	Class  string   `json:"class"`
	Lights []string `json:"lights"`
	State  State    `json:"state"`  // all_on, any_on
	Action State    `json:"action"` // the last action sent: on, bri, ct, …
}

// Scene is a saved scene.
type Scene struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`  // GroupScene | LightScene
	Group   string   `json:"group"` // GroupScene: its group
	Lights  []string `json:"lights"`
	Recycle bool     `json:"recycle"` // made by an app for itself; hidden
}

// Lights lists the lights by id.
func (c *Client) Lights(ctx context.Context) (map[string]Light, error) {
	out := map[string]Light{}
	return out, c.do(ctx, http.MethodGet, "/api/"+c.User+"/lights", nil, &out)
}

// Groups lists the groups by id (rooms and zones; group 0, all lights, isn't listed).
func (c *Client) Groups(ctx context.Context) (map[string]Group, error) {
	out := map[string]Group{}
	return out, c.do(ctx, http.MethodGet, "/api/"+c.User+"/groups", nil, &out)
}

// Scenes lists the scenes by id.
func (c *Client) Scenes(ctx context.Context) (map[string]Scene, error) {
	out := map[string]Scene{}
	return out, c.do(ctx, http.MethodGet, "/api/"+c.User+"/scenes", nil, &out)
}

// SetLight changes a light (PUT /lights/<id>/state).
func (c *Client) SetLight(ctx context.Context, id string, s State) error {
	if !validRef(id) {
		return errors.New("no such light")
	}
	return c.do(ctx, http.MethodPut, "/api/"+c.User+"/lights/"+id+"/state", s, nil)
}

// SetGroup changes every light of a group, or recalls a scene (PUT /groups/<id>/action).
func (c *Client) SetGroup(ctx context.Context, id string, s State) error {
	if !validRef(id) {
		return errors.New("no such group")
	}
	return c.do(ctx, http.MethodPut, "/api/"+c.User+"/groups/"+id+"/action", s, nil)
}

// validRef: bridge ids of lights and groups are numbers; scene ids letters and digits. Nothing else goes in a path.
func validRef(id string) bool {
	if id == "" || len(id) > 40 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// ValidRef is validRef for callers.
func ValidRef(id string) bool { return validRef(id) }

// ---- conversions between Orbit's 0–100 scales and the bridge's ----

// BriPct: 1–254 → 0–100.
func BriPct(bri int) int { return max(0, min(100, int(math.Round(float64(bri)*100/254)))) }

// PctBri: 0–100 → 1–254.
func PctBri(p int) int {
	return max(1, min(254, int(math.Round(float64(max(0, min(100, p)))*254/100))))
}

// CTPct: mired → 0 (warm) – 100 (cool) in [lo, hi].
func CTPct(ct, lo, hi int) int {
	if hi <= lo {
		return 50
	}
	return max(0, min(100, int(math.Round(float64(hi-ct)*100/float64(hi-lo)))))
}

// PctCT: 0 (warm) – 100 (cool) → mired in [lo, hi].
func PctCT(p, lo, hi int) int {
	p = max(0, min(100, p))
	return int(math.Round(float64(hi) - float64(hi-lo)*float64(p)/100))
}

// HueDeg: 0–65535 → 0–360; DegHue the other way.
func HueDeg(h int) int { return max(0, min(360, int(math.Round(float64(h)*360/65535)))) }
func DegHue(d int) int {
	return max(0, min(65535, int(math.Round(float64(max(0, min(360, d)))*65535/360))))
}

// SatPct: 0–254 → 0–100; PctSat the other way.
func SatPct(s int) int { return max(0, min(100, int(math.Round(float64(s)*100/254)))) }
func PctSat(p int) int {
	return max(0, min(254, int(math.Round(float64(max(0, min(100, p)))*254/100))))
}

// SortedIDs: a map's keys, numbers in numeric order.
func SortedIDs[V any](m map[string]V) []string {
	ids := make([]string, 0, len(m))
	for k := range m {
		ids = append(ids, k)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, ea := strconv.Atoi(ids[i])
		b, eb := strconv.Atoi(ids[j])
		if ea == nil && eb == nil {
			return a < b
		}
		return ids[i] < ids[j]
	})
	return ids
}
