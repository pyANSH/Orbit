// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// privDesk is recDesk that can mark clips private (as the Windows and macOS desktops do).
type privDesk struct {
	*recDesk
	pmu  sync.Mutex
	priv []string // SetClipboardPrivate calls
}

func (d *privDesk) SetClipboardPrivate(text string) error {
	d.pmu.Lock()
	d.priv = append(d.priv, text)
	d.pmu.Unlock()
	d.recDesk.mu.Lock()
	d.recDesk.clip = text
	d.recDesk.mu.Unlock()
	return nil
}

func stubCards(t *testing.T) *[]platform.IslandCard {
	var got []platform.IslandCard
	var mu sync.Mutex
	old := islandCardsSet
	islandCardsSet = func(c []platform.IslandCard) { mu.Lock(); got = c; mu.Unlock() }
	t.Cleanup(func() { islandCardsSet = old })
	return &got
}

// A phone notification with a code becomes a Secret otp card; Copy sets the clipboard private (no history, no
// sync) and clears it 60 s later only if it still holds the code. The PC asks nothing: the phone's switch is the
// only consent (issue 7), so no PC setting turns the card off and only paired phones' texts get one.
func TestOtpIslandCard(t *testing.T) {
	desk := &privDesk{recDesk: &recDesk{}}
	f := newFeat(t, func(o *Options) { o.Desktop = desk })
	f.desk = desk.recDesk
	cards := stubCards(t)

	body, _ := json.Marshal(model.NotificationBody{Key: "k1", App: "Bank", Title: "Login", Text: "Your OTP is 482 913. Don't share it."})
	f.srv.handle(model.Msg{ID: "m1", Type: model.MsgNotification, From: "phone1", FromName: "Pixel", To: "self1", Time: f.now, Body: body})
	if len(*cards) != 1 {
		t.Fatalf("cards %+v", *cards)
	}
	c := (*cards)[0]
	if c.Kind != "otp" || c.Title != "Code from Bank" || c.Text != "482913" || !c.Secret || len(c.Buttons) != 2 ||
		c.Buttons[0].ID != "copy" || !c.Buttons[0].Primary || time.Until(c.Until) > otpCardTTL || time.Until(c.Until) < otpCardTTL-time.Minute {
		t.Fatalf("card %+v", c)
	}

	f.srv.cardClicked(c.ID, "copy")
	if len(desk.priv) != 1 || desk.priv[0] != "482913" || desk.recDesk.sets != 0 {
		t.Fatalf("copy: private %v, plain sets %d", desk.priv, desk.recDesk.sets)
	}
	// Our own clipboard listener ignores it (not synced, not in the history).
	desk.recDesk.snap = "482913"
	f.srv.clipboardChanged()
	f.clock.fire() // the 300 ms debounce, and the 60 s clear
	if len(desk.priv) != 2 || desk.priv[1] != "" {
		t.Fatalf("clear after 60 s: %v", desk.priv)
	}
	h := f.srv.clips()
	h.mu.Lock()
	n := len(h.list.items)
	h.mu.Unlock()
	if n != 0 {
		t.Fatal("code went into the history")
	}

	// Something else copied meanwhile: left alone.
	f.srv.copyCode("111222")
	desk.recDesk.SetClipboard("my own text")
	f.clock.fire()
	if desk.recDesk.clip != "my own text" || len(desk.priv) != 3 {
		t.Fatalf("cleared someone else's clip: %q %v", desk.recDesk.clip, desk.priv)
	}

	// An SMS with a code: the sender names the card. No code, a redacted code, or an unpaired sender: no card.
	*cards = nil
	sms, _ := json.Marshal(model.SMSBody{Address: "+15550100", Name: "AX-HDFC", Body: "123456 is your verification code", Inbound: true, ThreadID: "t1"})
	f.srv.onSMS(model.Msg{ID: "m2", Type: model.MsgSMS, From: "phone1", FromName: "Pixel", Time: f.now, Body: sms})
	if len(*cards) != 1 || (*cards)[0].Title != "Code from AX-HDFC" || (*cards)[0].Text != "123456" {
		t.Fatalf("sms card %+v", *cards)
	}
	f.srv.HideCard(otpCardID)
	f.srv.otpCard("Bank", "Your OTP is ••••••")
	f.srv.otpCard("Shop", "Order 4821 shipped, pay ₹ 1299")
	stranger, _ := json.Marshal(model.SMSBody{Address: "+15550199", Body: "OTP 987654", Inbound: true, ThreadID: "t9"})
	f.srv.handle(model.Msg{ID: "m3", Type: model.MsgSMS, From: "stranger", FromName: "Evil", Time: f.now, Body: stranger})
	if len(*cards) != 0 {
		t.Fatalf("unexpected cards %+v", *cards)
	}

	// The old PC switch is gone: the clips API ignores it, and codes still show.
	if w := as(localPeer, f.srv.putClipSettings, "PUT", "/api/clips/settings", `{"otpIsland":false}`, nil); w.Code != http.StatusOK ||
		strings.Contains(w.Body.String(), "otpIsland") {
		t.Fatalf("put %d %s", w.Code, w.Body)
	}
	f.srv.otpCard("Bank", "OTP 987654")
	if len(*cards) != 1 || (*cards)[0].Text != "987654" {
		t.Fatalf("card after the old switch %+v", *cards)
	}
}

// Without a desktop that marks clips private, Copy falls back to a plain clipboard write.
func TestOtpCopyFallback(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.copyCode("4321")
	if f.desk.clip != "4321" {
		t.Fatalf("clip %q", f.desk.clip)
	}
	f.clock.fire()
	if f.desk.clip != "" {
		t.Fatalf("not cleared: %q", f.desk.clip)
	}
	for _, n := range f.desk.all() {
		if strings.Contains(n.Title+n.Text, "4321") {
			t.Fatal("code in a toast")
		}
	}
}
