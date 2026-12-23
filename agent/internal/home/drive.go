// SPDX-License-Identifier: GPL-3.0-or-later

package home

// Google Drive upload of clips (optional, off by default). The user makes their own OAuth client in Google Cloud
// (type "Desktop app") and pastes its client ID and secret into Orbit; Orbit signs in with the installed-app flow:
// PKCE (S256), a loopback redirect to http://127.0.0.1:<random port>, scope drive.file only (Orbit sees nothing on
// the Drive but the files it made). The refresh token is kept in the secret store. Clips go into a folder "Orbit
// Cameras" with a resumable upload; clips older than Drive.KeepDays are deleted from Drive.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Google's endpoints (tests point them elsewhere).
var (
	googleAuthURL   = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL  = "https://oauth2.googleapis.com/token" // forge:allow-secret (an address, not a secret)
	driveAPI        = "https://www.googleapis.com/drive/v3"
	driveUploadAPI  = "https://www.googleapis.com/upload/drive/v3"
	driveScope      = "https://www.googleapis.com/auth/drive.file"
	driveFolderName = "Orbit Cameras"
	driveChunk      = int64(8 << 20)
)

type driveRun struct {
	mu      sync.Mutex
	kick    chan struct{}
	access  string
	expiry  time.Time
	pending *driveAuth
	status  string // the last upload error, "" when fine
	busy    string // the clip being uploaded
}

type driveAuth struct {
	state, verifier, redirect string
	ln                        net.Listener
	done                      chan error
}

type driveToken struct {
	Refresh string `json:"refresh"`
}

func (m *Manager) driveState() *driveRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.drive == nil {
		m.drive = &driveRun{kick: make(chan struct{}, 1)}
	}
	return m.drive
}

