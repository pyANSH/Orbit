// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import Combine
import SwiftUI

/// The shared features file (bundled by project.yml), as Set up Orbit reads it (SetupTour).
enum SetupFile {
    static let data: Data? = Bundle.main.url(forResource: "features", withExtension: "json").flatMap { try? Data(contentsOf: $0) }
    static let steps: [SetupTour.Step] = SetupTour.steps(data)
    static let shown: [SetupTour.ShownParts] = SetupTour.shown(data)

    /// A part's switch: push is PushCenter's, the others Features'.
    @MainActor static func partOn(_ id: String) -> Bool { id == "push" ? PushCenter.shared.on : Features.isOn(id) }

    /// The parts on now, read on the main actor so Core's checks get a plain (nonisolated) closure.
    @MainActor static func onParts() -> Set<String> { Set(steps.flatMap(\.parts).filter { partOn($0) }) }
    @MainActor static func isOn(_ s: SetupTour.Step) -> Bool { let on = onParts(); return SetupTour.isOn(s, partOn: { on.contains($0) }) }

    @MainActor static func count() -> SetupCount { let on = onParts(); return SetupTour.count(steps, partOn: { on.contains($0) }) }

    /// A paired PC's own count, from its device entry (PROTOCOL 48.5); nil from a PC that doesn't send it.
    static func count(of d: Device) -> SetupCount? {
        d.features.flatMap { SetupTour.pcCount(shown, list: $0.list) }
    }
}

/// Set up Orbit: a card at the top of Home that steps through every feature this iPhone has, one at a time (turn it
/// on or set it up, keep it, or say no), then "Finishing up Orbit" and Done. Later hides it; the count reopens it.
/// Decisions are stored per step (SetupTour.decidedKey); Done for good (SetupTour.doneKey).
struct SetupBar: View {
    let steps: [SetupTour.Step]
    @Binding var index: Int
    let later: () -> Void
    let done: () -> Void

