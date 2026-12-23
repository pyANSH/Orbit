// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/home"
	"orbit/internal/home/media"
	"orbit/internal/home/onvif"
	"orbit/internal/home/tuya"
	"orbit/internal/platform"
)

// Home (PROTOCOL 54): smart devices, cameras and their clips, run by internal/home. Off until turned on in Settings →
// Features; then the manager starts, and stops again when it is turned off. Setup (the Tuya cloud project, adding
// devices and cameras, the settings) is for the dashboard on this PC; using it (switching devices, live view, PTZ,
// arming, clips) is also for paired devices with the "home" permission, so a phone can do it from anywhere through
// this PC.

// homeDir is where Home keeps its files (tests point it elsewhere).
var homeDir = func() string { return filepath.Join(platform.DataDir(), "Home") }

// homeVault seals Home's secrets (the OS secret store; tests keep them in memory).
var homeVault home.Vault = platformVault{}

type homeSrv struct {
	mu      sync.Mutex
	store   *home.Store
	mgr     *home.Manager
	err     string
	pubAt   time.Time
	pubWait *time.Timer
	// the screen-off option (homescreen.go)
	offByUs bool
	offAt   time.Time
}

var homeOf sync.Map // *Server → *homeSrv

func (s *Server) homeSt() *homeSrv {
	v, _ := homeOf.LoadOrStore(s, &homeSrv{})
	return v.(*homeSrv)
}

// homeMgr is the manager, the store opened on first use.
func (s *Server) homeMgr() (*home.Manager, error) {
	h := s.homeSt()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.mgr != nil {
		return h.mgr, nil
	}
	vault := homeVault
	if s.opt.Demo {
		vault = nil
	}
	st, err := home.Open(homeDir(), vault)
	if err != nil {
		h.err = err.Error()
		return nil, err
	}
	h.store = st
	h.mgr = home.NewManager(st, home.Hooks{
		Event:   s.homeEvent,
		Changed: s.homeChanged,
		Log:     logf,
	})
	return h.mgr, nil
}

// homeSync starts or stops Home to match its feature switch.
func (s *Server) homeSync() {
	on := s.featureOn("home") && !s.opt.Demo
	h := s.homeSt()
	h.mu.Lock()
	mgr := h.mgr
	h.mu.Unlock()
	if !on {
		if mgr != nil {
			mgr.Stop()
		}
		return
	}
	mgr, err := s.homeMgr()
	if err != nil {
		logf("home: %v", err)
		return
	}
	mgr.Start()
	s.homeRuleWatch()
}

// homeStop stops Home (Orbit quits).
func (s *Server) homeStop() {
	h := s.homeSt()
	h.mu.Lock()
	mgr := h.mgr
	h.mu.Unlock()
	if mgr != nil {
		mgr.Stop()
	}
}

// watchHome starts Home when its feature is on and keeps the routines' watchers and the screen-off option going.
func (s *Server) watchHome(ctx context.Context) {
	s.homeSync()
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.featureOn("home") {
				s.homeRuleWatch()
				s.homeScreenStep()
			}
		}
	}
}

// homeChanged tells the dashboards and phones something changed, at most twice a second.
func (s *Server) homeChanged() {
	h := s.homeSt()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pubWait != nil {
		return
	}
	wait := max(0, 500*time.Millisecond-time.Since(h.pubAt))
	h.pubWait = time.AfterFunc(wait, func() {
		h.mu.Lock()
		h.pubWait, h.pubAt = nil, time.Now()
		h.mu.Unlock()
		s.events.PublishPerm("home", auth.PermHome, map[string]any{"changed": true})
	})
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// setup: the dashboard on this PC
		s.mux.Handle("GET /api/home", s.localOnly(s.homeGet))
		s.mux.Handle("PUT /api/home/settings", s.localOnly(s.homePutSettings))
		s.mux.Handle("PUT /api/home/tuya", s.localOnly(s.homePutTuya))
		s.mux.Handle("POST /api/home/tuya/sync", s.localOnly(s.homeTuyaSync))
		s.mux.Handle("POST /api/home/devices", s.localOnly(s.homeAddDevice))
		s.mux.Handle("PUT /api/home/devices/{id}", s.localOnly(s.homePutDevice))
		s.mux.Handle("DELETE /api/home/devices/{id}", s.localOnly(s.homeDeleteDevice))
		s.mux.Handle("GET /api/home/cameras/discover", s.localOnly(s.homeDiscoverCameras))
		s.mux.Handle("POST /api/home/cameras", s.localOnly(s.homeAddCamera))
		s.mux.Handle("PUT /api/home/cameras/{id}", s.localOnly(s.homePutCamera))
		s.mux.Handle("DELETE /api/home/cameras/{id}", s.localOnly(s.homeDeleteCamera))
		s.mux.Handle("PUT /api/home/scenes", s.localOnly(s.homePutScenes))
		s.mux.Handle("POST /api/home/drive/signin", s.localOnly(s.homeDriveSignIn))
		s.mux.Handle("POST /api/home/drive/signout", s.localOnly(s.homeDriveSignOut))
		s.mux.Handle("GET /api/home/hue/discover", s.localOnly(s.homeHueDiscover))
		s.mux.Handle("POST /api/home/hue", s.localOnly(s.homeHueLink))
		s.mux.Handle("POST /api/home/hue/{id}/sync", s.localOnly(s.homeHueSync))
		s.mux.Handle("DELETE /api/home/hue/{id}", s.localOnly(s.homeHueForget))
		s.mux.Handle("PUT /api/home/ha", s.localOnly(s.homeHASet))
		s.mux.Handle("POST /api/home/ha/sync", s.localOnly(s.homeHASync))
		// use: also paired devices with the home permission
		s.mux.Handle("GET /api/home/state", s.dev(auth.PermHome, s.homeState))
		s.mux.Handle("POST /api/home/devices/{id}/control", s.dev(auth.PermHome, s.homeControl))
		s.mux.Handle("POST /api/home/scenes/{id}/run", s.dev(auth.PermHome, s.homeRunScene))
		s.mux.Handle("POST /api/home/cameras/{id}/arm", s.dev(auth.PermHome, s.homeArm))
		s.mux.Handle("GET /api/home/cameras/{id}/live", s.dev(auth.PermHome, s.homeLive))
		s.mux.Handle("GET /api/home/cameras/{id}/snapshot", s.dev(auth.PermHome, s.homeSnapshot))
		s.mux.Handle("POST /api/home/cameras/{id}/ptz", s.dev(auth.PermHome, s.homePTZ))
		s.mux.Handle("GET /api/home/clips", s.dev(auth.PermHome, s.homeClips))
		s.mux.Handle("GET /api/home/clips/{cam}/{name}", s.dev(auth.PermHome, s.homeClipFile))
		s.mux.Handle("DELETE /api/home/clips/{cam}/{name}", s.dev(auth.PermHome, s.homeDeleteClip))
	})
}

