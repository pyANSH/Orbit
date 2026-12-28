// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

/// How the trackpad feels and what the viewer shows; kept on this iPhone for every PC.
struct ScreenSettingsSheet: View {
    @ObservedObject var model: ScreenModel
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    speed("Pointer speed", value: $model.pad.pointer)
                    speed("Scrolling speed", value: $model.pad.scrolling)
                    Toggle("Natural scrolling", isOn: $model.pad.natural)
                } footer: {
                    Text("With natural scrolling the page follows your fingers.")
                }
                Section {
                    Toggle("Mouse buttons", isOn: $model.showsButtons)
                    if model.video { Toggle("Connection details", isOn: $model.showsStats) }
                }
                if model.pad != PadSettings() {
                    Button("Reset trackpad settings") { model.pad = PadSettings() }
                }
            }
            .navigationTitle("Control settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
        .presentationDetents([.medium, .large])
    }

    private func speed(_ label: String, value: Binding<Double>) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            LabeledContent(label, value: value.wrappedValue.formatted(.percent.precision(.fractionLength(0))))
                .monospacedDigit()
                .accessibilityHidden(true)
            Slider(value: value, in: PadSettings.range, step: 0.1) {
                Text(label)
            } minimumValueLabel: {
                Image(systemName: "tortoise").foregroundStyle(.secondary)
            } maximumValueLabel: {
                Image(systemName: "hare").foregroundStyle(.secondary)
            }
            .accessibilityValue(value.wrappedValue.formatted(.percent.precision(.fractionLength(0))))
        }
        .padding(.vertical, 4)
    }
}

/// The PC's windows, to share one of them instead of the whole screen.
struct WindowPicker: View {
    @ObservedObject var model: ScreenModel
    @Environment(\.dismiss) private var dismiss
    @State private var windows: [ScreenWindow]?
    @State private var problem: String?

    var body: some View {
        NavigationStack {
            List {
                row(symbol: "display", icon: nil, title: "Whole screen", detail: nil, on: model.window == nil) { model.pickWindow(nil) }
                if let windows {
                    if windows.isEmpty {
                        Text("No windows available to share.").foregroundStyle(Palette.muted)
                    }
                    ForEach(windows) { w in
                        row(symbol: "macwindow", icon: w.icon, title: w.name, detail: w.title == w.name ? nil : w.title, on: model.window?.id == w.id) { model.pickWindow(w) }
                    }
                } else if let problem {
                    Text(problem).foregroundStyle(.secondary)
                    Button("Load windows again") { Task { await load() } }
                } else {
                    WaitingRow("Getting windows…").panelRow()
                }
            }
            .panelList()
            .navigationTitle("Share a window")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } } }
            .refreshable { await load() }
            .task { await load() }
        }
        .presentationDetents([.medium, .large])
    }

    private func load() async {
        problem = nil
        do {
            windows = try await model.windows()
        } catch {
            if !Task.isCancelled { windows = nil; problem = error.localizedDescription }
        }
    }

    private func row(symbol: String, icon: String?, title: String, detail: String?, on: Bool, pick: @escaping () -> Void) -> some View {
        Button {
            pick()
            dismiss()
        } label: {
            HStack(spacing: 12) {
                WindowIcon(symbol: symbol, icon: icon)
                    .frame(width: Metrics.rowIcon, height: Metrics.rowIcon)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).foregroundStyle(Color.primary).lineLimit(1)
                    if let detail, !detail.isEmpty { Text(detail).font(.subheadline).foregroundStyle(Palette.muted).lineLimit(2) }
                }
                Spacer()
                if on { Image(systemName: "checkmark").accessibilityHidden(true) }
            }
            .frame(minHeight: 44)
            .contentShape(.rect)
        }
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// Screen statistics change while the picker is open. Decode each window's PNG only when it changes.
private struct WindowIcon: View {
    let symbol: String
    let icon: String?
    @State private var image: UIImage?

    var body: some View {
        Group {
            if let image {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                Image(systemName: symbol).foregroundStyle(Palette.muted)
            }
        }
        .task(id: icon) {
            image = nil
            guard let icon, let bytes = Data(base64Encoded: String(icon.dropFirst(22))),
                  let ready = await UIImage(data: bytes)?.byPreparingForDisplay(), !Task.isCancelled else { return }
            image = ready
        }
    }
}
