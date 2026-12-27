// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// View and control a paired PC's screen (PROTOCOL 15, 19.6, 20.6): the picture full width, a trackpad or touch
/// mouse, the iPhone keyboard with sticky Ctrl / Alt / Shift / Win and shortcuts, and Paste. The PC may ask its user
/// first. Over the H.264 stream when the PC sends one (Windows), else the basic picture stream (Mac).
struct PCScreenView: View {
    let device: Device
    /// Remote control: the trackpad and keyboard without the picture (Features → Remote control).
    var remote = false
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @StateObject private var model: ScreenModel
    @State private var keyboard = false
    @State private var help = !UserDefaults.standard.bool(forKey: "screenHelpSeen")

    init(device: Device, remote: Bool = false) {
        self.device = device
        self.remote = remote
        _model = StateObject(wrappedValue: ScreenModel(device: device, remote: remote))
    }

    var body: some View {
        VStack(spacing: 0) {
            topBar
            ZStack {
                content
                if model.locked {
                    Pill(text: "\(model.name) is locked or showing an admin prompt · waiting for it")
                        .frame(maxHeight: .infinity, alignment: .top)
                        .padding(.top, 12)
                }
                if let n = model.note {
                    Pill(text: n)
                        .frame(maxHeight: .infinity, alignment: .bottom)
                        .padding(.bottom, 12)
                }
                if help && model.isLive {
                    GestureHelp(trackpad: model.trackpad) {
                        help = false
                        UserDefaults.standard.set(true, forKey: "screenHelpSeen")
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            if model.isLive {
                if keyboard { KeyboardPanel(model: model) }
                bottomBar
            }
        }
        .background(Color.black.ignoresSafeArea())
        .background(KeyCatcher(active: keyboard && model.isLive, onText: { model.typeText($0) }, onBackspace: { model.backspace() })
            .frame(width: 1, height: 1)
            .opacity(0.01))
        .environment(\.colorScheme, .dark)
        .toolbar(.hidden, for: .navigationBar)
        .task { await model.open(client: { [store, device] in store.agent(device.id).map { store.client($0) } }, from: store.phoneName) }
        .onDisappear { model.close() }
        .onChange(of: scenePhase) { _, p in
            if p == .active { model.resume() } else { model.pause() }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .connecting:
            Center(text: "Connecting to \(model.name)…", busy: true)
        case .waiting:
            Center(text: "Waiting for approval on \(model.name)…", busy: true)
        case .failed(let message):
            VStack(spacing: 16) {
                Image(systemName: "display.trianglebadge.exclamationmark")
                    .font(.largeTitle)
                    .foregroundStyle(.secondary)
                Text(message)
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.white)
                Button("Try again") { model.retryAfterFailure() }
                    .buttonStyle(.bordered)
            }
            .padding(32)
        case .live:
            ZStack {
                ScreenCanvas(model: model, trackpad: model.trackpad)
                if model.waitingForPicture { Center(text: "Waiting for the screen…", busy: true).allowsHitTesting(false) }
            }
        }
    }

    private var topBar: some View {
        HStack(spacing: 12) {
            Button { dismiss() } label: {
                Image(systemName: "chevron.left").font(.title3.weight(.semibold)).frame(width: 36, height: 36)
            }
            .accessibilityLabel("Back")
            VStack(alignment: .leading, spacing: 1) {
                Text(model.name).font(.headline).lineLimit(1)
                if model.isLive {
                    Text("\(model.trackpad ? "Trackpad" : "Touch") · \(model.qualityLabel)")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
            Spacer()
            if model.isLive {
                Menu {
                    if model.monitors.count > 1 {
                        Picker("Screen", selection: Binding(get: { model.monitor }, set: { model.pickMonitor($0) })) {
                            ForEach(model.monitors, id: \.index) { m in
                                Text(m.primary == true ? "Screen \(m.index + 1) (main)" : "Screen \(m.index + 1)").tag(m.index)
                            }
                        }
                    }
                    if model.remote {
                        EmptyView()
                    } else if model.video {
                        Picker("Quality", selection: Binding(get: { model.presetId }, set: { model.pickPreset($0) })) {
                            ForEach(VideoPreset.all, id: \.id) { Text($0.label).tag($0.id) }
                        }
                    } else {
                        Picker("Quality", selection: Binding(get: { model.qualityId }, set: { model.pickQuality($0) })) {
                            ForEach(ScreenQuality.all, id: \.id) { Text($0.label).tag($0.id) }
                        }
                    }
                    Button { help = true } label: { Label("Gestures", systemImage: "hand.tap") }
                } label: {
                    Image(systemName: "ellipsis.circle").font(.title3).frame(width: 36, height: 36)
                }
                .accessibilityLabel("View options")
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .foregroundStyle(.white)
    }

    private var bottomBar: some View {
        HStack(spacing: 0) {
            BarButton(icon: "keyboard", label: "Keyboard", on: keyboard) { keyboard.toggle() }
            if !model.remote {
                BarButton(icon: model.trackpad ? "rectangle.and.hand.point.up.left" : "hand.tap", label: model.trackpad ? "Trackpad" : "Touch",
                          on: false) { model.setTrackpad(!model.trackpad) }
            }
            // The system Paste button reads the clipboard without a prompt, only when tapped.
            PasteButton(payloadType: String.self) { strings in
                Task { @MainActor in model.paste(strings.joined(separator: "\n")) }
            }
            .labelStyle(.iconOnly)
            .buttonBorderShape(.capsule)
            .tint(.gray)
            .frame(maxWidth: .infinity)
            if !model.remote {
                BarButton(icon: "arrow.up.left.and.arrow.down.right", label: "Fit", on: false) { model.fit() }
            }
        }
        .padding(.vertical, 6)
        .foregroundStyle(.white)
    }
}

private struct BarButton: View {
    let icon: String
    let label: String
    let on: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(spacing: 2) {
                Image(systemName: icon).font(.body)
                Text(label).font(.caption2)
            }
            .frame(maxWidth: .infinity, minHeight: 44)
            .foregroundStyle(on ? Color.accentColor : Color.white)
        }
        .accessibilityLabel(label)
    }
}

private struct Center: View {
    let text: String
    let busy: Bool

    var body: some View {
        VStack(spacing: 12) {
            if busy { ProgressView().tint(.white) }
            Text(text).foregroundStyle(.white).multilineTextAlignment(.center)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

private struct Pill: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(.white)
            .multilineTextAlignment(.center)
            .padding(.horizontal, 12).padding(.vertical, 8)
            .background(Capsule().fill(Color.black.opacity(0.75)))
            .padding(.horizontal, 16)
            .allowsHitTesting(false)
    }
}

/// Ctrl / Alt / Shift / Win (tap: the next key; tap again: held; third tap: off), special keys and shortcuts.
private struct KeyboardPanel: View {
    @ObservedObject var model: ScreenModel

    var body: some View {
        VStack(spacing: 6) {
            HStack(spacing: 6) {
                ForEach(KeyItem.list(ScreenEvents.modifiers)) { k in
                    Chip(label: k.label, level: model.mods.level(k.key)) { model.mods.tap(k.key) }
                }
                Chip(label: "⌫", level: 0) { model.backspace() }
                Chip(label: "Enter", level: 0) { model.key("enter") }
            }
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(KeyItem.list(ScreenEvents.keys)) { k in Chip(label: k.label, level: 0) { model.key(k.key) } }
                }
                .padding(.horizontal, 12)
            }
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(KeyItem.list(ScreenEvents.shortcuts)) { k in Chip(label: k.label, level: 0) { model.key(k.key) } }
                }
                .padding(.horizontal, 12)
            }
        }
        .padding(.vertical, 8)
        .background(Color(white: 0.1))
    }
}

private struct KeyItem: Identifiable {
    let label: String
    let key: String
    var id: String { label + "|" + key }

