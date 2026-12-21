// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct SettingsView: View {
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
                    LabeledContent("Orbithread ID", value: store.phoneId)
                    LabeledContent("Version", value: Store.version)
                }
                Section {
                    // Links only: each opens in the browser.
                    Link("Take the tour", destination: URL(string: "https://orbit-agents.netlify.app/")!)
                    Link("Licence", destination: URL(string: "https://www.gnu.org/licenses/gpl-3.0.html")!)
                    Link("App Store permission", destination: URL(string: "https://github.com/pyANSH/Orbit/blob/main/LICENSE-APPSTORE.md")!)
                    Link("Privacy", destination: URL(string: "https://github.com/pyANSH/Orbit/blob/main/PRIVACY.md")!)
                    Link("Source code", destination: URL(string: "https://github.com/pyANSH/Orbit")!)
                } header: {
                    Text("About")
                } footer: {
                    Text("Copyright © Ayan Shrivastava (@pyANSH) and the Orbithread contributors. Free software under the GNU GPL, version 3 or later, with no warranty.")
                }
            }
            .navigationDestination(item: $openFeature) { id in
                if let f = SetupTour.step(id, in: SetupFile.steps) { FeaturePageView(step: f) }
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
