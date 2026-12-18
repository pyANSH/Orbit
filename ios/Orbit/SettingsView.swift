// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct SettingsView: View {
    /// What the iPhone app can't do (README "iPhone (experimental)" lists the same, with the reasons).
    static let iPhoneLimits = [
        "Runs only while open: no background status, widgets or rings while closed",
        "No notification mirroring, SMS or calls from your PCs (iOS doesn't let apps read them)",
        "No automatic clipboard sync: send it with Send, receive with Copy",
        "No files yet",
        "No left-behind alerts, location sharing or accessory battery",
        "No Orbit Notes yet",
    ]

    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @State private var showPermissions = false
    @State private var showCustomise = false
    @AppStorage(HomeLayout.key) private var homeLayout = ""
    /// The feature whose page is open (Settings → Features → its row).
    @State private var openFeature: String?
    /// A feature page to open at once (Set up Orbit's "Set up"), or nil.
    let startFeature: String?
    @State private var started = false

    init(startFeature: String? = nil) { self.startFeature = startFeature }

    var body: some View {
        NavigationStack {
            List {
                // Turn Orbit off / on and Features: the first rows.
                OrbitPowerSection()
                FeaturesSection(open: $openFeature)
                Section("Paired PCs") {
                    if store.agents.isEmpty { Text("None yet").foregroundStyle(.secondary) }
                    ForEach(store.agents) { a in
                        VStack(alignment: .leading) {
                            Text(a.name)
                            Text(store.health.needsPair.contains(a.id) ? "Removed on the PC: pair it again"
                                 : a.host.isEmpty ? "Home network" : "\(a.host):\(String(a.port))")
                                .font(.caption.monospaced()).foregroundStyle(.secondary)
                        }
                        .swipeActions {
                            Button("Remove", role: .destructive) { store.unpair(a) }
                        }
                    }
                }
                Section("Home") {
                    // The same sheet as Customise Home in Home's bar.
                    Button { showCustomise = true } label: {
                        HStack {
                            Text("Home look").foregroundStyle(.primary)
                            Spacer()
                            Text(HomePrefs.summary(HomePrefs.read(homeLayout))).foregroundStyle(.secondary)
                            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                        }
                    }
                }
                HomeNetworkSection(home: store.home)
                Section {
                    Button { showPermissions = true } label: { Label("Permissions and privacy", systemImage: "hand.raised") }
                } header: {
                    Text("Privacy")
                } footer: {
                    Text(Privacy.line)
                }
                // Notifications while closed is on its feature's page now (Features → its row: FeaturePageView).
                Section("This iPhone") {
                    LabeledContent("Name", value: store.phoneName)
                    LabeledContent("Orbit ID", value: store.phoneId)
                    LabeledContent("Version", value: Store.version)
                }
                Section("About") {
                    HStack {
                        Text("Orbit for iPhone")
                        Spacer()
                        Text("Experimental")
                            .font(.caption.weight(.semibold))
                            .padding(.horizontal, 8).padding(.vertical, 3)
                            .background(Capsule().fill(Color.orange.opacity(0.18)))
                            .foregroundStyle(.orange)
                            .accessibilityLabel("Experimental")
                    }
                    Text("While it is open it shows your devices with battery and online state, runs lock, sleep, media, volume, power, wake, ring and shortcuts, sends text and links to your PCs, shows what they send you, and answers your AI agents' questions.")
                        .font(.footnote).foregroundStyle(.secondary)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("Not available on iPhone").font(.footnote.weight(.semibold))
                        ForEach(SettingsView.iPhoneLimits, id: \.self) { l in
                            Label(l, systemImage: "minus.circle").font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                    // Licence: Orbit's own code only (the iPhone app has no third-party code); a Markdown link in Text.
                    Text("Copyright © Ayan Shrivastava (@pyANSH) and the Orbit contributors. Orbit is free software under the GNU GPL, version 3 or later, and comes with no warranty. [Licence](https://www.gnu.org/licenses/gpl-3.0.html) · [App Store permission](https://github.com/pyANSH/Orbit/blob/main/LICENSE-APPSTORE.md) · [Source code](https://github.com/pyANSH/Orbit)")
                        .font(.footnote).foregroundStyle(.secondary)
                    // Privacy: the privacy page (PRIVACY.md in the repository), in the browser.
                    Link(destination: URL(string: "https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md")!) {
                        Label("Privacy", systemImage: "hand.raised")
                    }
                }
            }
            .navigationDestination(item: $openFeature) { id in
                if let f = FeaturesSection.list.first(where: { $0.id == id }) { FeaturePageView(feature: f) }
            }
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .sheet(isPresented: $showPermissions) { PermissionsView(firstRun: false) }
            .onAppear {
                guard !started else { return }
                started = true
                if let f = startFeature { openFeature = f }
            }
            .sheet(isPresented: $showCustomise) { HomeCustomise() }
        }
    }
}