    static func list(_ pairs: [(String, String)]) -> [KeyItem] { pairs.map { KeyItem(label: $0.0, key: $0.1) } }
}

private struct Chip: View {
    let label: String
    /// 0 off, 1 for the next key, 2 held.
    let level: Int
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(label)
                .font(.footnote.weight(.medium))
                .padding(.horizontal, 10).padding(.vertical, 7)
                .background(Capsule().fill(level == 2 ? Color.accentColor : Color(white: level == 1 ? 0.35 : 0.2)))
                .overlay(Capsule().stroke(level == 1 ? Color.accentColor : .clear, lineWidth: 1.5))
                .foregroundStyle(.white)
        }
        .buttonStyle(.plain)
    }
}

private struct GestureHelp: View {
    let trackpad: Bool
    let close: () -> Void
    @Environment(\.dynamicTypeSize) private var typeSize

    private var rows: [KeyItem] {
        KeyItem.list(trackpad
            ? [("Drag", "move the pointer"), ("Tap", "click at the pointer"), ("Tap twice", "double click"),
               ("Hold, then drag", "select text or drag"), ("Hold and lift", "right click"), ("Two-finger tap", "right click"),
               ("Two-finger drag", "scroll"), ("Pinch", "zoom (the view follows the pointer)")]
            : [("Tap", "click where you touch"), ("Drag", "drag or select there"), ("Hold", "right click"),
               ("Two-finger drag", "scroll"), ("Pinch", "zoom")])
    }

    private var list: some View {
        let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 2)) : AnyLayout(HStackLayout(alignment: .top))
        return VStack(alignment: .leading, spacing: 10) {
            ForEach(rows) { r in
                row {
                    Text(r.label).font(.subheadline.weight(.semibold))
                        .frame(width: typeSize.isAccessibilitySize ? nil : 130, alignment: .leading)
                    Text(r.key).font(.subheadline).foregroundStyle(.secondary)
                }
            }
            Text("Keyboard: sticky Ctrl, Alt, Shift and Win, and shortcuts. Paste sends this iPhone's clipboard.")
                .font(.footnote).foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    var body: some View {
        ZStack {
            Color.black.opacity(0.8).onTapGesture(perform: close)
            VStack(alignment: .leading, spacing: 10) {
                Text("Gestures").font(.headline)
                // As tall as it is, and scrolling where that doesn't fit (landscape, large text).
                ViewThatFits(in: .vertical) {
                    list
                    ScrollView { list }
                }
                Button("OK", action: close).buttonStyle(.borderedProminent).frame(maxWidth: .infinity)
            }
            .padding(20)
            .background(RoundedRectangle(cornerRadius: 16).fill(Color(white: 0.12)))
            .padding(24)
            .foregroundStyle(.white)
        }
    }
}
