// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

/// What a parity feature's page (Settings → Features → its row) adds under its switch: the iOS permission it needs,
/// the PC it sends to, and what iOS does and doesn't let it do.
struct FeatureExtras: View {
    let id: String
    @EnvironmentObject var store: Store
    @ObservedObject private var sync = PhoneSyncCenter.shared

    static let ids: Set<String> = ["clipboard", "remote", "commands", "home", "calendar", "alerts", "sync", "screenshots"]

    var body: some View {
        switch id {
        case "clipboard":
            Section {
                Text("Text and pictures you copy go to your devices when you come back to Orbithread, and while it’s open. What your devices copy lands on this iPhone’s clipboard while Orbithread is open.")
                Button("Open iOS Settings") { openSettings() }
            } footer: {
                Text("So that iOS doesn’t ask each time: Settings → Orbithread → Paste from Other Apps → Allow. Passwords from password managers are never sent.")
            }
            PCShotSettings()
        case "remote", "commands", "home":
            Section {
                Text(id == "remote" ? "Open a PC’s page and tap Trackpad and keyboard: drag to move its pointer, tap to click, two fingers to scroll, and type with this iPhone’s keyboard."
                     : id == "commands" ? "A PC’s page shows Commands when that PC has saved commands for phones (Orbithread on the PC, Settings → Commands)."
                     : "A PC’s page shows Home when that PC has Home on and lets this iPhone use it.")
                    .foregroundStyle(.secondary)
            }
        case "calendar":
            Section {
                if sync.calendarAllowed {
                    Label("Orbithread can read your calendars", systemImage: "checkmark.circle")
                } else {
                    Button("Allow calendar access") { Task { await sync.askCalendar() } }
                    if sync.calendarAccess == .denied || sync.calendarAccess == .restricted {
                        Button("Open iOS Settings") { openSettings() }
                    }
                }
            } footer: {
                Text("Your next 24 hours of meetings go to your PCs while Orbithread is open, and every 15 minutes while it stays open. Turning this off makes your PCs forget them.")
            }
        case "alerts":
            Section {
                Text("While Orbithread is open, a notification tells you when one of your devices drops to 15%.")
                    .foregroundStyle(.secondary)
            }
            Section {
                Text("To keep your PCs up to date while Orbithread is closed: Shortcuts → Automation → Battery Level (or Charger), then add Orbithread’s Report battery to my PCs.")
                    .foregroundStyle(.secondary)
            } header: {
                Text("This iPhone’s battery")
            } footer: {
                Text("iOS doesn’t let Orbithread run in the background. Leaving earbuds behind can’t be noticed on an iPhone: it doesn’t tell apps when they disconnect.")
            }
        case "sync":
            Section {
                Text("Settings → Focus → a Focus (Do Not Disturb, Sleep, Work…) → Add Filter → Orbithread, and turn on Do Not Disturb on my PCs. When that Focus turns on or off, your PCs follow.")
                    .foregroundStyle(.secondary)
                Button("Open iOS Settings") { openSettings() }
            } footer: {
                Text("One way only: iOS doesn’t let an app turn a Focus on. On each PC, turn on Do Not Disturb sync.")
            }
        case "screenshots":
            Section {
                if sync.photosAllowed {
                    Picker("Send to", selection: Binding(get: { sync.screenshotPC ?? "" }, set: { sync.screenshotPC = $0.isEmpty ? nil : $0 })) {
                        Text("Choose a PC").tag("")
                        ForEach(store.agents) { a in Text(a.name).tag(a.id) }
                    }
                } else {
                    Button("Allow access to Photos") { Task { await sync.askPhotos() } }
                    if sync.photosAccess == .denied || sync.photosAccess == .limited {
                        Button("Open iOS Settings") { openSettings() }
                    }
                }
            } footer: {
                Text("A screenshot you take goes to that PC when you come back to Orbithread, or right away while it’s open. To send one by hand, use Share → Orbithread. Needs Full Access to Photos.")
            }
        default:
            EmptyView()
        }
    }

    private func openSettings() {
        if let u = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(u) }
    }
}
