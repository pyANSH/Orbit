// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"orbit/internal/platform"
)

func TestCider(t *testing.T) {
	st, connect, disconnect := ciderStatus, ciderConnect, ciderDisconnect
	t.Cleanup(func() { ciderStatus, ciderConnect, ciderDisconnect = st, connect, disconnect })
	on, refuse := false, error(nil)
	ciderStatus = func() platform.CiderStatus {
		return platform.CiderStatus{Here: true, Running: true, Connected: on, Token: on}
	}
	ciderConnect = func(context.Context) error { on = refuse == nil; return refuse }
	ciderDisconnect = func() error { on = false; return nil }

	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.1.9")
	for _, rt := range [][2]string{{"GET", "/api/cider"}, {"POST", "/api/cider/connect"}, {"DELETE", "/api/cider"}} {
		if w := e.req(rt[0], rt[1], "100.64.1.9:50000", tok, ""); w.Code != http.StatusForbidden || on {
			t.Errorf("a phone's %s %s: %d", rt[0], rt[1], w.Code)
		}
	}
	refuse = errors.New("Cider's question was answered with no")
	if w := e.req("POST", "/api/cider/connect", local, e.session(), ""); w.Code != http.StatusBadGateway || on {
		t.Fatalf("refused: %d %s", w.Code, w.Body)
	}
	refuse = nil
	if w := e.req("POST", "/api/cider/connect", local, e.session(), ""); w.Code != 200 || !on {
		t.Fatalf("allowed: %d %s", w.Code, w.Body)
	}
	if w := e.req("DELETE", "/api/cider", local, e.session(), ""); w.Code != 200 || on {
		t.Fatalf("forgotten: %d %s", w.Code, w.Body)
	}
}
