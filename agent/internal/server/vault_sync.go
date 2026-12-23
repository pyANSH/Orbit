// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/vault"
)

// Orbit Notes sync between paired PCs (docs/NOTES.md 4): this PC pulls from every paired PC — every
// vaultSyncEvery, and soon after a peer pokes it. Changes made here poke the peers; edits made outside Orbit are
// noticed by vaultWatchEvery.

const (
	vaultWatchEvery = 5 * time.Second
	vaultSyncEvery  = 20 * time.Second
	vaultPokeWait   = 1500 * time.Millisecond
	vaultFileWait   = 30 * time.Minute
	vaultMassDelete = 20               // pulls from one PC that would delete more than this and over half the vault...
	vaultMassWindow = 10 * time.Minute // ...within this time are refused
)

type vaultPeer struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	LastSync time.Time `json:"lastSync,omitzero"`
	LastErr  string    `json:"lastError,omitempty"`
	Pending  int       `json:"pending"`          // steps of the last pull that didn't apply (they're retried)
	Shared   bool      `json:"shared,omitempty"` // the same vault folder (Google Drive keeps it in sync)
	etag     string
	vaultID  string
	churn    []vaultChurn // files this peer's pulls deleted here lately (vaultMassWindow)
}

// vaultChurn: at, a pull from a peer deleted n files here.
type vaultChurn struct {
	at time.Time
	n  int
}

// vaultKick asks for a pull from one peer ("" = all) soon.
func (s *Server) vaultKick(id string) {
	if k := s.vlt.kick; k != nil {
		select {
		case k <- id:
		default:
		}
	}
}

func (s *Server) watchVault(ctx context.Context) {
	tick := time.NewTicker(vaultWatchEvery)
	defer tick.Stop()
	var lastGen uint64
	var lastFull time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.vlt.kick:
			wait := time.NewTimer(vaultPokeWait) // gather pokes arriving together
			ids := map[string]bool{id: true}
		gather:
			for {
				select {
				case x := <-s.vlt.kick:
					ids[x] = true
				case <-wait.C:
					break gather
				case <-ctx.Done():
					wait.Stop()
					return
				}
			}
			if ids[""] {
				ids = nil
				lastFull = time.Now()
			}
			lastGen = s.vaultSyncAll(ctx, ids, lastGen)
		case <-tick.C:
			v, err := s.vaultOpen()
			if err != nil {
				continue
			}
			if g := v.Gen(); g != lastGen {
				if lastGen != 0 {
					s.vaultChanged(true) // edited outside Orbit (Obsidian, an agent with file access…)
				}
				lastGen = g
			}
			if time.Since(lastFull) >= vaultSyncEvery {
				lastFull = time.Now()
				lastGen = s.vaultSyncAll(ctx, nil, lastGen)
			}
		}
	}
}

// vaultPeers are the paired PCs this PC can reach and syncs notes with, by id. A PC whose "files" permission
// here isn't allow is left out: what it serves would be written into (and deleted from) this vault, which is
// exactly what that permission says it may not do (docs/NOTES.md 4).
func (s *Server) vaultPeers() []model.Device {
	var out []model.Device
	if s.reg == nil {
		return nil
	}
	for _, c := range s.cfg.Get().Devices {
		if !c.Agent() || c.OutToken == "" || peerFor(c).Can(auth.PermFiles) != auth.Allow {
			continue
		}
		if d, ok := s.reg.Device(c.ID); ok && d.Online && d.Host != "" && d.Source != "self" {
			out = append(out, d)
		}
	}
	return out
}

// vaultSyncAll pulls from the peers in only (nil = every peer) and returns the vault generation afterwards.
func (s *Server) vaultSyncAll(ctx context.Context, only map[string]bool, gen uint64) uint64 {
	if s.cfg.Get().Vault.SyncOff {
		return gen
	}
	v, err := s.vaultOpen()
	if err != nil {
		return gen
	}
	before := v.Gen()
	changed := false
	for _, d := range s.vaultPeers() {
		if only != nil && !only[d.ID] {
			continue
		}
		if s.vaultPull(ctx, v, d) {
			changed = true
		}
	}
	after := v.Gen()
	if changed {
		s.vaultChanged(false)
	}
	if before != gen && gen != 0 { // a local change seen meanwhile still needs its poke
		s.vaultChanged(true)
	}
	return after
}

func (s *Server) vaultPeer(v *vault.Vault, d model.Device) *vaultPeer {
	s.vlt.mu.Lock()
	defer s.vlt.mu.Unlock()
	if s.vlt.peers == nil {
		s.vlt.peers = map[string]*vaultPeer{}
	}
	p := s.vlt.peers[d.ID]
	if p == nil {
		p = &vaultPeer{ID: d.ID}
		s.vlt.peers[d.ID] = p
	}
	p.Name = d.Name
	return p
}

