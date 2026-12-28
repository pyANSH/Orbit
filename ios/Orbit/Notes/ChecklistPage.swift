// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct ChecklistPage: View {
    let list: Checklist
    let busy: Bool
    let change: (VaultOperation) async -> Bool
    let remove: () -> Void
    let picture: (String, String, Bool) -> AnyView
    @State private var step = ""

    var body: some View {
        Section {
            VStack(alignment: .leading, spacing: 12) {
                Text(list.info.summary(Date())).font(.subheadline).foregroundStyle(.secondary)
                if !list.steps.isEmpty {
                    ProgressView(value: Double(list.info.done ?? 0), total: Double(list.steps.count))
                        .accessibilityHidden(true) // the line above says it
                }
            }
            ForEach(list.parts.indices, id: \.self) { i in
                switch list.parts[i] {
                case .text(let text):
                    MarkdownView(blocks: Markdown.parse(text), toggle: { _ in }, image: picture)
                case .step(let item):
                    Button {
                        Task { _ = await change(.tick(item)) }
                    } label: {
                        HStack(spacing: 12) {
                            Image(systemName: item.done ? "checkmark.square.fill" : "square").font(.title2)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(item.text).strikethrough(item.done)
                                if !item.detail.isEmpty { Text(item.detail).font(.subheadline).foregroundStyle(.secondary) }
                            }
                            Spacer()
                        }
                        .frame(minHeight: 48).contentShape(.rect)
                    }
                    .accessibilityValue(item.done ? "Done" : "Not done")
                    .buttonStyle(.plain)
                    .listRowInsets(.vertical, 4)
                }
            }
            HStack {
                TextField("Add a step", text: $step).onSubmit(add)
                Button("Add step", systemImage: "plus.circle", action: add)
                    .labelStyle(.iconOnly).frame(width: 44, height: 44).buttonStyle(.borderless)
                    .disabled(step.allSatisfy(\.isWhitespace))
            }
            .listRowInsets(.vertical, 4)
        }.disabled(busy)
        if !list.steps.isEmpty && list.info.done == list.steps.count && list.info.keep != 0 {
            Section("All done") {
                Button("Remove now", role: .destructive, action: remove)
                Button("Keep") { Task { _ = await change(.keep(0)) } }
            }.disabled(busy)
        }
        if let days = list.info.keep, list.info.expires != nil {
            Button("Keep for 7 more days") { Task { _ = await change(.keep(days + 7)) } }.disabled(busy)
        }
    }

    private func add() {
        let text = step
        guard !text.allSatisfy(\.isWhitespace) else { return }
        Task { if await change(.add(text)), step == text { step = "" } }
    }
}