// homeReady is the running manager, or an answer saying why not.
func (s *Server) homeReady(w http.ResponseWriter) (*home.Manager, bool) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	if !mgr.Running() {
		writeErr(w, http.StatusConflict, home.ErrOff.Error())
		return nil, false
	}
	return mgr, true
}

// ---- views ----

// homeDeviceView is a device as clients see it: its settings and state, never its local key.
type homeDeviceView struct {
	home.Device
	HasKey bool              `json:"hasKey"`
	State  *home.DeviceState `json:"state,omitempty"`
}

// homeCameraView is a camera without its password and stream addresses' paths for phones.
type homeCameraView struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Model    string           `json:"model,omitempty"`
	Host     string           `json:"host,omitempty"` // local dashboard only
	User     string           `json:"user,omitempty"` // local dashboard only
	HasPass  bool             `json:"hasPassword,omitempty"`
	Armed    bool             `json:"armed"`
	PTZ      bool             `json:"ptz"`
	Snapshot bool             `json:"snapshot"`
	Record   string           `json:"record"`
	Hidden   bool             `json:"hidden,omitempty"`
	Live     home.Stream      `json:"live"` // the stream live view uses (codec and size; the address is dropped)
	Main     home.Stream      `json:"main"`
	Motion   home.MotionState `json:"motion"`
}

func cameraView(c home.Camera, mgr *home.Manager, store *home.Store, local bool) homeCameraView {
	v := homeCameraView{ID: c.ID, Name: c.Name, Model: c.Model, Armed: c.Armed, PTZ: c.PTZ, Snapshot: c.Snapshot != "", Record: c.Record, Hidden: c.Hidden}
	live := c.Sub
	if home.LiveStream(c) == "main" {
		live = c.Main
	}
	live.URI, live.Token = "", ""
	v.Live = live
	v.Main = home.Stream{Codec: c.Main.Codec, Width: c.Main.Width, Height: c.Main.Height}
	if local {
		v.Host, v.User, v.HasPass = c.Host, c.User, store.HasSecret(home.SecretCamera(c.ID))
	}
	if ms, ok := mgr.Motion(c.ID); ok {
		v.Motion = ms
	}
	return v
}

// homeView is GET /api/home (local) and, trimmed, GET /api/home/state.
type homeView struct {
	On        bool             `json:"on"`
	Running   bool             `json:"running"`
	PC        string           `json:"pc"`
	Error     string           `json:"error,omitempty"`
	Tuya      *homeTuyaView    `json:"tuya,omitempty"`
	Devices   []homeDeviceView `json:"devices"`
	Cameras   []homeCameraView `json:"cameras"`
	Scenes    []home.Scene     `json:"scenes"`
	Recording *home.Recording  `json:"recording,omitempty"`
	Drive     *homeDriveView   `json:"drive,omitempty"`
	ScreenOff *home.ScreenOff  `json:"screenOff,omitempty"`
	Clips     int              `json:"clips"`
	ClipsAt   string           `json:"clipsAt,omitempty"`     // the folder clips are saved in (this PC's page only)
	DriveDir  string           `json:"driveFolder,omitempty"` // a folder Google Drive for desktop syncs, beside the vault
	// (offered as the clips folder: on Drive with no sign-in)
	Regions  []string           `json:"regions,omitempty"`
	Versions []string           `json:"versions,omitempty"`
	Sensors  *homeSensorPolling `json:"sensors,omitempty"`
	Hue      []homeHueView      `json:"hue,omitempty"`           // linked bridges (this PC's page only)
	HA       *homeHAView        `json:"homeAssistant,omitempty"` // this PC's page only
}