    @ObservedObject private var push = PushCenter.shared
    @AppStorage(SetupTour.decidedKey) private var decidedRaw = ""
    @State private var tick = 0
    @State private var finished = false
    @State private var working = false
    /// The feature page open in Settings for "Set up" (push).
    @State private var setupPage: String?
    @Environment(\.homeAccent) private var accent
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let _ = tick
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                if index > 0 {
                    Button { move(-1) } label: {
                        Image(systemName: "chevron.left").font(.subheadline.weight(.semibold))
                            .frame(minWidth: 32, minHeight: 44, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
                    .accessibilityLabel("Back")
                }
                Text(SetupTour.title).font(.headline).accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                if index < steps.count {
                    Text(SetupTour.progress(index, of: steps.count))
                        .font(.subheadline.monospacedDigit()).foregroundStyle(.secondary)
                        .accessibilityLabel("Feature \(index + 1) of \(steps.count)")
                }
            }
            ProgressView(value: Double(min(index, steps.count)), total: Double(max(steps.count, 1)))
                .tint(accent)
                .accessibilityHidden(true)
            if index < steps.count {
                stepView(steps[index])
            } else if !finished {
                HStack(spacing: 10) {
                    ProgressView()
                    Text(SetupTour.finishing).font(.subheadline)
                }
                .accessibilityElement(children: .combine)
                .task {
                    try? await Task.sleep(nanoseconds: 1_200_000_000)
                    finished = true
                }
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    Label(SetupTour.finished, systemImage: "checkmark.circle.fill")
                        .font(.body.weight(.semibold))
                        .foregroundStyle(.green)
                    Text(SetupFile.count().text).font(.subheadline).foregroundStyle(.secondary)
                    Button(action: done) { Text("Done").frame(maxWidth: .infinity) }
                        .buttonStyle(.borderedProminent)
                        .tint(accent)
                        .foregroundStyle(HomeInk.onAccent)
                }
            }
            Text(SetupTour.footer)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .homePanel()
        .accessibilityElement(children: .contain)
        .onReceive(NotificationCenter.default.publisher(for: UserDefaults.didChangeNotification).receive(on: RunLoop.main)) { _ in
            tick &+= 1
        }
        .sheet(item: Binding(get: { setupPage.map(PageBox.init) }, set: { setupPage = $0?.id })) { box in
            SettingsView(startFeature: box.id)
        }
        .onChange(of: setupPage) { _, page in
            // Back from "Set up": the step counts as on once its switch is on; otherwise it stays to decide.
            guard page == nil, index < steps.count else { return }
            let s = steps[index]
            if s.kind == .setup && SetupFile.isOn(s) { decide(s, "on") }
        }
    }

    @ViewBuilder private func stepView(_ s: SetupTour.Step) -> some View {
        let on = SetupFile.isOn(s)
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 12) {
                Image(systemName: s.symbol)
                    .font(.title2)
                    .foregroundStyle(accent)
                    .frame(minWidth: 32)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(s.name).font(.body.weight(.semibold))
                        if on {
                            Text("On").font(.caption.weight(.semibold))
                                .padding(.horizontal, 6).padding(.vertical, 2)
                                .background(Capsule().fill(Color.green.opacity(0.18)))
                                .foregroundStyle(.green)
                        }
                    }
                    Text(s.line).font(.subheadline).foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("\(s.name), \(on ? "on" : "off"). \(s.line)")
            let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
                : AnyLayout(HStackLayout(spacing: 8))
            layout {
                if on {
                    Button("Keep it") { decide(s, "on") }
                        .buttonStyle(.borderedProminent)
                        .tint(accent)
                        .foregroundStyle(HomeInk.onAccent)
                } else {
                    Button(s.kind == .setup ? "Set up" : "Turn on") { turnOn(s) }
                        .buttonStyle(.borderedProminent)
                        .tint(accent)
                        .foregroundStyle(HomeInk.onAccent)
                        .accessibilityHint(s.kind == .setup ? "Opens its settings" : "")
                }
                Button("I don’t want it") { decline(s) }
                    .buttonStyle(.bordered)
                Spacer(minLength: 0)
                Button("Later", action: later)
                    .buttonStyle(.borderless)
                    .foregroundStyle(.secondary)
                    .accessibilityHint("Hides Set up Orbithread. The features count on Home opens it again.")
            }
            .disabled(working)
            .font(.subheadline.weight(.medium))
            .lineLimit(2)
        }
    }

    // MARK: actions

    private func turnOn(_ s: SetupTour.Step) {
        if s.kind == .setup {
            setupPage = s.parts.first { SetupTour.setupParts.contains($0) } ?? s.parts[0]
            return
        }
        for p in s.parts { Features.set(p, on: true) }
        guard s.asks == "microphone", AVAudioApplication.shared.recordPermission == .undetermined else {
            decide(s, "on")
            return
        }
        // The microphone is asked now, while the person says yes to it (the feature works without it until used).
        working = true
        Task {
            _ = await AVAudioApplication.requestRecordPermission()
            working = false
            decide(s, "on")
        }
    }

    private func decline(_ s: SetupTour.Step) {
        for p in s.parts {
            if SetupTour.setupParts.contains(p) {
                if p == "push" && push.on { Task { await push.turnOff() } }
            } else {
                Features.set(p, on: false)
            }
        }
        decide(s, "off")
    }

    private func decide(_ s: SetupTour.Step, _ choice: String) {
        var d = SetupTour.decode(decidedRaw)
        d[s.id] = choice
        decidedRaw = SetupTour.encode(d)
        tick &+= 1
        move(1)
    }

    private func move(_ by: Int) {
        let to = min(max(index + by, 0), steps.count)
        if to < steps.count { finished = false }
        if reduceMotion { index = to } else { withAnimation(.easeInOut(duration: 0.2)) { index = to } }
    }

    private struct PageBox: Identifiable { let id: String }
}

/// "N of M features on" for this iPhone, under Home's greeting while Set up Orbit is closed: tap opens it at the first
/// feature not decided yet.
struct SetupCountChip: View {
    let open: () -> Void
    @ObservedObject private var push = PushCenter.shared
    @State private var tick = 0

    var body: some View {
        let _ = tick
        let c = SetupFile.count()
        Button(action: open) {
            HStack(spacing: 6) {
                Image(systemName: "switch.2").accessibilityHidden(true)
                Text(c.text).monospacedDigit()
                Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(HomeInk.faint)
                    .accessibilityHidden(true)
            }
            .font(.footnote.weight(.medium))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 12)
            .frame(minHeight: 44)
            .background(HomeInk.surface, in: Capsule())
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(c.text)
        .accessibilityHint("Opens Set up Orbithread")
        .onReceive(NotificationCenter.default.publisher(for: UserDefaults.didChangeNotification).receive(on: RunLoop.main)) { _ in
            tick &+= 1
        }
    }
}
