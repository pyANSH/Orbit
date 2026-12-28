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
                Text(list.info.summary(Date())).font(.subheadline).foregroundStyle(Palette.muted)
                if !list.steps.isEmpty {
                    ProgressView(value: Double(list.info.done ?? 0), total: Double(list.steps.count))
                        .tint(list.info.done == list.steps.count ? Palette.live : Palette.text)
                        .accessibilityHidden(true) // the line above says it
                }
            }
            ForEach(list.parts.indices, id: \.self) { i in
                switch list.parts[i] {
                case .text(let text):
                    MarkdownView(blocks: Markdown.parse(text), image: picture)
                case .step(let item):
                    Button {
                        Task { _ = await change(.tick(item)) }
                    } label: {
                        HStack(spacing: 12) {
                            Image(systemName: item.done ? "checkmark.circle.fill" : "circle")
                                .font(.title2).foregroundStyle(item.done ? Palette.live : Palette.muted)
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(item.text).strikethrough(item.done)
                                    .foregroundStyle(item.done ? Palette.muted : Palette.text)
                                if !item.detail.isEmpty { Text(item.detail).font(.subheadline).foregroundStyle(Palette.muted) }
                            }
                            Spacer()
                        }
                        .multilineTextAlignment(.leading)
                        .frame(minHeight: 48).contentShape(.rect)
                    }
                    .accessibilityValue(item.done ? "Done" : "Not done")
                    .buttonStyle(.plain)
                    .listRowInsets(.vertical, 4)
                }
            }
            HStack {
                TextField("Add a step", text: $step).onSubmit(add)
                Button(action: add) {
                    Image(systemName: "plus.circle.fill").font(.title2).frame(width: 44, height: 44).contentShape(.rect)
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Add step")
                .disabled(step.allSatisfy(\.isWhitespace))
            }
            .listRowInsets(.vertical, 4)
        }.disabled(busy)
        if !list.steps.isEmpty && list.info.done == list.steps.count && list.info.keep != 0 {
            Section("All done") {
                Button("Keep until I delete it") { Task { _ = await change(.keep(0)) } }
                Button("Delete checklist", role: .destructive, action: remove)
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
