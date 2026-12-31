// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// One thing that can't wait (Core/Attention), with the button that deals with it.
struct AttentionPanel: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @Environment(\.openURL) private var openURL
    let item: Attention

    var body: some View {
        switch item {
        case .pending(let d):
            let cancels = store.actions(for: d).contains("cancel")
            TimelineView(.periodic(from: .now, by: 1)) { tick in
                let pending = ActionTimes.pending(d, now: tick.date)
                panel("power", "\(d.name) is \(pending?.lowercasedFirst ?? "")") {
                    if cancels {
                        Button("Cancel") { Task { await store.run("cancel", on: d) } }
                            .disabled(store.isBusy("cancel", on: d) || !store.reachable(d))
                            .accessibilityLabel("Cancel on \(d.name)")
                    }
                }
            }
        case .lowBattery(let d, let level):
            panel("battery.25percent", "\(d.name) has \(level)% battery left") { EmptyView() }
        case .forgotten(let pc):
            panel("link.badge.plus", "\(pc.name) removed this iPhone",
                  "To pair it again, choose Add a phone in Orbithread on that PC and scan the code with this iPhone.") {
                Button("Remove \(pc.name)", role: .destructive) { store.unpair(pc) }
            }
        case .homeNetworkOff:
            panel("wifi.slash", "Home network is off", "Turn it on in Settings to reach your PCs on your Wi-Fi.") {
                Button("Open Settings") { router.sheet = .settings(feature: nil) }
            }
        case .problem(let text):
            panel("exclamationmark.triangle", text) { EmptyView() }
        case .pasteAsks:
            panel("doc.on.clipboard", "iOS asks each time Orbithread reads your clipboard", "To stop that, set Paste from Other Apps to Allow.") {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) { pasteButtons }
                    VStack(alignment: .leading, spacing: 4) { pasteButtons }
                }
            }
        case .notHome(let text):
            Label(text, systemImage: "house")
                .font(.footnote)
                .foregroundStyle(Palette.muted)
                .padding(.horizontal, 4)
        }
    }

    @ViewBuilder private var pasteButtons: some View {
        Button { if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) } } label: {
            Text("Open iPhone Settings").lineLimit(1).minimumScaleFactor(0.7)
        }
        Button("Dismiss") { store.dismissPasteHelp() }
    }

    private func panel<B: View>(_ icon: String, _ title: String, _ detail: String? = nil, @ViewBuilder button: () -> B) -> some View {
        Panel {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: icon)
                    .font(.title3)
                    .foregroundStyle(Palette.warn)
                    .frame(width: Metrics.rowIcon)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 4) {
                    Text(title).fontWeight(.medium)
                    if let detail { Text(detail).font(.subheadline).foregroundStyle(Palette.muted) }
                    button().buttonStyle(PillButtonStyle()).padding(.top, 4)
                }
                Spacer(minLength: 0)
            }
            .padding(Metrics.margin)
        }
    }
}

private extension String {
    var lowercasedFirst: String { prefix(1).lowercased() + dropFirst() }
}
