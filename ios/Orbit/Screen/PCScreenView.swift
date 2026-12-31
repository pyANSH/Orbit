// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// View and control a paired PC's screen (PROTOCOL 15, 19.6, 20.6): the picture, a trackpad or touch mouse, the
/// iPhone's keyboard with the PC's own modifiers and shortcuts, and Paste. The PC may ask its user first. In landscape
/// the picture gets the whole height and the buttons stand in a column beside it.
struct PCScreenView: View {
    let device: Device
    /// Remote control: the trackpad and keyboard without the picture (Features → Remote control).
    var remote = false
    /// Something covers the viewer (the screen lock): keys from a connected keyboard must not reach the PC.
    var covered = false
    /// Tells whether the picture floats over other apps.
    @Binding var floats: Bool
    @EnvironmentObject var store: Store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.verticalSizeClass) private var height
    @Environment(\.isSceneCaptured) private var captured
    @StateObject private var model: ScreenModel
    @State private var keyboard = false
    @State private var help = !UserDefaults.standard.bool(forKey: "screenHelpSeen")
    @State private var settings = false
    @State private var picksWindow = false
    @State private var showsCaptured = false
    @State private var password = ""

    init(device: Device, remote: Bool = false, keyboard: Bool = false, covered: Bool = false,
         floats: Binding<Bool> = .constant(false)) {
        self.device = device
        self.remote = remote
        self.covered = covered
        _floats = floats
        _keyboard = State(initialValue: keyboard)
        _model = StateObject(wrappedValue: ScreenModel(device: device, remote: remote))
    }

    private var landscape: Bool { height == .compact }
    private var typing: Bool { keyboard && model.isLive }

    var body: some View {
        // One layout that turns, so the picture and its zoom stay when the iPhone does.
        let turn = landscape ? AnyLayout(HStackLayout(spacing: 0)) : AnyLayout(VStackLayout(spacing: 0))
        turn {
            if !landscape { topBar }
            VStack(spacing: 0) {
                stage
                if typing { KeyPanel(model: model, landscape: landscape) }
                if model.isLive && model.showsButtons && !(typing && landscape) { MouseButtons(model: model) }
            }
            if landscape { rail } else if model.isLive { bottomBar }
        }
        .disabled(model.floating)
        .allowsHitTesting(!model.floating)
        .overlay {
            if model.floating {
                Button("Return to screen", systemImage: "pip.exit") { model.restoreScreen() }
                    .buttonStyle(.primaryInline)
            }
        }
        .background(Color.black.ignoresSafeArea())
        .background(KeyCatcher(model: model, active: takesKeys, keyboard: keyboard)
            .frame(width: 1, height: 1)
            .opacity(0.01))
        .environment(\.colorScheme, .dark)
        .toolbar(.hidden, for: .navigationBar)
        .defersSystemGestures(on: .all)
        .persistentSystemOverlays(.hidden)
        .sheet(isPresented: $settings) { ScreenSettingsSheet(model: model) }
        .sheet(isPresented: $picksWindow) { WindowPicker(model: model) }
        .alert("Admin password of \(model.name)", isPresented: asksPassword, presenting: model.adminAsk) { ask in
            SecureField("Password", text: $password)
            Button("Turn on admin mode") {
                model.answerAdmin(password, ask)
                password = ""
            }
            Button("Cancel", role: .cancel) { password = "" }
        } message: { ask in
            if let e = ask.error { Text(e) }
        }
        .task { await model.open(client: { [store, device] in store.agent(device.id).map { store.client($0) } }, from: store.phoneName) }
        .onAppear { ScreenOrientation.viewerOpened() }
        .onDisappear {
            model.close()
            ScreenOrientation.viewerClosed()
            UIApplication.shared.isIdleTimerDisabled = false
        }
        .onChange(of: scenePhase) { _, p in
            // Control Center or a call banner is no reason to stop: only leaving Orbit is.
            if p == .active { model.resume() } else if p == .background && !model.floating { model.pause() }
            keepAwake()
        }
        .onChange(of: model.phase) { _, _ in keepAwake() }
        .onChange(of: model.floating) { _, on in floats = on }
        .onChange(of: captured) { _, on in if !on { showsCaptured = false } }
    }

    /// Reading along or working with a connected keyboard doesn't touch the iPhone, which would go dark.
    private func keepAwake() { UIApplication.shared.isIdleTimerDisabled = model.isLive && scenePhase == .active }

    private var takesKeys: Bool { !covered && !model.floating && model.isLive && !settings && !picksWindow && model.adminAsk == nil }

    private var asksPassword: Binding<Bool> {
        Binding(get: { model.adminAsk != nil }, set: { if !$0 { model.adminAsk = nil } })
    }

    // MARK: the picture

    private var stage: some View {
        ZStack {
            content
            if model.isLive {
                if let s = model.stats {
                    Text(s)
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(.white)
                        .padding(.horizontal, 8).padding(.vertical, 4)
                        .background(RoundedRectangle(cornerRadius: 8).fill(Color.black.opacity(0.7)))
                        .padding(8)
                        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                        .allowsHitTesting(false)
                }
                VStack(spacing: 8) {
                    if model.locked { Note(text: "Waiting for \(model.name): it's locked or showing an admin prompt.") }
                    Spacer(minLength: 0)
                    if let n = model.note { Note(text: n) }
                }
                .padding(12)
                .allowsHitTesting(false)
                if help {
                    GestureHelp(trackpad: model.trackpad, remote: remote) {
                        help = false
                        UserDefaults.standard.set(true, forKey: "screenHelpSeen")
                    }
                }
            }
            cover
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    /// The PC's screen doesn't go into the app switcher's picture, nor unasked into a recording or a mirrored screen.
    @ViewBuilder private var cover: some View {
        if !remote && model.isLive {
            if scenePhase != .active {
                Color.black
            } else if captured && !showsCaptured {
                ZStack {
                    Color.black
                    VStack(spacing: 16) {
                        Text("This iPhone's screen is being recorded or mirrored.")
                            .multilineTextAlignment(.center)
                        Button("Show \(model.name)") { showsCaptured = true }
                            .buttonStyle(.bordered)
                    }
                    .foregroundStyle(.white)
                    .padding(24)
                }
            }
        }
    }

    @ViewBuilder private var content: some View {
        switch model.phase {
        case .connecting:
            Center(text: "Connecting to \(model.name)…")
        case .waiting:
            Center(text: "Waiting for approval on \(model.name)…")
        case .failed(let message):
            VStack(spacing: 16) {
                Image(systemName: "display.trianglebadge.exclamationmark")
                    .font(.largeTitle)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text(message)
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.white)
                Button("Try again") { model.retryAfterFailure() }
                    .buttonStyle(.bordered)
            }
            .padding(24)
        case .live:
            ZStack {
                ScreenCanvas(model: model, trackpad: model.trackpad, keyboard: typing)
                    .padding(remote ? 8 : 0)
                if model.waitingForPicture {
                    Center(text: remote ? "Connecting to \(model.name)…" : "Waiting for the screen…").allowsHitTesting(false)
                }
            }
        }
    }

    // MARK: the buttons

    private var topBar: some View {
        HStack(spacing: 4) {
            backButton
            Text(model.window?.name ?? model.name).font(.headline).lineLimit(1)
            Spacer()
            if model.isLive {
                rotateButton
                moreMenu
            }
        }
        .padding(.horizontal, 8)
        .foregroundStyle(.white)
    }

    private var bottomBar: some View {
        HStack(spacing: 0) {
            keyboardButton
            if !remote { modeButton }
            pasteButton
            if !remote { fitButton }
        }
        .padding(.vertical, 4)
        .foregroundStyle(.white)
    }

    /// Landscape: beside the picture. With the keyboard open there is room for three buttons.
    private var rail: some View {
        VStack(spacing: 0) {
            if !typing { backButton }
            if model.isLive {
                Spacer(minLength: 0)
                keyboardButton
                if !typing && !remote { modeButton }
                pasteButton
                if !typing {
                    if !remote { fitButton }
                    rotateButton
                }
                moreMenu
            }
            Spacer(minLength: 0)
        }
        .frame(width: 56)
        .foregroundStyle(.white)
    }

    private var backButton: some View {
        Button { dismiss() } label: { BarIcon(icon: "chevron.left") }
            .accessibilityLabel("Back")
    }

    private var rotateButton: some View {
        Button { ScreenOrientation.turn(toLandscape: !landscape) } label: { BarIcon(icon: landscape ? "rectangle.portrait.rotate" : "rectangle.landscape.rotate") }
            .accessibilityLabel(landscape ? "Turn to portrait" : "Turn to landscape")
    }

    private var keyboardButton: some View {
        BarButton(icon: "keyboard", label: "Keyboard", on: keyboard, compact: landscape) { keyboard.toggle() }
    }

    private var modeButton: some View {
        BarButton(icon: model.trackpad ? "rectangle.and.hand.point.up.left" : "hand.tap", label: model.trackpad ? "Trackpad" : "Touch",
                  compact: landscape) { model.setTrackpad(!model.trackpad) }
            .accessibilityHint(model.trackpad ? "Switches to touch" : "Switches to the trackpad")
    }

    private var fitButton: some View {
        BarButton(icon: "arrow.down.right.and.arrow.up.left", label: "Fit", compact: landscape) { model.fit() }
            .accessibilityLabel("Show the whole picture")
    }

    /// The system Paste button reads the clipboard without a prompt, only when tapped.
    private var pasteButton: some View {
        PasteButton(payloadType: String.self) { strings in
            Task { @MainActor in model.paste(strings.joined(separator: "\n")) }
        }
        .labelStyle(.iconOnly)
        .buttonBorderShape(.capsule)
        .tint(.gray)
        .frame(maxWidth: .infinity, minHeight: 44)
        .accessibilityLabel("Paste on \(model.name)")
    }

    private var moreMenu: some View {
        Menu {
            if model.canFloat {
                Button("Picture in Picture", systemImage: "pip.enter") {
                    keyboard = false
                    model.floatScreen()
                }
            }
            if model.monitors.count > 1 && !remote {
                Picker("Screen", selection: Binding(get: { model.monitor }, set: { model.pickMonitor($0) })) {
                    ForEach(model.monitors, id: \.index) { m in
                        Text(m.primary == true ? "Screen \(m.index + 1) (main)" : "Screen \(m.index + 1)").tag(m.index)
                    }
                }
            }
            if model.canShareWindows {
                Button { picksWindow = true } label: { Label("Share a window…", systemImage: "macwindow") }
                if model.window != nil { Toggle("Fit window to this iPhone", isOn: $model.fitsWindow) }
            }
            if !remote {
                Menu {
                    if model.video {
                        Picker("Quality", selection: Binding(get: { model.presetId }, set: { model.pickPreset($0) })) {
                            ForEach(VideoPreset.all, id: \.id) { Text($0.label).tag($0.id) }
                        }
                    } else {
                        Picker("Quality", selection: Binding(get: { model.qualityId }, set: { model.pickQuality($0) })) {
                            ForEach(ScreenQuality.all, id: \.id) { Text($0.label).tag($0.id) }
                        }
                    }
                } label: { Label("Quality", systemImage: "slider.horizontal.3") }
            }
            if model.canAdmin {
                Toggle(isOn: Binding(get: { model.admin }, set: { _ in model.toggleAdmin() })) { Label("Admin mode", systemImage: "lock.shield") }
            }
            Button { settings = true } label: { Label("Control settings", systemImage: "gearshape") }
            Button { help = true } label: { Label("Gestures", systemImage: "hand.tap") }
        } label: {
            BarIcon(icon: "ellipsis.circle")
        }
        .accessibilityLabel("More")
    }
}

