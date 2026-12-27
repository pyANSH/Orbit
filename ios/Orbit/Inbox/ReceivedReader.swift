// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// All of a text, alert or link's address: its row has room for the beginning only.
struct ReceivedReader: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss
    let item: Received

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if item.kind == .alert || item.kind == .link, !item.title.isEmpty, item.title != item.text { Text(item.title).font(.headline) }
                    Text(item.text).textSelection(.enabled)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(20)
            }
            .navigationTitle("From \(item.from)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Close", systemImage: "xmark") { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Button("Copy") {
                        store.copy(item)
                        dismiss()
                    }
                }
            }
        }
        .orbitControls()
        .presentationDetents([.medium, .large])
    }
}