func (s *Server) vaultPeerSet(p *vaultPeer, f func(p *vaultPeer)) {
	s.vlt.mu.Lock()
	f(p)
	s.vlt.mu.Unlock()
}

func (s *Server) vaultSyncStatus() map[string]any {
	s.vlt.mu.Lock()
	defer s.vlt.mu.Unlock()
	peers := []vaultPeer{}
	for _, p := range s.vlt.peers {
		peers = append(peers, *p)
	}
	slices.SortFunc(peers, func(a, b vaultPeer) int { return cmp.Compare(a.Name, b.Name) })
	return map[string]any{"on": !s.cfg.Get().Vault.SyncOff, "peers": peers}
}

func (s *Server) peerURL(d model.Device, p string) string {
	return "http://" + net.JoinHostPort(d.Host, strconv.Itoa(cmp.Or(d.Port, model.DefaultPort))) + p
}

type vaultManifest struct {
	Vault string            `json:"vault"`
	Etag  string            `json:"etag"`
	Files []vault.FileState `json:"files"`
}

// vaultPull runs one pull from d; true = this vault changed.
func (s *Server) vaultPull(ctx context.Context, v *vault.Vault, d model.Device) bool {
	if s.isOff() || !s.featureOn("notes") { // Orbit off (PROTOCOL 48.2) or Notes off here (48.5): it catches up later
		return false
	}
	p := s.vaultPeer(v, d)
	fail := func(msg string) bool {
		s.vaultPeerSet(p, func(p *vaultPeer) { p.LastErr = msg })
		return false
	}
	mctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(mctx, http.MethodGet, s.peerURL(d, "/api/vault/sync/manifest"), nil)
	if err != nil {
		return fail(err.Error())
	}
	s.vlt.mu.Lock()
	etag := p.etag
	s.vlt.mu.Unlock()
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		if errors.Is(err, errNotPaired) {
			return fail("pair this PC with " + d.Name + " first")
		}
		return fail("couldn't reach " + d.Name)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified: // nothing new there (our own changes are the peer's to pull)
		s.vaultPeerSet(p, func(p *vaultPeer) { p.LastSync, p.LastErr = time.Now(), "" })
		return false
	case http.StatusOK:
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return fail("Update Orbithread on " + d.Name + " to sync notes")
	case http.StatusForbidden:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if no, ok := refusalOf(resp.StatusCode, b); ok {
			return fail(no.Error)
		}
		return fail(d.Name + " doesn't share notes with this PC (Notes sync is off there, or files aren't allowed)")
	default:
		return fail(fmt.Sprintf("%s answered %d", d.Name, resp.StatusCode))
	}
	var m vaultManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&m); err != nil || m.Vault == "" {
		return fail("bad answer from " + d.Name)
	}
	if !vaultID(m.Vault) {
		return fail("bad answer from " + d.Name)
	}
	if m.Vault == v.ID() { // the same folder, shared by Google Drive (or another sync app): it syncs it
		s.vaultPeerSet(p, func(p *vaultPeer) { p.LastSync, p.LastErr, p.Shared, p.Pending = time.Now(), "", true, 0 })
		return false
	}
	basePath := filepath.Join(v.Root(), ".orbit", "sync", d.ID+"-"+m.Vault+".json")
	base := map[string]string{}
	if b, err := os.ReadFile(basePath); err == nil {
		_ = json.Unmarshal(b, &base)
	}
	local, _ := v.Manifest()
	ops, nb := vault.Plan(local, m.Files, base)
	ops = slices.DeleteFunc(ops, func(op vault.Op) bool { // never a desktop.ini or autorun.inf from a peer
		if op.Kind != vault.OpDelete && v.PeerRefused(op.Path) {
			if b, ok := base[op.Path]; ok {
				nb[op.Path] = b
			}
			return true
		}
		return false
	})
	// deletes of files here, counted with this peer's recent pulls: one PC can't wipe the vault in one go or a few at
	// a time. Rewrites aren't counted (ordinary edits): the version they replace goes to .trash. A refused pull
	// records nothing, so it stays refused until the user deletes those files here too or brings them back there
	// (as in 5.1.0), or the deletes it counted from earlier pulls are older than vaultMassWindow.
	gone := 0
	for _, op := range ops {
		if op.Kind == vault.OpDelete {
			gone++
		}
	}
	now := s.opt.Now()
	recent := 0
	s.vaultPeerSet(p, func(p *vaultPeer) {
		p.churn = slices.DeleteFunc(p.churn, func(c vaultChurn) bool { return now.Sub(c.at) > vaultMassWindow })
		for _, c := range p.churn {
			recent += c.n
		}
	})
	if gone > 0 && recent+gone > vaultMassDelete && (recent+gone)*2 > len(local) {
		return fail(fmt.Sprintf("%s would delete %d of %d files here; not syncing. Check its Notes folder. If you deleted them on purpose, delete them here too", d.Name, recent+gone, len(local)))
	}
	pending, applied, churned := 0, 0, 0
	for _, op := range ops {
		if ctx.Err() != nil {
			pending++
			continue
		}
		if err := s.vaultApply(ctx, v, d, op); err != nil {
			logf("notes: sync %s from %s: %v", op.Path, d.Name, err)
			pending++
			if b, ok := base[op.Path]; ok { // retried next time from the same base
				nb[op.Path] = b
			}
			continue
		}
		applied++
		if op.Kind == vault.OpDelete {
			churned++
		}
		if op.Kind == vault.OpDelete {
			delete(nb, op.Path)
		} else {
			nb[op.Path] = op.Base
		}
	}
	if churned > 0 {
		s.vaultPeerSet(p, func(p *vaultPeer) { p.churn = append(p.churn, vaultChurn{now, churned}) })
	}
	if err := os.MkdirAll(filepath.Dir(basePath), 0o755); err == nil {
		b, _ := json.Marshal(nb)
		tmp := basePath + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil {
			_ = os.Rename(tmp, basePath)
		}
	}
	s.vaultPeerSet(p, func(p *vaultPeer) {
		p.LastSync, p.LastErr, p.Pending, p.vaultID, p.Shared = time.Now(), "", pending, m.Vault, false
		if pending == 0 {
			p.etag = resp.Header.Get("ETag")
		} else {
			p.etag = ""
		}
	})
	if applied > 0 {
		logf("notes: %d change(s) from %s", applied, d.Name)
	}
	return applied > 0
}