private struct BarIcon: View {
    let icon: String

    var body: some View {
        Image(systemName: icon).font(.title3).frame(width: 44, height: 44).contentShape(Rectangle())
    }
}

private struct BarButton: View {
    let icon: String
    let label: String
    var on = false
    /// The icon alone (landscape).
    var compact = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(spacing: 2) {
                Image(systemName: icon).font(compact ? .title3 : .body)
                if !compact { Text(label).font(.caption2) }
            }
            .frame(maxWidth: .infinity, minHeight: 44)
            .contentShape(Rectangle())
            .foregroundStyle(on ? Color.accentColor : Color.white)
        }
        .accessibilityLabel(label)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

private struct Center: View {
    let text: String

    var body: some View {
        VStack(spacing: 12) {
            ProgressView().tint(.white)
            Text(text).foregroundStyle(.white).multilineTextAlignment(.center)
        }
        .padding(24)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

private struct Note: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(.white)
            .padding(.horizontal, 12).padding(.vertical, 8)
            .background(RoundedRectangle(cornerRadius: 12).fill(Color.black.opacity(0.8)))
    }
}

/// The mouse's buttons under the picture. Each stays down as long as a finger is on it, so another finger can drag.
private struct MouseButtons: View {
    let model: ScreenModel

    var body: some View {
        HStack(spacing: 4) {
            MouseButton(model: model, button: ScreenEvents.left, name: "Left")
            MouseButton(model: model, button: ScreenEvents.middle, name: "Middle").frame(width: 64)
            MouseButton(model: model, button: ScreenEvents.right, name: "Right")
        }
        .frame(height: 48)
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
    }
}

