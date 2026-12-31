// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"testing"

	"golang.org/x/sys/windows"
)

// At sign-in the Wi-Fi service may not run yet. That is no answer: the PC may have Wi-Fi.
func TestWifiServiceStopped(t *testing.T) {
	was := openWlan
	defer func() { openWlan = was }()
	for _, c := range []struct {
		says windows.Errno
		page error
	}{{windows.ERROR_SERVICE_NOT_ACTIVE, errWifiStop}, {windows.ERROR_ACCESS_DENIED, errWifiPlace}, {windows.ERROR_GEN_FAILURE, errWifiQuiet}} {
		openWlan = func() (windows.Handle, error) { return 0, wlanCheck(uintptr(c.says)) }
		if w := unlisted(wlanRadio()); !w.unread || w.present {
			t.Errorf("error %d: %+v", c.says, w)
		}
		if seen := (&wlan{}).see(); seen.err != c.page {
			t.Errorf("error %d: the page says %v", c.says, seen.err)
		}
	}
	openWlan = func() (windows.Handle, error) { return 0, errNoWifi } // a Windows without wlanapi.dll
	if w := unlisted(wlanRadio()); w != (radio{}) {
		t.Errorf("no Wi-Fi at all: %+v", w)
	}
}
