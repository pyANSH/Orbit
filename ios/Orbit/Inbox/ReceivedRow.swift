// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Something a PC sent: copy it, open it, or let it go.
struct ReceivedRow: View {
    @EnvironmentObject var store: Store
    @Environment(\.openURL) private var openURL
    let item: Received

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Label("\(item.title) from \(item.from)", systemImage: icon)
                .font(.subheadline.weight(.semibold))
            if item.sensitive {
                Text("A code (hidden). Copying keeps it on this iPhone for one minute.")
                    .font(.footnote).foregroundStyle(.secondary)
            } else if !item.text.isEmpty {
                Text(item.text).font(.footnote).lineLimit(4).foregroundStyle(.secondary)
            }
            HStack(spacing: 12) {
                switch item.kind {
                case .link:
                    Button("Open") {
                        if let u = URL(string: item.text) { openURL(u) }
                        store.discard(item)
                    }
                    Button("Copy") { store.copy(item) }
                case .clipboard, .text:
                    Button("Copy") { store.copy(item) }
                case .alert, .file:
                    EmptyView()
                }
                Spacer()
                Button("Dismiss", role: .cancel) { store.discard(item) }
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.borderless)
            .font(.footnote.weight(.medium))
        }
        .padding(.vertical, 2)
    }

    private var icon: String {
        switch item.kind {
        case .clipboard, .text: return "doc.on.clipboard"
        case .link: return "link"
        case .alert: return "exclamationmark.bubble"
        case .file: return "doc"
        }
    }
}