func (m *Manager) driveKick() {
	d := m.driveState()
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// DriveStatus is what the settings page shows.
type DriveStatus struct {
	SignedIn  bool   `json:"signedIn"`
	Waiting   bool   `json:"waiting"` // a sign-in is open in the browser
	Uploading string `json:"uploading,omitempty"`
	Pending   int    `json:"pending"` // clips not uploaded yet
	Error     string `json:"error,omitempty"`
}

// DriveStatus reports the upload state.
func (m *Manager) DriveStatus() DriveStatus {
	d := m.driveState()
	d.mu.Lock()
	st := DriveStatus{Waiting: d.pending != nil, Uploading: d.busy, Error: d.status}
	d.mu.Unlock()
	st.SignedIn = m.store.HasSecret(SecretDriveToken())
	if st.SignedIn && m.store.Get().Drive.On {
		for _, c := range m.store.Clips("") {
			if !c.Uploaded && !c.Live {
				st.Pending++
			}
		}
	}
	return st
}

func randomURLSafe(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// DriveSignIn starts the sign-in: it opens a loopback listener and returns the Google address to open in the
// browser. The answer comes to the listener within 5 minutes; then the token is saved.
func (m *Manager) DriveSignIn() (string, error) {
	cfg := m.store.Get()
	if strings.TrimSpace(cfg.Drive.ClientID) == "" {
		return "", errors.New("paste your OAuth client ID first")
	}
	d := m.driveState()
	d.mu.Lock()
	if p := d.pending; p != nil {
		p.ln.Close()
		d.pending = nil
	}
	d.mu.Unlock()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	a := &driveAuth{state: randomURLSafe(16), verifier: randomURLSafe(48), ln: ln, done: make(chan error, 1),
		redirect: "http://127.0.0.1:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)}
	sum := sha256.Sum256([]byte(a.verifier))
	q := url.Values{
		"client_id": {cfg.Drive.ClientID}, "redirect_uri": {a.redirect}, "response_type": {"code"}, "scope": {driveScope},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"state": {a.state}, "access_type": {"offline"}, "prompt": {"consent"},
	}
	d.mu.Lock()
	d.pending = a
	d.mu.Unlock()
	go m.driveWait(a)
	return googleAuthURL + "?" + q.Encode(), nil
}

func (m *Manager) driveWait(a *driveAuth) {
	d := m.driveState()
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		var err error
		switch {
		case q.Get("state") != a.state:
			err = errors.New("the sign-in answer doesn't match: try again from Orbithread")
		case q.Get("error") != "":
			err = errors.New("Google said: " + q.Get("error"))
		case q.Get("code") == "":
			err = errors.New("Google sent no code")
		default:
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err = m.driveExchange(ctx, a, q.Get("code"))
			cancel()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		msg := "Orbithread is connected to your Google Drive. You can close this tab."
		if err != nil {
			msg = "Orbithread couldn't connect to Google Drive: " + err.Error()
		}
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Orbithread</title><body style="font:16px system-ui;margin:3em">%s</body>`, html.EscapeString(msg))
		select {
		case a.done <- err:
		default:
		}
	})
	go srv.Serve(a.ln)
	var err error
	select {
	case err = <-a.done:
	case <-time.After(5 * time.Minute):
		err = errors.New("the sign-in wasn't finished in 5 minutes")
	}
	time.Sleep(500 * time.Millisecond) // the browser gets its page
	srv.Close()
	d.mu.Lock()
	if d.pending == a {
		d.pending = nil
	}
	if err != nil {
		d.status = err.Error()
	} else {
		d.status = ""
	}
	d.mu.Unlock()
	m.hooks.Changed()
	if err == nil {
		m.driveKick()
	}
}

func (m *Manager) driveExchange(ctx context.Context, a *driveAuth, code string) error {
	cfg := m.store.Get()
	form := url.Values{"code": {code}, "client_id": {cfg.Drive.ClientID}, "code_verifier": {a.verifier},
		"redirect_uri": {a.redirect}, "grant_type": {"authorization_code"}}
	if s := m.store.Secret(SecretDriveClient()); s != "" {
		form.Set("client_secret", s)
	}
	var tok struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int    `json:"expires_in"`
	}
	if err := postForm(ctx, googleTokenURL, form, &tok); err != nil {
		return err
	}
	if tok.Refresh == "" {
		return errors.New("Google sent no refresh token")
	}
	b, _ := json.Marshal(driveToken{Refresh: tok.Refresh})
	if err := m.store.SetSecrets(map[string]string{SecretDriveToken(): string(b)}); err != nil {
		return err
	}
	d := m.driveState()
	d.mu.Lock()
	d.access, d.expiry = tok.Access, time.Now().Add(time.Duration(tok.Expires)*time.Second)
	d.mu.Unlock()
	if email, err := m.driveAccount(ctx); err == nil {
		m.store.Update(func(c *Config) error { c.Drive.Account = email; return nil })
	}
	return nil
}

// DriveSignOut forgets the token (and revokes nothing on Google's side: the user can remove access in their Google
// account).
func (m *Manager) DriveSignOut() error {
	d := m.driveState()
	d.mu.Lock()
	d.access, d.status = "", ""
	d.mu.Unlock()
	if err := m.store.SetSecrets(map[string]string{SecretDriveToken(): ""}); err != nil {
		return err
	}
	_, err := m.store.Update(func(c *Config) error { c.Drive.Account, c.Drive.FolderID = "", ""; return nil })
	return err
}

func postForm(ctx context.Context, u string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return doJSON(req, out)
}

func doJSON(req *http.Request, out any) error {
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("can't reach Google: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error any    `json:"error"`
			Desc  string `json:"error_description"`
		}
		json.Unmarshal(b, &e)
		msg := e.Desc
		if msg == "" {
			if m, ok := e.Error.(map[string]any); ok {
				msg, _ = m["message"].(string)
			} else if s, ok := e.Error.(string); ok {
				msg = s
			}
		}
		return fmt.Errorf("Google answered %d: %s", resp.StatusCode, msg)
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// driveAccess is a valid access token, refreshed when needed.
func (m *Manager) driveAccess(ctx context.Context) (string, error) {
	d := m.driveState()
	d.mu.Lock()
	if d.access != "" && time.Until(d.expiry) > time.Minute {
		t := d.access
		d.mu.Unlock()
		return t, nil
	}
	d.mu.Unlock()
	var tok driveToken
	if json.Unmarshal([]byte(m.store.Secret(SecretDriveToken())), &tok) != nil || tok.Refresh == "" {
		return "", errors.New("not signed in to Google Drive")
	}
	form := url.Values{"refresh_token": {tok.Refresh}, "client_id": {m.store.Get().Drive.ClientID}, "grant_type": {"refresh_token"}}
	if s := m.store.Secret(SecretDriveClient()); s != "" {
		form.Set("client_secret", s)
	}
	var r struct {
		Access  string `json:"access_token"`
		Expires int    `json:"expires_in"`
	}
	if err := postForm(ctx, googleTokenURL, form, &r); err != nil {
		return "", err
	}
	d.mu.Lock()
	d.access, d.expiry = r.Access, time.Now().Add(time.Duration(r.Expires)*time.Second)
	d.mu.Unlock()
	return r.Access, nil
}

func (m *Manager) driveReq(ctx context.Context, method, u string, body io.Reader, out any, hdr map[string]string) error {
	tok, err := m.driveAccess(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	return doJSON(req, out)
}

func (m *Manager) driveAccount(ctx context.Context) (string, error) {
	var r struct {
		User struct {
			Email string `json:"emailAddress"`
		} `json:"user"`
	}
	err := m.driveReq(ctx, http.MethodGet, driveAPI+"/about?fields=user(emailAddress)", nil, &r, nil)
	return r.User.Email, err
}

// driveFolder finds or makes "Orbit Cameras" (with drive.file only Orbit's own folder can be found).
func (m *Manager) driveFolder(ctx context.Context) (string, error) {
	if id := m.store.Get().Drive.FolderID; id != "" {
		return id, nil
	}
	q := "name = '" + driveFolderName + "' and mimeType = 'application/vnd.google-apps.folder' and trashed = false"
	var list struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := m.driveReq(ctx, http.MethodGet, driveAPI+"/files?fields=files(id)&q="+url.QueryEscape(q), nil, &list, nil); err != nil {
		return "", err
	}
	id := ""
	if len(list.Files) > 0 {
		id = list.Files[0].ID
	} else {
		meta, _ := json.Marshal(map[string]any{"name": driveFolderName, "mimeType": "application/vnd.google-apps.folder"})
		var f struct {
			ID string `json:"id"`
		}
		if err := m.driveReq(ctx, http.MethodPost, driveAPI+"/files?fields=id", bytes.NewReader(meta), &f,
			map[string]string{"Content-Type": "application/json"}); err != nil {
			return "", err
		}
		id = f.ID
	}
	m.store.Update(func(c *Config) error { c.Drive.FolderID = id; return nil })
	return id, nil
}

// driveUpload uploads one clip with a resumable upload, in chunks.
func (m *Manager) driveUpload(ctx context.Context, c Clip) (string, error) {
	folder, err := m.driveFolder(ctx)
	if err != nil {
		return "", err
	}
	f, err := os.Open(m.store.ClipPath(c.ID))
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := fi.Size()
	name := c.Name + " " + c.Start.Local().Format("2006-01-02 15.04.05") + ".mp4"
	meta, _ := json.Marshal(map[string]any{"name": name, "parents": []string{folder}, "mimeType": "video/mp4"})
	tok, err := m.driveAccess(ctx)
	if err != nil {
		return "", err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, driveUploadAPI+"/files?uploadType=resumable&fields=id", bytes.NewReader(meta))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Type", "video/mp4")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(size, 10))
	hc := &http.Client{Timeout: 5 * time.Minute}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("can't reach Google: %w", err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusOK || loc == "" {
		return "", fmt.Errorf("Google Drive refused the upload (%d)", resp.StatusCode)
	}
	var off int64
	for tries := 0; off < size; {
		n := min(driveChunk, size-off)
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPut, loc, bytes.NewReader(buf))
		req.ContentLength = n
		req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, off+n-1, size))
		resp, err := hc.Do(req)
		if err != nil {
			if tries++; tries > 3 || ctx.Err() != nil {
				return "", fmt.Errorf("the upload broke off: %w", err)
			}
			if off, err = driveResume(ctx, hc, loc, size); err != nil {
				return "", err
			}
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
			var out struct {
				ID string `json:"id"`
			}
			json.Unmarshal(b, &out)
			return out.ID, nil
		case resp.StatusCode == 308:
			off = rangeEnd(resp.Header.Get("Range"))
		default:
			return "", fmt.Errorf("Google Drive answered %d to the upload", resp.StatusCode)
		}
	}
	return "", errors.New("the upload ended without an answer")
}

func rangeEnd(r string) int64 {
	_, v, ok := strings.Cut(r, "-")
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0
	}
	return n + 1
}

func driveResume(ctx context.Context, hc *http.Client, loc string, size int64) (int64, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPut, loc, nil)
	req.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	resp, err := hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("the upload broke off: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 308 {
		return 0, fmt.Errorf("the upload can't go on (%d)", resp.StatusCode)
	}
	return rangeEnd(resp.Header.Get("Range")), nil
}

// driveLoop uploads clips that aren't on Drive yet, one at a time, when kicked and every 10 minutes.
func (m *Manager) driveLoop(ctx context.Context) {
	d := m.driveState()
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		m.driveUploadAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-d.kick:
		}
	}
}

func (m *Manager) driveUploadAll(ctx context.Context) {
	cfg := m.store.Get()
	if !cfg.Drive.On || !m.store.HasSecret(SecretDriveToken()) {
		return
	}
	d := m.driveState()
	clips := m.store.Clips("")
	for i := len(clips) - 1; i >= 0; i-- { // oldest first
		c := clips[i]
		if c.Uploaded || c.Live || ctx.Err() != nil {
			continue
		}
		d.mu.Lock()
		d.busy = c.ID
		d.mu.Unlock()
		m.hooks.Changed()
		id, err := m.driveUpload(ctx, c)
		d.mu.Lock()
		d.busy = ""
		if err != nil {
			d.status = err.Error()
		} else {
			d.status = ""
		}
		d.mu.Unlock()
		if err != nil {
			m.hooks.Log("home: Drive upload of %s: %v", c.ID, err)
			m.hooks.Changed()
			return
		}
		if cur, ok := m.store.Clip(c.ID); ok {
			cur.Uploaded, cur.DriveID = true, id
			m.store.saveClip(cur)
		}
		m.hooks.Log("home: clip %s uploaded to Google Drive", c.ID)
		m.hooks.Changed()
	}
}

// driveSweep deletes clips on Drive older than Drive.KeepDays (only files in Orbit's folder; with drive.file
// nothing else is visible anyway).
func (m *Manager) driveSweep(ctx context.Context) {
	cfg := m.store.Get()
	if !cfg.Drive.On || cfg.Drive.KeepDays <= 0 || cfg.Drive.FolderID == "" || !m.store.HasSecret(SecretDriveToken()) {
		return
	}
	cutoff := m.now().Add(-time.Duration(cfg.Drive.KeepDays) * 24 * time.Hour).UTC().Format(time.RFC3339)
	q := "'" + cfg.Drive.FolderID + "' in parents and trashed = false and createdTime < '" + cutoff + "'"
	var list struct {
		Files []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"files"`
	}
	if err := m.driveReq(ctx, http.MethodGet, driveAPI+"/files?pageSize=100&fields=files(id,name)&q="+url.QueryEscape(q), nil, &list, nil); err != nil {
		m.hooks.Log("home: Drive clean-up: %v", err)
		return
	}
	for _, f := range list.Files {
		if err := m.driveReq(ctx, http.MethodDelete, driveAPI+"/files/"+url.PathEscape(f.ID), nil, nil, nil); err == nil {
			m.hooks.Log("home: deleted %q from Google Drive (older than %d days)", f.Name, cfg.Drive.KeepDays)
		}
	}
}