func (s *Server) vaultApply(ctx context.Context, v *vault.Vault, d model.Device, op vault.Op) error {
	if op.Kind == vault.OpDelete {
		return v.ApplyDelete(op)
	}
	fctx, cancel := context.WithTimeout(ctx, vaultFileWait)
	defer cancel()
	u := s.peerURL(d, "/api/vault/file?download=1&path="+url.QueryEscape(op.Remote.Path))
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: s.opt.Client.Transport, CheckRedirect: noRedirects} // no overall timeout: big files
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", d.Name, resp.StatusCode)
	}
	tmp, err := v.Download(resp.Body, op.Remote.Hash)
	if err != nil {
		return err // changed there meanwhile: the next pull sees its new hash
	}
	if op.Kind == vault.OpConflict {
		var keep string
		keep, err = v.ApplyConflict(op, s.cfg.Get().Name, tmp)
		if err == nil {
			logf("notes: %s changed here and on %s; kept this PC's version as %s", op.Path, d.Name, keep)
		}
	} else {
		err = v.ApplyGet(op, tmp)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// vaultPokePeers tells the peers this vault changed (they pull soon). Fire and forget.
func (s *Server) vaultPokePeers() {
	if s.cfg.Get().Vault.SyncOff || s.opt.Demo || s.isOff() || !s.featureOn("notes") {
		return
	}
	for _, d := range s.vaultPeers() {
		go func(d model.Device) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.peerURL(d, "/api/vault/sync/poke"), nil)
			if err != nil {
				return
			}
			if resp, err := s.opt.Client.Do(req); err == nil {
				resp.Body.Close()
			}
		}(d)
	}
}

// ---- served to peers ----------------------------------------------------------------------------------------

func (s *Server) vaultManifest(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Get().Vault.SyncOff {
		writeErr(w, http.StatusForbidden, "Notes sync is off on this PC")
		return
	}
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	files, etag := v.Manifest()
	etag = `"` + etag + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, http.StatusOK, vaultManifest{Vault: v.ID(), Etag: etag, Files: files})
}

func (s *Server) vaultPoke(w http.ResponseWriter, r *http.Request) {
	if p := auth.FromContext(r.Context()); p != nil && !s.cfg.Get().Vault.SyncOff {
		s.vaultKick(p.DeviceID)
	}
	ok(w)
}

func (s *Server) vaultSyncNow(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Get().Vault.SyncOff {
		writeErr(w, http.StatusConflict, "Notes sync is off")
		return
	}
	s.vaultKick("")
	ok(w)
}

// vaultID: a vault id is 32 lower-case hex characters (it becomes part of a file name).
func vaultID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}
