// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// One device's page, opened from Home: its row with the actions, now playing and volume, and on a paired PC what
/// else it does from here (files, its screen, this iPhone as its microphone). Reads the device from Store each time,
/// so it stays current while open.
struct DevicePage: View {
    @EnvironmentObject var store: Store
    let id: String

    var body: some View {
        if let d = store.devices.first(where: { $0.id == id }) {
            List {
                Section {
                    DeviceRow(device: d)
                    if store.isPaired(d), d.media != nil || d.volume != nil {
                        PlayerRow(device: d)
                    }
                }
                if let why = store.whyNot(d) {
                    // Nothing below would work: say why instead of letting each screen fail.
                    Section {
                        Label(why, systemImage: "wifi.exclamationmark").font(.footnote).foregroundStyle(.orange)
                        Button(store.refreshing ? "Trying…" : "Try again") { Task { await store.refresh(force: true) } }
                            .disabled(store.refreshing)
                    }
                } else if store.isPaired(d) && d.isAgent {
                    Section("On \(d.name)") {
                        // Features: each link goes with its feature.
                        if Features.isOn("files") {
                            NavigationLink {
                                FilesView(device: d)
                            } label: {
                                Label("Files", systemImage: "folder")
                            }
                        }
                        if Features.isOn("screen") {
                            NavigationLink {
                                PCScreenView(device: d)
                            } label: {
                                Label("Screen", systemImage: "display")
                            }
                        }
                        if Features.isOn("remote") {
                            NavigationLink {
                                PCScreenView(device: d, remote: true)
                            } label: {
                                Label("Remote", systemImage: "rectangle.and.hand.point.up.left")
                            }
                        }
                        // Commands and Home: only when the PC has them on (its features, PROTOCOL 48.5).
                        if Features.isOn("commands") && RunCommands.offered(d.features) {
                            NavigationLink {
                                CommandsView(device: d)
                            } label: {
                                Label("Commands", systemImage: "terminal")
                            }
                        }
                        if Features.isOn("home") && SmartHome.offered(d.features) {
                            NavigationLink {
                                SmartHomeView(device: d)
                            } label: {
                                Label("Home", systemImage: "house")
                            }
                        }
                        if Features.isOn("phone-mic") {
                            NavigationLink {
                                PhoneMicView(device: d)
                            } label: {
                                Label("Use as microphone", systemImage: "mic")
                            }
                        }
                    }
                }
                let accessories = store.devices.filter { $0.parentId == d.id }
                if !accessories.isEmpty {
                    Section("Accessories") {
                        ForEach(accessories) { DeviceRow(device: $0) }
                    }
                }
                if let link = linkText(d) {
                    Section {
                        Label(link, systemImage: "wifi")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle(d.name)
            .navigationBarTitleDisplayMode(.inline)
            .refreshable { await store.refresh(force: true) }
        } else {
            ContentUnavailableView("Not on your list any more", systemImage: "questionmark.circle",
                                   description: Text("Pull to refresh on Home."))
        }
    }

    /// "Connected over your home network" while a paired PC answers there instead of over Tailscale.
    @MainActor private func linkText(_ d: Device) -> String? {
        guard store.isPaired(d), store.home.preferred(d.id) else { return nil }
        return "Connected over your home network"
    }
}
