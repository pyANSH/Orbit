// SPDX-License-Identifier: GPL-3.0-or-later

// Package home is Orbit's Home feature (docs/PROTOCOL.md 54): Tuya smart devices on the home network (internal/home/
// tuya), ONVIF / RTSP cameras with live view and recording on motion (onvif, rtsp, media), and the optional upload of
// clips to the user's own Google Drive (drive.go). It is off until turned on in Settings → Features; nothing here
// runs before that.
//
// What is kept: <DataDir>/Home/home.json (devices, cameras, settings; no secrets) and <DataDir>/Home/secrets.bin
// (the Tuya cloud secret, local keys, camera passwords and the Google token, sealed with platform.ProtectSecret:
// DPAPI on Windows, the Keychain key on macOS, the Secret Service key on Linux). Clips go in <DataDir>/Home/clips.
package home

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"orbit/internal/home/tuya"
)

// Limits.
const (
	MaxDevices = 100
	MaxCameras = 8
	MaxBridges = 4   // Hue bridges
	MaxLinked  = 300 // devices from one Hue bridge or from Home Assistant
	maxName    = 64
)

// Config is home.json.
type Config struct {
	Tuya      TuyaCloud   `json:"tuya"`
	Devices   []Device    `json:"devices"`
	Cameras   []Camera    `json:"cameras"`
	Recording Recording   `json:"recording"`
	Drive     Drive       `json:"drive"`
	ScreenOff ScreenOff   `json:"screenOff"`
	Scenes    []Scene     `json:"scenes,omitempty"`
	Hue       []HueBridge `json:"hue,omitempty"`
	HA        HAConfig    `json:"homeAssistant,omitempty"`
}

// HueBridge is a linked Philips Hue bridge (its username is in the secret store).
type HueBridge struct {
	ID    string `json:"id"`   // the bridge id, 16 hex digits
	Name  string `json:"name"` // as the bridge calls itself
	Host  string `json:"host"` // its address on the home network
	Model string `json:"model,omitempty"`
}

// HAConfig is the user's Home Assistant (the long-lived access token is in the secret store).
type HAConfig struct {
	URL string `json:"url,omitempty"` // http(s)://host[:port], no path
}

// TuyaCloud is the user's Tuya IoT cloud project (the Access Secret is in the secret store).
type TuyaCloud struct {
	Region   string `json:"region,omitempty"` // a tuya.Regions key
	AccessID string `json:"accessId,omitempty"`
}

// Device is one Tuya device (its local key is in the secret store).
type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Category string    `json:"category,omitempty"` // Tuya's: dj light, cz socket, kg switch, fs fan, kt AC, pir, mcs door …
	Product  string    `json:"product,omitempty"`
	Kind     string    `json:"kind"`              // light | plug | switch | fan | ac | sensor | other (from the category)
	IP       string    `json:"ip,omitempty"`      // on the home network; "" = not seen there (cloud only)
	Version  string    `json:"version,omitempty"` // local protocol version
	Cloud    bool      `json:"cloud,omitempty"`   // only reachable through the cloud (behind a gateway, battery sensors)
	Hidden   bool      `json:"hidden,omitempty"`
	Armed    bool      `json:"armed,omitempty"` // a sensor watched for routines and alerts
	DPs      []tuya.DP `json:"dps,omitempty"`   // its data points, from the cloud's thing model
	// Source is where the device comes from: "" Tuya, "hue" a Hue bridge, "ha" Home Assistant.
	Source   string `json:"source,omitempty"`
	Bridge   string `json:"bridge,omitempty"`   // hue: the bridge id
	Ref      string `json:"ref,omitempty"`      // hue: l<light> | g<group> | s<group>/<scene>; ha: the entity id
	ReadOnly bool   `json:"readOnly,omitempty"` // shown, not switched (a Home Assistant domain Orbit doesn't control)
	// Protected: turning it off from the dashboard, a phone or an agent needs the user's confirmation first
	// (PROTOCOL 54.13): a warning, not a block. Routines and scenes the user set up still switch it.
	Protected bool `json:"protected,omitempty"`
}

