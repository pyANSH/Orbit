// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
)

type testOutputs struct {
	fakeVolume
	current string
	outputs map[string]*fakeVolume
}

func newTestOutputs() *testOutputs {
	return &testOutputs{current: "a", outputs: map[string]*fakeVolume{"a": {}, "b": {}}}
}

func (v *testOutputs) listenOutput(id string) (string, muteVolume, error) {
	if id == "" {
		id = v.current
	}
	out := v.outputs[id]
	if out == nil {
		return "", nil, errors.New("missing output")
	}
	return id, out, nil
}

func (v *testOutputs) listenOutputIDs() ([]string, error) {
	var ids []string
	for id := range v.outputs {
		ids = append(ids, id)
	}
	return ids, nil
}

func TestPCMuteSharedHolds(t *testing.T) {
	old := listenMuteMarker
	defer func() { listenMuteMarker = old }()
	listenMuteMarker = func() string { return "" }
	v := newTestOutputs()
	a, b := v.outputs["a"], v.outputs["b"]
	m := newEndpointMute()
	pc, phone, other := &activeLink{}, &activeLink{}, &activeLink{}
	if !m.hold(v, phone, "", nil) || !m.hold(v, pc, "a", nil) || !a.muted || a.reads != 1 {
		t.Fatal("phone and PC did not share a mute")
	}
	v.current = "b"
	if m.hold(v, pc, "missing", nil) || !a.muted || b.muted {
		t.Fatal("failed move released or changed a mute")
	}
	if !m.hold(v, pc, "b", nil) || !m.hold(v, other, "b", nil) || !a.muted || !b.muted {
		t.Fatal("lost a competing listener's mute")
	}
	m.release(phone)
	m.release(pc)
	if a.muted || !b.muted {
		t.Fatal("last holder on wrong output")
	}
	b.muted = false
	if !m.hold(v, other, "b", nil) || b.muted {
		t.Fatal("same output reopen overrode a manual unmute")
	}
	m.restore()
	if a.muted || b.muted || len(m.holders) != 0 {
		t.Fatal("quit leaked a hold")
	}
}

func TestPCMuteCrash(t *testing.T) {
	old := listenMuteMarker
	defer func() { listenMuteMarker = old }()
	p := filepath.Join(t.TempDir(), "marker")
	listenMuteMarker = func() string { return p }
	v := newTestOutputs()
	v.outputs["synthetic-device"] = &fakeVolume{}
	a, b := v.outputs["synthetic-device"], v.outputs["b"]
	m := newEndpointMute()
	if !m.hold(v, &activeLink{}, "synthetic-device", nil) || !a.muted {
		t.Fatal("failed to mute")
	}
	data, err := os.ReadFile(p)
	if err != nil || bytes.Contains(data, []byte("synthetic-device")) {
		t.Fatal("missing or identifying marker")
	}
	delete(v.outputs, "synthetic-device")
	v.current = "b"
	b.muted = true
	newEndpointMute().recover(v)
	if !b.muted || b.reads != 0 {
		t.Fatal("touched another device while original missing")
	}
	v.outputs["synthetic-device"] = a
	newEndpointMute().recover(v)
	if !b.muted || a.muted {
		t.Fatal("failed to restore original output")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("marker not cleared")
	}
	if err := os.WriteFile(p, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	newEndpointMute().recover(v)
	if !b.muted {
		t.Fatal("unidentified legacy mute released current device")
	}
}

type slowMuteOutputs struct {
	*testOutputs
	resume chan struct{}
}

func (v *slowMuteOutputs) listenOutput(id string) (string, muteVolume, error) {
	<-v.resume
	return v.testOutputs.listenOutput(id)
}

func TestListenMuteStaleOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		vol := &slowMuteOutputs{newTestOutputs(), make(chan struct{})}
		s, _, cancel, _, _ := pcListenerFixture(t, vol)
		defer cancel()
		h := s.plink()
		link := h.begin("phone", model.LinkListen, false, time.Now(), func() {})
		req := httptest.NewRequestWithContext(auth.WithPeer(context.Background(), &auth.Peer{DeviceID: "phone", Kind: "phone"}), "POST", "/api/phone/link/listen/mute", strings.NewReader(`{"on":true}`))
		w := httptest.NewRecorder()
		go s.postListenMute(w, req)
		synctest.Wait()
		h.end("phone", model.LinkListen, link, "")
		s.listenMute(link, false)
		close(vol.resume)
		synctest.Wait()
		if w.Code != http.StatusConflict || vol.outputs["a"].reads != 0 || vol.outputs["a"].muted || link.muted {
			t.Error("late resolution acquired mute after listener cleanup")
		}
	})
}