private struct MouseButton: View {
    let model: ScreenModel
    let button: String
    let name: String
    /// Falls back to false also when iOS takes the touch away, so the button always comes up on the PC.
    @GestureState private var down = false

    var body: some View {
        RoundedRectangle(cornerRadius: 12)
            .fill(Color(white: down ? 0.35 : 0.18))
            .overlay(Text(name).font(.caption).foregroundStyle(.secondary))
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0).updating($down) { _, s, _ in s = true })
            .onChange(of: down) { _, on in if on { model.press(button, at: model.pointer, by: .button) } else { model.release(button, by: .button) } }
            .onDisappear { model.release(button, by: .button) }
            .accessibilityElement()
            .accessibilityLabel("\(name) mouse button")
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { model.click(button, at: model.pointer) }
    }
}

/// The PC's modifiers (tap: the next key; tap again: held; third tap: off), special keys and shortcuts. Portrait has
/// three rows; landscape one, because the keyboard leaves little of the picture there.
private struct KeyPanel: View {
    @ObservedObject var model: ScreenModel
    let landscape: Bool

    var body: some View {
        VStack(spacing: 4) {
            if !model.composing.isEmpty {
                Text(model.composing)
                    .underline()
                    .lineLimit(1)
                    .truncationMode(.head)
                    .foregroundStyle(.white)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 12)
            }
            if landscape {
                scroller {
                    modifiers
                    chips(model.keys.keys)
                    chips(model.keys.shortcuts)
                }
            } else {
                HStack(spacing: 4) {
                    modifiers
                    chips(Array(model.keys.keys.prefix(2)), wide: true)
                }
                .padding(.horizontal, 12)
                scroller { chips(Array(model.keys.keys.dropFirst(2))) }
                scroller { chips(model.keys.shortcuts) }
            }
        }
        .padding(.vertical, 4)
        .background(Color(white: 0.1))
    }

    private var modifiers: some View {
        ForEach(model.keys.modifiers) { k in
            let level = model.mods.level(k.key)
            Chip(item: k, level: level, wide: !landscape) { model.mods.tap(k.key) }
                .accessibilityValue(level == 0 ? "Off" : level == 1 ? "On for the next key" : "Held")
        }
    }

    private func chips(_ items: [ScreenKeys.Item], wide: Bool = false) -> some View {
        ForEach(items) { k in Chip(item: k, wide: wide) { model.key(k.key) } }
    }

    private func scroller<C: View>(@ViewBuilder _ row: () -> C) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4, content: row).padding(.horizontal, 12)
        }
    }
}