// Camera is one ONVIF camera (its password is in the secret store).
type Camera struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`   // as typed: IP or IP:port of the ONVIF service
	Device   string `json:"device"` // the device service address
	User     string `json:"user,omitempty"`
	Model    string `json:"model,omitempty"`
	Main     Stream `json:"main"`
	Sub      Stream `json:"sub"`
	PTZ      bool   `json:"ptz,omitempty"`
	Snapshot string `json:"snapshot,omitempty"` // snapshot address (pinned to Host), "" = none
	Armed    bool   `json:"armed,omitempty"`    // record on motion
	Record   string `json:"record,omitempty"`   // main (default) | sub: the stream recordings come from
	Hidden   bool   `json:"hidden,omitempty"`
}

// Stream is one of a camera's profiles.
type Stream struct {
	Token  string `json:"token,omitempty"`
	URI    string `json:"uri,omitempty"`   // rtsp://, never with credentials
	Codec  string `json:"codec,omitempty"` // as the stream says (the camera's ONVIF answer may not)
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// Recording says how clips are kept.
type Recording struct {
	PreSec   int `json:"preSec"`   // seconds before the motion kept in each clip
	PostSec  int `json:"postSec"`  // seconds recorded after the motion ends
	MaxSec   int `json:"maxSec"`   // the longest clip (a longer motion goes on in a new clip)
	KeepDays int `json:"keepDays"` // clips older than this are deleted (0 = kept)
	MaxGB    int `json:"maxGB"`    // and the oldest go when all clips take more than this (0 = no cap)
	// Folder is where clips are saved ("" = Orbit's own data folder). A folder Google Drive for desktop syncs (as the
	// notes vault can be) puts them on Drive with no sign-in; retention deletes there too.
	Folder string `json:"folder,omitempty"`
}

// Drive is the optional upload of clips to the user's Google Drive (client secret and token in the secret store).
type Drive struct {
	On       bool   `json:"on,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	Account  string `json:"account,omitempty"`  // the signed-in account's e-mail, for the settings page
	FolderID string `json:"folderId,omitempty"` // "Orbit Cameras"
	KeepDays int    `json:"keepDays,omitempty"` // clips on Drive older than this are deleted (0 = kept)
}