type homeHueView struct {
	home.HueBridge
	Linked bool `json:"linked"` // its username is saved
}

type homeHAView struct {
	URL      string `json:"url"`
	HasToken bool   `json:"hasToken"`
	home.HAStatus
}

type homeTuyaView struct {
	Region    string `json:"region"`
	AccessID  string `json:"accessId"`
	HasSecret bool   `json:"hasSecret"`
}

type homeDriveView struct {
	home.Drive
	HasSecret bool `json:"hasSecret"`
	home.DriveStatus
}

type homeSensorPolling struct {
	EverySec int  `json:"everySec"`
	Active   bool `json:"active"`
}

func (s *Server) homeBuild(mgr *home.Manager, local bool) homeView {
	store := mgr.Store()
	cfg := store.Get()
	states := mgr.States()
	v := homeView{On: s.featureOn("home"), Running: mgr.Running(), PC: s.cfg.Name(), Devices: []homeDeviceView{}, Cameras: []homeCameraView{},
		Scenes: cfg.Scenes, Clips: len(store.Clips(""))}
	if v.Scenes == nil {
		v.Scenes = []home.Scene{}
	}
	for _, d := range cfg.Devices {
		if d.Hidden && !local {
			continue
		}
		dv := homeDeviceView{Device: d, HasKey: store.HasSecret(home.SecretDeviceKey(d.ID))}
		if !local {
			dv.DPs = nil
		}
		if st, ok := states[d.ID]; ok {
			dv.State = &st
		}
		v.Devices = append(v.Devices, dv)
	}
	for _, c := range cfg.Cameras {
		if c.Hidden && !local {
			continue
		}
		v.Cameras = append(v.Cameras, cameraView(c, mgr, store, local))
	}
	if local {
		v.Tuya = &homeTuyaView{Region: cfg.Tuya.Region, AccessID: cfg.Tuya.AccessID, HasSecret: store.HasSecret(home.SecretTuya())}
		v.Recording, v.ScreenOff = &cfg.Recording, &cfg.ScreenOff
		v.ClipsAt, v.DriveDir = store.ClipsDir(), s.homeDriveFolder()
		v.Drive = &homeDriveView{Drive: cfg.Drive, HasSecret: store.HasSecret(home.SecretDriveClient()), DriveStatus: mgr.DriveStatus()}
		for k := range tuya.Regions {
			v.Regions = append(v.Regions, k)
		}
		sort.Strings(v.Regions)
		v.Versions = tuya.Versions
		v.Sensors = &homeSensorPolling{EverySec: int(home.SensorEvery / time.Second)}
		v.Hue = []homeHueView{}
		for _, b := range cfg.Hue {
			v.Hue = append(v.Hue, homeHueView{HueBridge: b, Linked: store.HasSecret(home.SecretHue(b.ID))})
		}
		v.HA = &homeHAView{URL: cfg.HA.URL, HasToken: store.HasSecret(home.SecretHA()), HAStatus: mgr.HAStatus()}
	}
	h := s.homeSt()
	h.mu.Lock()
	v.Error = h.err
	h.mu.Unlock()
	return v
}

// homeGet: GET /api/home (this PC's dashboard) → everything for the Home page and its settings.
func (s *Server) homeGet(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeJSON(w, http.StatusOK, homeView{On: s.featureOn("home"), Error: err.Error(), Devices: []homeDeviceView{}, Cameras: []homeCameraView{}, Scenes: []home.Scene{}})
		return
	}
	writeJSON(w, http.StatusOK, s.homeBuild(mgr, true))
}

// homeState: GET /api/home/state → the devices, cameras and scenes for a phone (no settings, no secrets).
func (s *Server) homeState(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.homeBuild(mgr, peerOf(r).Local))
}

// ---- settings ----

