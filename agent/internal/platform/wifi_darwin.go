// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"strings"

	"orbit/internal/cocoa"
)

// wifiSSID is the Wi-Fi network's name from CoreWLAN ([[CWWiFiClient sharedWiFiClient] interfaceWithName:].ssid).
// Since macOS 14.4 `ipconfig getsummary` prints <redacted> and CoreWLAN answers nil to an app without Location
// access: Orbit already asks for Location (the laptop's location, location_darwin.go), so once that is allowed the
// name comes back. Without it, or when CoreWLAN is missing, "" (the Network line then leaves the name out, as before).
// Off the main thread: CoreWLAN's client is thread-safe and the result is cached with the rest of Network.
//
// open: CoreWLAN says the network has no security (kCWSecurityNone). Only believed along with a name: without Location
// access its answers are empty, and 0 is also what "none" looks like.
func wifiSSID(iface string) (ssid string, open bool) {
	if cocoa.Load("CoreWLAN") == 0 {
		return "", false
	}
	cocoa.Pool(func() {
		cls := cocoa.Class("CWWiFiClient")
		if cls == 0 {
			return
		}
		client := cocoa.Send(cls, "sharedWiFiClient")
		if client == 0 {
			return
		}
		ifc := cocoa.Send(client, "interfaceWithName:", cocoa.String(iface))
		if ifc == 0 {
			ifc = cocoa.Send(client, "interface") // the default Wi-Fi interface
		}
		if ifc != 0 {
			ssid = strings.TrimSpace(cocoa.GoString(cocoa.Send(ifc, "ssid")))
			open = ssid != "" && cocoa.Send(ifc, "security") == 0
		}
	})
	return ssid, open
}