// ScreenOff turns the monitors off while Coding mode is on and the camera sees nobody (off by default).
type ScreenOff struct {
	On      bool   `json:"on,omitempty"`
	Camera  string `json:"camera,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
}

// DefaultConfig is a new home.json.
func DefaultConfig() Config {
	c := Config{Recording: Recording{PreSec: 10, PostSec: 30, MaxSec: 300, KeepDays: 14, MaxGB: 20},
		Drive: Drive{KeepDays: 30}, ScreenOff: ScreenOff{Minutes: 5}}
	c.Defaults()
	return c
}

// Defaults fills what is missing or out of range with defaults.
func (c *Config) Defaults() {
	r := &c.Recording
	clampDef := func(v *int, lo, hi, def int) {
		if *v < lo || *v > hi {
			*v = def
		}
	}
	clampDef(&r.PreSec, 0, 30, 10)
	clampDef(&r.PostSec, 5, 300, 30)
	clampDef(&r.MaxSec, 30, 1800, 300)
	clampDef(&r.KeepDays, 0, 365, 14)
	clampDef(&r.MaxGB, 0, 2000, 20)
	clampDef(&c.Drive.KeepDays, 0, 3650, 30)
	clampDef(&c.ScreenOff.Minutes, 1, 120, 5)
	if c.Devices == nil {
		c.Devices = []Device{}
	}
	if c.Cameras == nil {
		c.Cameras = []Camera{}
	}
	for i := range c.Cameras {
		if c.Cameras[i].Record != "sub" {
			c.Cameras[i].Record = "main"
		}
	}
}

// Camera finds a camera by id.
func (c Config) Camera(id string) (Camera, bool) {
	for _, x := range c.Cameras {
		if x.ID == id {
			return x, true
		}
	}
	return Camera{}, false
}

// Device finds a device by id.
func (c Config) Device(id string) (Device, bool) {
	for _, x := range c.Devices {
		if x.ID == id {
			return x, true
		}
	}
	return Device{}, false
}

// CleanName trims a name and checks its length.
func CleanName(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || utf8.RuneCountInString(s) > maxName {
		return "", fmt.Errorf("a name must be 1–%d characters", maxName)
	}
	return s, nil
}

// LANHost checks that host (an IP, optionally with a port) is on a private network: Home only talks to cameras
// and devices at home.
func LANHost(host string) (string, error) {
	h := strings.TrimSpace(host)
	if u, err := url.Parse(h); err == nil && u.Host != "" && strings.Contains(h, "://") {
		h = u.Host
	}
	ip := h
	if a, err := netip.ParseAddrPort(h); err == nil {
		ip = a.Addr().String()
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "", errors.New("use the camera's IP address on your home network, such as 192.168.1.43")
	}
	// Cloud metadata services sit on link-local addresses too; no camera or plug lives there.
	if !LANAddr(a) {
		return "", errors.New("Home only connects to addresses on your home network (192.168.x.x, 10.x.x.x, 172.16–31.x.x)")
	}
	return h, nil
}

// NewID makes an id with a prefix.
func NewID(prefix string) string {
	b := make([]byte, 4)
	rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// ---- the store ----

// Vault seals secrets for this user on this PC.
type Vault interface {
	Protect(plain []byte) ([]byte, error)
	Unprotect(data []byte) ([]byte, error)
}

// Store keeps home.json and the secrets. Safe for concurrent use.
type Store struct {
	dir   string
	vault Vault
	mu    sync.Mutex
	cfg   Config
	sec   map[string]string
}

// Secret keys.
func SecretTuya() string               { return "tuya.secret" }
func SecretDeviceKey(id string) string { return "dev." + id + ".key" }
func SecretCamera(id string) string    { return "cam." + id + ".pass" }
func SecretDriveClient() string        { return "drive.secret" }
func SecretDriveToken() string         { return "drive.token" }
func SecretHue(bridge string) string   { return "hue." + bridge + ".user" }
func SecretHA() string                 { return "ha.token" }

// Open loads the store in dir (made if missing). vault nil keeps secrets in memory only.
func Open(dir string, vault Vault) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, vault: vault, sec: map[string]string{}, cfg: DefaultConfig()}
	if b, err := os.ReadFile(filepath.Join(dir, "home.json")); err == nil {
		if err := json.Unmarshal(b, &s.cfg); err != nil {
			return nil, fmt.Errorf("home.json can't be read: %w", err)
		}
	}
	s.cfg.Defaults()
	if vault != nil {
		if b, err := os.ReadFile(filepath.Join(dir, "secrets.bin")); err == nil {
			plain, err := vault.Unprotect(b)
			if err != nil {
				return nil, errors.New("Home's saved passwords can't be decrypted (another user's or another PC's file)")
			}
			json.Unmarshal(plain, &s.sec)
		}
	}
	return s, nil
}

// Dir is the store's folder.
func (s *Store) Dir() string { return s.dir }

// Get is a copy of the config.
func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.cfg)
}

func clone(c Config) Config {
	b, _ := json.Marshal(c)
	var out Config
	json.Unmarshal(b, &out)
	out.Defaults()
	return out
}

// Update changes the config under the lock and saves it; f's error leaves everything as it was.
func (s *Store) Update(f func(c *Config) error) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clone(s.cfg)
	if err := f(&next); err != nil {
		return clone(s.cfg), err
	}
	next.Defaults()
	if err := writeFile(filepath.Join(s.dir, "home.json"), next); err != nil {
		return clone(s.cfg), err
	}
	s.cfg = next
	return clone(next), nil
}

// Secret reads a secret ("" when none).
func (s *Store) Secret(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sec[key]
}

// HasSecret reports whether a secret is saved.
func (s *Store) HasSecret(key string) bool { return s.Secret(key) != "" }

// SetSecrets saves secrets ("" deletes one).
func (s *Store) SetSecrets(kv map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]string, len(s.sec)+len(kv))
	for k, v := range s.sec {
		next[k] = v
	}
	for k, v := range kv {
		if v == "" {
			delete(next, k)
		} else {
			next[k] = v
		}
	}
	if s.vault != nil {
		plain, _ := json.Marshal(next)
		enc, err := s.vault.Protect(plain)
		if err != nil {
			return fmt.Errorf("can't protect Home's passwords: %w", err)
		}
		if err := writeRaw(filepath.Join(s.dir, "secrets.bin"), enc); err != nil {
			return err
		}
	}
	s.sec = next
	return nil
}

// DropSecretsWithPrefix deletes every secret whose key starts with prefix.
func (s *Store) DropSecretsWithPrefix(prefix string) error {
	s.mu.Lock()
	keys := map[string]string{}
	for k := range s.sec {
		if strings.HasPrefix(k, prefix) {
			keys[k] = ""
		}
	}
	s.mu.Unlock()
	if len(keys) == 0 {
		return nil
	}
	return s.SetSecrets(keys)
}

func writeFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeRaw(path, b)
}

func writeRaw(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// KindOf maps a Tuya category to the kind the dashboard shows.
func KindOf(category string) string {
	switch category {
	case "dj", "dd", "xdd", "fwd", "dc", "tgq", "tyndj", "sxd", "gyd", "fsd":
		return "light"
	case "cz", "pc":
		return "plug"
	case "kg", "tdq", "tgkg", "clkg", "ckmkzq":
		return "switch"
	case "fs", "fskg", "fsd2":
		return "fan"
	case "kt", "ktkzq", "infrared_ac":
		return "ac"
	case "pir", "mcs", "ywbj", "rqbj", "sj", "wsdcg", "hps", "cobj", "sos", "ldcg":
		return "sensor"
	case "ups", "nbq", "inv", "znrb":
		return "inverter"
	}
	return "other"
}
