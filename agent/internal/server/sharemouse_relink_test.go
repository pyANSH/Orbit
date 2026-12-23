// SPDX-License-Identifier: GPL-3.0-or-later
package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

// relinkPeer is another PC that treats the nth link (from 1) as serve says.
func relinkPeer(t *testing.T, serve func(n int32, w http.ResponseWriter, r *http.Request)) (model.Device, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NewResponseController(w).EnableFullDuplex()
		serve(n.Add(1), w, r)
	}))
	t.Cleanup(func() { ts.CloseClientConnections(); ts.Close() })
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	p, _ := strconv.Atoi(port)
	return model.Device{ID: "lap1", Name: "Z", Kind: "laptop", OS: "windows", Host: host, Port: p, Online: true}, &n
}

func relinkFeat(t *testing.T, os string) *feat {
	t.Helper()
	asWindows(t)
	useShareHost(t, &fakeShareHost{}, nil)
	old := shareTimes
	shareTimes = shareLinkTimes{hello: 150 * time.Millisecond, quiet: 300 * time.Millisecond, retry: 200 * time.Millisecond}
	t.Cleanup(func() { shareTimes = old })
	f := newShareFeat(t, &fakeScreen{})
	f.srv.opt.Client = &http.Client{}
	f.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == "lap1" {
				c.Devices[i].Kind, c.Devices[i].OS = "laptop", os
			}
		}
		return nil
	})
	return f
}

// relink opens a link to d and closes it, waited for.
func relink(t *testing.T, f *feat, d model.Device) *pcLink {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	l := newPCLink(ctx, f.srv, d)
	t.Cleanup(cancel)
	return l
}

func sayHello(w http.ResponseWriter) {
	w.WriteHeader(http.StatusOK)
	w.Write(encodeLine(shareLine{T: "hello", V: 1, W: 1920, H: 1080, Consent: "ok"}))
	http.NewResponseController(w).Flush()
}

// A PC that takes the link and never says hello (its network went away just then) is tried again.
func TestRelinkWithoutHello(t *testing.T) {
	f := relinkFeat(t, "windows")
	d, n := relinkPeer(t, func(n int32, w http.ResponseWriter, r *http.Request) {
		if n == 1 {
			w.WriteHeader(http.StatusOK)
			http.NewResponseController(w).Flush()
		} else {
			sayHello(w)
		}
		io.Copy(io.Discard, r.Body)
	})
	l := relink(t, f, d)
	waitUntil(t, func() bool { return l.state() == "ready" })
	if n.Load() < 2 {
		t.Fatalf("%d links", n.Load())
	}
}

// A link that goes silent is closed and made again; a Mac's is left as it was.
func TestRelinkWhenSilent(t *testing.T) {
	for _, os := range []string{"windows", "darwin"} {
		t.Run(os, func(t *testing.T) {
			f := relinkFeat(t, os)
			d, n := relinkPeer(t, func(_ int32, w http.ResponseWriter, r *http.Request) { sayHello(w); io.Copy(io.Discard, r.Body) })
			d.OS = os
			l := relink(t, f, d)
			waitUntil(t, func() bool { return l.state() == "ready" })
			if os == "windows" {
				waitUntil(t, func() bool { return n.Load() >= 2 })
				return
			}
			time.Sleep(1600 * time.Millisecond) // past the quiet time and the first retry
			if n.Load() != 1 {
				t.Fatalf("%d links to a Mac", n.Load())
			}
		})
	}
}

// A PC that comes online is tried at once, not at the end of the pause.
func TestRelinkWhenBackOnline(t *testing.T) {
	f := relinkFeat(t, "windows")
	var up atomic.Bool
	d, n := relinkPeer(t, func(_ int32, w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		sayHello(w)
		io.Copy(io.Discard, r.Body)
	})
	d.Online = false
	l := relink(t, f, d)
	waitUntil(t, func() bool { return n.Load() == 2 }) // the next pause is 2 s
	up.Store(true)
	time.Sleep(50 * time.Millisecond)
	at := time.Now()
	l.seen(true)
	waitUntil(t, func() bool { return l.state() == "ready" })
	if took := time.Since(at); took > time.Second {
		t.Fatalf("took %v", took)
	}
}

// The receiving PC says why it ends a link, to a Windows PC.
func TestShareInSaysBye(t *testing.T) {
	f := relinkFeat(t, "windows")
	c := dialIn(t, inServer(t, f, "lap1").URL)
	if h := c.next(t); h.T != "hello" {
		t.Fatalf("%+v", h)
	}
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Accept = false; return nil })
	for {
		m, err := readShareLineErr(c.br)
		if err != nil {
			t.Fatalf("no bye: %v", err)
		}
		if m.T == "bye" {
			if m.Why == "" {
				t.Fatal("no reason")
			}
			break
		}
	}
	if _, err := readShareLineErr(c.br); err != io.EOF {
		t.Fatalf("after bye: %v", err)
	}
}

// A PC that is online whose link isn't up is "linking", not "offline"; for a Mac nothing changes.
func TestShareStateLinking(t *testing.T) {
	for os, want := range map[string]string{"windows": "linking", "darwin": "offline"} {
		a := newAround(t, os)
		st := a.srv.smState()
		st.mu.Lock()
		st.links["z"] = &pcLink{s: a.srv, dev: a.devs[0], st: "offline"}
		st.mu.Unlock()
		if got := a.get("z").State; got != want {
			b, _ := json.Marshal(a.get("z"))
			t.Errorf("%s: %q, want %q (%s)", os, got, want, b)
		}
		a.devs[0].Online = false
		if got := a.get("z").State; got != "offline" {
			t.Errorf("%s, not online: %q", os, got)
		}
	}
}