private struct Chip: View {
    let item: ScreenKeys.Item
    /// 0 off, 1 for the next key, 2 held.
    var level = 0
    var wide = false
    let action: () -> Void

    /// Keys that go on while they are held, like on a keyboard.
    private static let repeating: Set<String> = ["left", "right", "up", "down", "delete", "pageup", "pagedown", "volumeup", "volumedown"]

    var body: some View {
        Button(action: action) {
            Text(item.label)
                .font(.footnote.weight(.medium))
                .lineLimit(1)
                .padding(.horizontal, wide ? 4 : 12)
                .frame(minWidth: 40, maxWidth: wide ? .infinity : nil, minHeight: 40)
                .background(RoundedRectangle(cornerRadius: 8).fill(level == 2 ? Color.accentColor : Color(white: level == 1 ? 0.35 : 0.2)))
                .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(level == 1 ? Color.accentColor : .clear, lineWidth: 1.5))
                .foregroundStyle(.white)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .buttonRepeatBehavior(Self.repeating.contains(item.key) ? .enabled : .disabled)
        .accessibilityLabel(item.spoken ?? item.label)
    }
}

private struct GestureHelp: View {
    let trackpad: Bool
    let remote: Bool
    let close: () -> Void
    @Environment(\.dynamicTypeSize) private var typeSize

    private struct Row: Identifiable {
        let id: String
        let does: String
    }

    private var rows: [Row] {
        var r = trackpad
            ? [("Drag", "move the pointer"), ("Tap", "click"), ("Tap twice", "double click"),
               ("Hold, then drag", "drag with one finger, then continue with another"), ("Hold and lift", "right click")]
            : [("Tap", "click there"), ("Drag", "select or drag"), ("Hold", "right click")]
        r += [("Two-finger drag", "scroll"), ("Two-finger tap", "right click"), ("Three-finger tap", "middle click")]
        if !remote { r.append(("Pinch", "zoom")) }
        return r.map { Row(id: $0.0, does: $0.1) }
    }

    private var list: some View {
        let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 0)) : AnyLayout(HStackLayout(alignment: .top))
        return VStack(alignment: .leading, spacing: 8) {
            ForEach(rows) { r in
                row {
                    Text(r.id).font(.subheadline.weight(.semibold))
                        .frame(width: typeSize.isAccessibilitySize ? nil : 136, alignment: .leading)
                    Text(r.does).font(.subheadline).foregroundStyle(.secondary)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    var body: some View {
        ZStack {
            Color.black.opacity(0.8).onTapGesture(perform: close)
            VStack(alignment: .leading, spacing: 12) {
                Text(trackpad ? "Trackpad gestures" : "Touch gestures").font(.headline).accessibilityAddTraits(.isHeader)
                // As tall as it is, and scrolling where that doesn't fit (landscape, large text).
                ViewThatFits(in: .vertical) {
                    list
                    ScrollView { list }
                }
                Button("Close", action: close).buttonStyle(.primary)
            }
            .padding(16)
            .frame(maxWidth: 440)
            .background(RoundedRectangle(cornerRadius: 16).fill(Color(white: 0.12)))
            .padding(16)
            .foregroundStyle(.white)
        }
    }
}