func (s *Server) homePutSettings(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in struct {
		// recording and screenOff are patches: the fields sent change, the others stay as saved
		Recording json.RawMessage `json:"recording"`
		Drive     *struct {
			On           *bool   `json:"on"`
			ClientID     *string `json:"clientId"`
			ClientSecret *string `json:"clientSecret"` // "" keeps the saved one; "-" deletes it
			KeepDays     *int    `json:"keepDays"`
		} `json:"drive"`
		ScreenOff json.RawMessage `json:"screenOff"`
	}
	if !decode(w, r, &in) {
		return
	}
	store := mgr.Store()
	if in.Drive != nil && in.Drive.ClientSecret != nil && *in.Drive.ClientSecret != "" {
		v := strings.TrimSpace(*in.Drive.ClientSecret)
		if v == "-" {
			v = ""
		}
		if len(v) > 256 {
			writeErr(w, http.StatusBadRequest, "the client secret is too long")
			return
		}
		if err := store.SetSecrets(map[string]string{home.SecretDriveClient(): v}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	_, err = store.Update(func(c *home.Config) error {
		if len(in.Recording) > 0 && string(in.Recording) != "null" {
			next := c.Recording
			if err := json.Unmarshal(in.Recording, &next); err != nil {
				return badRule("recording: " + err.Error())
			}
			r := &next
			if r.Folder != c.Recording.Folder {
				f, err := s.homeClipsFolder(r.Folder)
				if err != nil {
					return badRule(err.Error())
				}
				r.Folder = f
			}
			if r.PreSec < 0 || r.PreSec > 30 || r.PostSec < 5 || r.PostSec > 300 || r.MaxSec < 30 || r.MaxSec > 1800 ||
				r.KeepDays < 0 || r.KeepDays > 365 || r.MaxGB < 0 || r.MaxGB > 2000 {
				return badRule("recording: pre-roll 0–30 s, post-roll 5–300 s, longest clip 30–1800 s, keep 0–365 days, 0–2000 GB")
			}
			c.Recording = *r
		}
		if d := in.Drive; d != nil {
			if d.ClientID != nil {
				id := strings.TrimSpace(*d.ClientID)
				if len(id) > 200 || strings.ContainsAny(id, " \t\r\n") {
					return badRule("the client ID isn't valid")
				}
				if id != c.Drive.ClientID {
					c.Drive.Account, c.Drive.FolderID = "", ""
				}
				c.Drive.ClientID = id
			}
			if d.KeepDays != nil {
				if *d.KeepDays < 0 || *d.KeepDays > 3650 {
					return badRule("keep clips on Drive 0–3650 days")
				}
				c.Drive.KeepDays = *d.KeepDays
			}
			if d.On != nil {
				c.Drive.On = *d.On
			}
		}
		if len(in.ScreenOff) > 0 && string(in.ScreenOff) != "null" {
			next := c.ScreenOff
			if err := json.Unmarshal(in.ScreenOff, &next); err != nil {
				return badRule("screen off: " + err.Error())
			}
			so := &next
			if so.Minutes < 1 || so.Minutes > 120 {
				return badRule("minutes without motion: 1–120")
			}
			if so.Camera != "" {
				if _, ok := c.Camera(so.Camera); !ok {
					return badRule("no such camera")
				}
			}
			if so.On && so.Camera == "" {
				return badRule("pick the camera that watches your desk")
			}
			c.ScreenOff = *so
		}
		return nil
	})
	var bad badRule
	switch {
	case errors.As(err, &bad):
		writeErr(w, http.StatusBadRequest, string(bad))
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	mgr.Reload()
	s.homeChanged()
	s.homeGet(w, r)
}

func (s *Server) homePutTuya(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in struct {
		Region       string `json:"region"`
		AccessID     string `json:"accessId"`
		AccessSecret string `json:"accessSecret"` // "" keeps the saved one
	}
	if !decode(w, r, &in) {
		return
	}
	store := mgr.Store()
	in.AccessID, in.AccessSecret = strings.TrimSpace(in.AccessID), strings.TrimSpace(in.AccessSecret)
	secret := in.AccessSecret
	if secret == "" {
		secret = store.Secret(home.SecretTuya())
	}
	if in.AccessID == "" && in.AccessSecret == "" { // forget the cloud project
		store.SetSecrets(map[string]string{home.SecretTuya(): ""})
		store.Update(func(c *home.Config) error { c.Tuya = home.TuyaCloud{}; return nil })
		s.homeGet(w, r)
		return
	}
	if len(in.AccessID) > 64 || len(secret) > 128 {
		writeErr(w, http.StatusBadRequest, "the Access ID or Secret is too long")
		return
	}
	cl, err := tuya.NewCloud(in.AccessID, secret, in.Region)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := cl.Check(ctx); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := store.SetSecrets(map[string]string{home.SecretTuya(): secret}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	store.Update(func(c *home.Config) error {
		c.Tuya = home.TuyaCloud{Region: in.Region, AccessID: in.AccessID}
		return nil
	})
	s.homeGet(w, r)
}

// homeTuyaSync: POST /api/home/tuya/sync → the devices of the linked Smart Life accounts, merged with what is there
// (names and settings the user changed stay), their local keys saved, their addresses and versions heard on the home
// network for 6 seconds.
func (s *Server) homeTuyaSync(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Now().Add(2 * time.Minute))
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	store := mgr.Store()
	cfg := store.Get()
	sec := store.Secret(home.SecretTuya())
	if cfg.Tuya.AccessID == "" || sec == "" {
		writeErr(w, http.StatusConflict, "set up the Tuya cloud project first")
		return
	}
	cl, err := tuya.NewCloud(cfg.Tuya.AccessID, sec, cfg.Tuya.Region)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	lan := map[string]tuya.Found{}
	lanDone := make(chan struct{})
	go func() {
		defer close(lanDone)
		dctx, dcancel := context.WithTimeout(ctx, 6*time.Second)
		defer dcancel()
		if f, err := tuya.Discover(dctx); err == nil {
			lan = f
		} else {
			logf("home: %v", err)
		}
	}()
	devs, err := cl.Devices(ctx)
	if err != nil {
		<-lanDone
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if len(devs) > home.MaxDevices {
		devs = devs[:home.MaxDevices]
	}
	models := map[string][]tuya.DP{}
	for _, d := range devs {
		if dps, err := cl.Model(ctx, d.ID); err == nil {
			models[d.ID] = dps
		}
	}
	<-lanDone
	keys := map[string]string{}
	_, err = store.Update(func(c *home.Config) error {
		old := map[string]home.Device{}
		for _, d := range c.Devices {
			old[d.ID] = d
		}
		var next []home.Device
		for _, d := range devs {
			n, had := old[d.ID]
			if !had {
				name, err := home.CleanName(d.Name)
				if err != nil {
					name = "Device " + d.ID[max(0, len(d.ID)-4):]
				}
				n = home.Device{ID: d.ID, Name: name}
			}
			n.Category, n.Product, n.Kind = d.Category, d.Product, home.KindOf(d.Category)
			if dps := models[d.ID]; len(dps) > 0 {
				n.DPs = dps
			}
			n.Cloud = d.Sub
			if f, ok := lan[d.ID]; ok && tuya.ValidVersion(f.Version) && validLAN(f.IP) {
				n.IP, n.Version, n.Cloud = f.IP, f.Version, false
			} else if !had || n.IP == "" {
				n.Cloud = true // not heard on the home network (asleep, behind a gateway): the cloud until it is
			}
			if len(d.LocalKey) == 16 {
				keys[home.SecretDeviceKey(d.ID)] = d.LocalKey
			}
			next = append(next, n)
			delete(old, d.ID)
		}
		for _, d := range c.Devices { // devices added by hand stay, and Hue's and Home Assistant's
			if _, left := old[d.ID]; left && !slices.ContainsFunc(devs, func(x tuya.CloudDevice) bool { return x.ID == d.ID }) &&
				(d.IP != "" || d.Source != "") {
				next = append(next, d)
			}
		}
		c.Devices = next
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(keys) > 0 {
		if err := store.SetSecrets(keys); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	logf("home: %d Tuya devices from the cloud, %d heard on the home network", len(devs), len(lan))
	mgr.Reload()
	s.homeChanged()
	s.homeGet(w, r)
}

type homeDeviceIn struct {
	ID        string  `json:"id"`
	Name      *string `json:"name"`
	IP        *string `json:"ip"`
	Version   *string `json:"version"`
	LocalKey  *string `json:"localKey"` // "" keeps the saved one
	Category  *string `json:"category"`
	Hidden    *bool   `json:"hidden"`
	Armed     *bool   `json:"armed"`
	Protected *bool   `json:"protected"` // PROTOCOL 54.13
}

func applyDevice(d *home.Device, in homeDeviceIn) error {
	if d.Source != "" && (in.IP != nil || in.Version != nil || in.Category != nil || in.LocalKey != nil && *in.LocalKey != "") {
		return badRule("Hue and Home Assistant devices take a name, hidden, armed and protected only")
	}
	if in.Name != nil {
		n, err := home.CleanName(*in.Name)
		if err != nil {
			return badRule(err.Error())
		}
		d.Name = n
	}
	if in.IP != nil {
		ip := strings.TrimSpace(*in.IP)
		if ip != "" {
			h, err := home.LANHost(ip)
			if err != nil {
				return badRule(err.Error())
			}
			ip = h
		}
		d.IP = ip
		d.Cloud = ip == ""
	}
	if in.Version != nil {
		v := strings.TrimSpace(*in.Version)
		if v != "" && !tuya.ValidVersion(v) {
			return badRule("the version must be 3.1, 3.2, 3.3, 3.4 or 3.5")
		}
		d.Version = v
	}
	if in.Category != nil {
		c := strings.TrimSpace(*in.Category)
		if len(c) > 32 {
			return badRule("the category is too long")
		}
		d.Category, d.Kind = c, home.KindOf(c)
	}
	if in.Hidden != nil {
		d.Hidden = *in.Hidden
	}
	if in.Armed != nil {
		d.Armed = *in.Armed && d.Kind == "sensor"
	}
	if in.Protected != nil {
		d.Protected = *in.Protected
	}
	return nil
}

// validLAN reports whether an address heard on the network is one Home may connect to.
func validLAN(ip string) bool { _, err := home.LANHost(ip); return err == nil }

func validTuyaID(id string) bool {
	if len(id) < 8 || len(id) > 40 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// homeAddDevice: POST /api/home/devices (by hand, without the cloud) {id, name, ip, version, localKey, category}.
func (s *Server) homeAddDevice(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in homeDeviceIn
	if !decode(w, r, &in) {
		return
	}
	in.ID = strings.TrimSpace(in.ID)
	if !validTuyaID(in.ID) {
		writeErr(w, http.StatusBadRequest, "the device ID is 8–40 letters and digits")
		return
	}
	key := ""
	if in.LocalKey != nil {
		key = strings.TrimSpace(*in.LocalKey)
	}
	if key != "" && len(key) != 16 {
		writeErr(w, http.StatusBadRequest, "the local key must be 16 characters")
		return
	}
	_, err = mgr.Store().Update(func(c *home.Config) error {
		if _, ok := c.Device(in.ID); ok {
			return badRule("that device is there already")
		}
		if len(c.Devices) >= home.MaxDevices {
			return badRule("at most 100 devices")
		}
		d := home.Device{ID: in.ID, Kind: "other"}
		if in.Name == nil {
			n := "Device"
			in.Name = &n
		}
		if err := applyDevice(&d, in); err != nil {
			return err
		}
		c.Devices = append(c.Devices, d)
		return nil
	})
	if !s.homeSaved(w, err) {
		return
	}
	if key != "" {
		mgr.Store().SetSecrets(map[string]string{home.SecretDeviceKey(in.ID): key})
	}
	s.homeChanged()
	s.homeGet(w, r)
}

func (s *Server) homeSaved(w http.ResponseWriter, err error) bool {
	var bad badRule
	switch {
	case errors.As(err, &bad):
		writeErr(w, http.StatusBadRequest, string(bad))
		return false
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	return true
}

func (s *Server) homePutDevice(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in homeDeviceIn
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if in.LocalKey != nil && *in.LocalKey != "" && len(strings.TrimSpace(*in.LocalKey)) != 16 {
		writeErr(w, http.StatusBadRequest, "the local key must be 16 characters")
		return
	}
	_, err = mgr.Store().Update(func(c *home.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == id {
				return applyDevice(&c.Devices[i], in)
			}
		}
		return badRule("no such device")
	})
	if !s.homeSaved(w, err) {
		return
	}
	if in.LocalKey != nil && *in.LocalKey != "" {
		mgr.Store().SetSecrets(map[string]string{home.SecretDeviceKey(id): strings.TrimSpace(*in.LocalKey)})
	}
	s.homeChanged()
	s.homeGet(w, r)
}

func (s *Server) homeDeleteDevice(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err = mgr.Store().Update(func(c *home.Config) error {
		n := len(c.Devices)
		c.Devices = slices.DeleteFunc(c.Devices, func(d home.Device) bool { return d.ID == id })
		if len(c.Devices) == n {
			return badRule("no such device")
		}
		for i := range c.Scenes {
			c.Scenes[i].Steps = slices.DeleteFunc(c.Scenes[i].Steps, func(st home.SceneStep) bool { return st.Device == id })
		}
		return nil
	})
	if !s.homeSaved(w, err) {
		return
	}
	mgr.Store().SetSecrets(map[string]string{home.SecretDeviceKey(id): ""})
	s.homeChanged()
	s.homeGet(w, r)
}

// ---- cameras: setup ----

func (s *Server) homeDiscoverCameras(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	found, err := onvif.Discover(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if found == nil {
		found = []onvif.Found{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": found})
}

// homeAddCamera: POST /api/home/cameras {host, user, password, name} → the camera is probed (ONVIF, both streams over
// RTSP) and saved.
func (s *Server) homeAddCamera(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in struct {
		Host     string `json:"host"`
		User     string `json:"user"`
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.User) > 64 || len(in.Password) > 128 {
		writeErr(w, http.StatusBadRequest, "the user name or password is too long")
		return
	}
	if len(mgr.Store().Get().Cameras) >= home.MaxCameras {
		writeErr(w, http.StatusBadRequest, "at most 8 cameras")
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Now().Add(time.Minute))
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	cam, err := home.Probe(ctx, in.Host, strings.TrimSpace(in.User), in.Password)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if n, err := home.CleanName(in.Name); err == nil {
		cam.Name = n
	}
	cam.ID = home.NewID("c")
	cam.Record = "main"
	if err := mgr.Store().SetSecrets(map[string]string{home.SecretCamera(cam.ID): in.Password}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, err = mgr.Store().Update(func(c *home.Config) error {
		c.Cameras = append(c.Cameras, cam)
		return nil
	})
	if !s.homeSaved(w, err) {
		return
	}
	logf("home: camera %q added (%s, %s %dx%d main, %s %dx%d sub)", cam.Name, cam.Model, cam.Main.Codec, cam.Main.Width, cam.Main.Height,
		cam.Sub.Codec, cam.Sub.Width, cam.Sub.Height)
	mgr.Reload()
	s.homeChanged()
	s.homeGet(w, r)
}

func (s *Server) homePutCamera(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in struct {
		Name     *string `json:"name"`
		Armed    *bool   `json:"armed"`
		Record   *string `json:"record"`
		Hidden   *bool   `json:"hidden"`
		Password *string `json:"password"` // "" keeps the saved one
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if in.Password != nil && len(*in.Password) > 128 {
		writeErr(w, http.StatusBadRequest, "the password is too long")
		return
	}
	_, err = mgr.Store().Update(func(c *home.Config) error {
		for i := range c.Cameras {
			cam := &c.Cameras[i]
			if cam.ID != id {
				continue
			}
			if in.Name != nil {
				n, err := home.CleanName(*in.Name)
				if err != nil {
					return badRule(err.Error())
				}
				cam.Name = n
			}
			if in.Armed != nil {
				cam.Armed = *in.Armed
			}
			if in.Record != nil {
				if *in.Record != "main" && *in.Record != "sub" {
					return badRule(`record is "main" or "sub"`)
				}
				cam.Record = *in.Record
			}
			if in.Hidden != nil {
				cam.Hidden = *in.Hidden
			}
			return nil
		}
		return badRule("no such camera")
	})
	if !s.homeSaved(w, err) {
		return
	}
	if in.Password != nil && *in.Password != "" {
		mgr.Store().SetSecrets(map[string]string{home.SecretCamera(id): *in.Password})
	}
	mgr.Reload()
	s.homeChanged()
	s.homeGet(w, r)
}

func (s *Server) homeDeleteCamera(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("id")
	_, err = mgr.Store().Update(func(c *home.Config) error {
		n := len(c.Cameras)
		c.Cameras = slices.DeleteFunc(c.Cameras, func(x home.Camera) bool { return x.ID == id })
		if len(c.Cameras) == n {
			return badRule("no such camera")
		}
		if c.ScreenOff.Camera == id {
			c.ScreenOff.On, c.ScreenOff.Camera = false, ""
		}
		return nil
	})
	if !s.homeSaved(w, err) {
		return
	}
	mgr.Store().SetSecrets(map[string]string{home.SecretCamera(id): ""})
	mgr.Reload()
	s.homeChanged()
	s.homeGet(w, r) // its clips stay until deleted or too old
}

// ---- scenes ----

func (s *Server) homePutScenes(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var in struct {
		Scenes []home.Scene `json:"scenes"`
	}
	if !decode(w, r, &in) {
		return
	}
	_, err = mgr.Store().Update(func(c *home.Config) error {
		list, err := home.CleanScenes(in.Scenes, *c)
		if err != nil {
			return badRule(err.Error())
		}
		c.Scenes = list
		return nil
	})
	if !s.homeSaved(w, err) {
		return
	}
	s.homeChanged()
	s.homeGet(w, r)
}

func (s *Server) homeRunScene(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	done, total, msg := mgr.RunScene(r.Context(), r.PathValue("id"))
	if total == 0 && msg != "" {
		writeErr(w, http.StatusNotFound, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": done == total, "done": done, "total": total, "message": msg})
}

// ---- using it ----

func (s *Server) homeControl(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	var in struct {
		home.Command
		Confirm bool `json:"confirm"` // the user agreed to turn off a protected device (PROTOCOL 54.13)
	}
	if !decode(w, r, &in) {
		return
	}
	c := in.Command
	if c.Empty() {
		writeErr(w, http.StatusBadRequest, "nothing to change")
		return
	}
	if err := home.CheckCommand(c); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	if err := mgr.CheckProtected(id, c, in.Confirm); err != nil {
		pe, _ := errors.AsType[*home.ProtectedError](err)
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "protected": true, "device": pe.ID, "name": pe.Name})
		return
	}
	if st, _ := mgr.State(id); in.Confirm && home.TurnsOff(st, c) {
		if d, ok := mgr.Store().Get().Device(id); ok && d.Protected {
			logf("home: protected device %s turned off by %s after a warning", id, peerOf(r).Name)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	st, err := mgr.Control(ctx, id, c)
	if err != nil {
		code := http.StatusBadGateway
		if strings.HasPrefix(err.Error(), "no such") {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) homeArm(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On == nil {
		writeErr(w, http.StatusBadRequest, "on is required")
		return
	}
	if err := s.homeSetArmed(mgr, r.PathValue("id"), *in.On); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	logf("home: camera %s %s by %s", r.PathValue("id"), map[bool]string{true: "armed", false: "disarmed"}[*in.On], peerOf(r).Name)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "armed": *in.On})
}

// homeSetArmed arms or disarms a camera ("" = every camera).
func (s *Server) homeSetArmed(mgr *home.Manager, id string, on bool) error {
	_, err := mgr.Store().Update(func(c *home.Config) error {
		found := false
		for i := range c.Cameras {
			if id == "" || c.Cameras[i].ID == id {
				c.Cameras[i].Armed, found = on, true
			}
		}
		if !found {
			return errors.New("no such camera")
		}
		return nil
	})
	if err == nil {
		mgr.Reload()
		s.homeChanged()
	}
	return err
}

// homeSetSensorArmed arms or disarms a sensor ("" = every sensor).
func (s *Server) homeSetSensorArmed(mgr *home.Manager, id string, on bool) error {
	_, err := mgr.Store().Update(func(c *home.Config) error {
		found := false
		for i := range c.Devices {
			if c.Devices[i].Kind == "sensor" && (id == "" || c.Devices[i].ID == id) {
				c.Devices[i].Armed, found = on, true
			}
		}
		if !found {
			return errors.New("no such sensor")
		}
		return nil
	})
	if err == nil {
		s.homeChanged()
	}
	return err
}

// homeLive: GET /api/home/cameras/{id}/live[?stream=main] → application/x-orbit-video records (PROTOCOL 20.6): a
// config (codec, size) before the first key frame and whenever the stream's size or codec changes, then frames (u32
// ms + one access unit in Annex B, parameter sets in front of key frames), a keep-alive every 2 s without frames. A
// slow viewer skips to the next key frame instead of queueing delay. The camera is pulled while anyone watches.
func (s *Server) homeLive(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	cam, found := mgr.Store().Get().Camera(id)
	if !found {
		writeErr(w, http.StatusNotFound, "no such camera")
		return
	}
	which := home.LiveStream(cam)
	if r.URL.Query().Get("stream") == "main" {
		which = "main"
	}
	sub, err := mgr.Live(id, which)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	defer sub.Close()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/x-orbit-video")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	write := func(typ, flags byte, payload []byte) error {
		rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := w.Write(recHeader(typ, flags, len(payload))); err != nil {
			return err
		}
		if _, err := w.Write(payload); err != nil {
			return err
		}
		return rc.Flush()
	}
	if write(0, 0, nil) != nil {
		return
	}
	keep := time.NewTicker(2 * time.Second)
	defer keep.Stop()
	var sent media.Info
	last := time.Now()
	logf("home: %s watches camera %q", peerOf(r).Name, cam.Name)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keep.C:
			if time.Since(last) >= 2*time.Second {
				if write(0, 0, nil) != nil {
					return
				}
			}
		case au, ok := <-sub.C:
			if !ok {
				return
			}
			p := sub.Params()
			if au.Key {
				inf, err := media.ParseSPS(p.Codec, p.SPS)
				if err == nil && (inf.Codec != sent.Codec || inf.Width != sent.Width || inf.Height != sent.Height) {
					c, _ := json.Marshal(map[string]any{"codec": inf.Codec, "w": inf.Width, "h": inf.Height, "fps": 0,
						"encoder": "camera", "hw": false, "color": "bt709", "camera": cam.Name})
					if write(1, 0, c) != nil {
						return
					}
					sent = inf
				}
			}
			if sent.Codec == "" {
				continue
			}
			ab := media.AnnexB(au.NALUs)
			payload := make([]byte, 4, 4+len(ab))
			binary.BigEndian.PutUint32(payload, uint32(au.PTS/time.Millisecond))
			payload = append(payload, ab...)
			flags := byte(0)
			if au.Key {
				flags = 1
			}
			if write(2, flags, payload) != nil {
				return
			}
			last = time.Now()
		}
	}
}

func (s *Server) homeSnapshot(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	jpg, err := mgr.Snapshot(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(jpg)
}

func (s *Server) homePTZ(w http.ResponseWriter, r *http.Request) {
	mgr, ok := s.homeReady(w)
	if !ok {
		return
	}
	var in struct {
		Pan, Tilt, Zoom float64
		Stop            bool
	}
	if !decode(w, r, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	id := r.PathValue("id")
	var err error
	if in.Stop {
		err = mgr.StopMove(ctx, id)
	} else {
		err = mgr.Move(ctx, id, in.Pan, in.Tilt, in.Zoom)
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	ok200(w)
}

func ok200(w http.ResponseWriter) { writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) }

func (s *Server) homeClips(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cam := r.URL.Query().Get("camera")
	clips := mgr.Store().Clips(cam)
	if clips == nil {
		clips = []home.Clip{}
	}
	if len(clips) > 500 {
		clips = clips[:500]
	}
	writeJSON(w, http.StatusOK, map[string]any{"clips": clips})
}

// homeClipFile: GET /api/home/clips/{cam}/{name} → the MP4 (ranges, so players can seek).
func (s *Server) homeClipFile(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("cam") + "/" + strings.TrimSuffix(r.PathValue("name"), ".mp4")
	c, ok := mgr.Store().Clip(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "no such clip")
		return
	}
	f, err := os.Open(mgr.Store().ClipPath(id))
	if err != nil {
		writeErr(w, http.StatusNotFound, "no such clip")
		return
	}
	defer f.Close()
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(time.Now().Add(10 * time.Minute))
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(c.Name, `"`, "")+" "+c.Start.Local().Format("2006-01-02 15.04.05")+`.mp4"`)
	}
	http.ServeContent(w, r, "", c.Start, f)
}

func (s *Server) homeDeleteClip(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := r.PathValue("cam") + "/" + strings.TrimSuffix(r.PathValue("name"), ".mp4")
	if err := mgr.Store().DeleteClip(id); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	logf("home: clip %s deleted by %s", id, peerOf(r).Name)
	s.homeChanged()
	ok200(w)
}

// ---- Google Drive ----

func (s *Server) homeDriveSignIn(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, err := mgr.DriveSignIn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	opened := platform.OpenBrowser(u) == nil
	writeJSON(w, http.StatusOK, map[string]any{"url": u, "opened": opened})
}

func (s *Server) homeDriveSignOut(w http.ResponseWriter, r *http.Request) {
	mgr, err := s.homeMgr()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := mgr.DriveSignOut(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.homeGet(w, r)
}

// homeDriveFolder is "Orbit Cameras" beside the notes vault when the vault is in a folder Google Drive for desktop
// syncs (a path with "My Drive" or "Google Drive" in it), else "".
func (s *Server) homeDriveFolder() string {
	v := s.vaultDir()
	low := strings.ToLower(filepath.ToSlash(v))
	if !strings.Contains(low, "/my drive") && !strings.Contains(low, "google drive") {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(v)), "Orbit Cameras")
}

// homeClipsFolder checks a clips folder ("" = Orbit's own): a full path, not inside the notes vault (videos would be
// copied to every device), made if missing and writable. It returns the cleaned path.
func (s *Server) homeClipsFolder(f string) (string, error) {
	f = strings.TrimSpace(f)
	if f == "" {
		return "", nil
	}
	if len(f) > 400 || !filepath.IsAbs(f) {
		return "", errors.New("clips folder: give the full path of a folder")
	}
	f = filepath.Clean(f)
	if rel, err := filepath.Rel(filepath.Clean(s.vaultDir()), f); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("clips folder: not inside the notes vault (videos would be copied to every device); pick a folder beside it")
	}
	if err := os.MkdirAll(f, 0o700); err != nil {
		return "", errors.New("clips folder: can't make it: " + err.Error())
	}
	t, err := os.CreateTemp(f, ".orbit-write-*")
	if err != nil {
		return "", errors.New("clips folder: can't write there: " + err.Error())
	}
	t.Close()
	os.Remove(t.Name())
	return f, nil
}
