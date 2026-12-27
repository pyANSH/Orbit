// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit
import WidgetKit

/// The words of Turn Orbit off, the same as on Android (OrbitOffUi.kt).
enum OrbitOffText {
    static let title = "Orbithread is off"
    static let turnOff = "Turn Orbithread off"
    static let turnOn = "Turn Orbithread on"
    static let ask = "Turn Orbithread off?"
    static let askLine = "Nothing syncs, shows or makes a sound on this iPhone until you turn it on. Your PCs see it as off."
    static let offLine = "Nothing syncs, shows or makes a sound on this iPhone until you turn it on."
}

/// Turn Orbit off on this iPhone (Core/OrbitOff.swift has the switch and the one request gate).
extension Store {
    /// Off: push is unregistered while requests still go out (Apple, the relay, the PCs; its switch comes back on
    /// with Orbit), the switch is stored, the PCs get one goodbye report each (at most 2 s, then nothing), ringing
    /// stops, and the 10 s loop ends (OrbitApp's task depends on `orbitOff`). The mic and screen sessions close with
    /// their screens, which Home no longer shows; their requests are refused from here on.
    func turnOrbitOff() async {
        guard !OrbitOff.isOff else { return }
        let push = PushCenter.shared
        push.store = self
        if push.on {
            await push.turnOff()
            OrbitOff.store.set(true, forKey: OrbitOff.pushKey)
        }
        guard OrbitOff.set(true) else { return }
        orbitOff = true
        stopRinging()
        ScreenPictures.shared.removeAll()
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0"
        let bye = OrbitOff.goodbye(id: phoneId, name: phoneName, version: version, time: IDs.iso(Date()))
        let clients = agents.map { client($0) }
        await OrbitOff.$bypass.withValue(true) {
            await withTaskGroup(of: Void.self) { race in
                race.addTask {
                    await withTaskGroup(of: Void.self) { all in
                        for c in clients { all.addTask { try? await c.report(bye) } }
                    }
                }
                race.addTask { try? await Task.sleep(nanoseconds: UInt64(OrbitOff.goodbyeSeconds * 1_000_000_000)) }
                await race.next()
                race.cancelAll()
            }
        }
        WidgetCenter.shared.reloadAllTimelines()
    }

    /// On: everything comes back and catches up (a refresh now), push included when it was on.
    func turnOrbitOn() async {
        guard OrbitOff.set(false) else { return }
        orbitOff = false
        if OrbitOff.store.bool(forKey: OrbitOff.pushKey) {
            OrbitOff.store.removeObject(forKey: OrbitOff.pushKey)
            PushCenter.shared.store = self
            await PushCenter.shared.turnOn()
        }
        WidgetCenter.shared.reloadAllTimelines()
        await refresh(force: true)
    }
}

/// Home while Orbit is off: what it means and Turn on. Settings stays in the bar.
struct OrbitOffView: View {
    @EnvironmentObject var store: Store
    @State private var busy = false

    var body: some View {
        VStack(spacing: 16) {
            Spacer()
            Image(systemName: "power").font(.system(size: 44, weight: .regular)).foregroundStyle(.secondary)
            Text(OrbitOffText.title).font(.title2.weight(.semibold))
            Text(OrbitOffText.offLine).font(.callout).foregroundStyle(.secondary).multilineTextAlignment(.center)
            Button {
                busy = true
                Task { await store.turnOrbitOn(); busy = false }
            } label: {
                Text(OrbitOffText.turnOn).frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .disabled(busy)
            Spacer()
        }
        .padding(24)
    }
}

/// The first rows of Settings: Turn Orbit off / on, and the Features switches.
struct OrbitPowerSection: View {
    @EnvironmentObject var store: Store
    @State private var askOff = false

    var body: some View {
        Section {
            if store.orbitOff {
                Button(OrbitOffText.turnOn) { Task { await store.turnOrbitOn() } }
            } else {
                Button(OrbitOffText.turnOff, role: .destructive) { askOff = true }
            }
        } footer: {
            Text(store.orbitOff ? OrbitOffText.offLine : "Orbithread is on. Turn it off to stop everything on this iPhone.")
        }
        .confirmationDialog(OrbitOffText.ask, isPresented: $askOff, titleVisibility: .visible) {
            Button(OrbitOffText.turnOff, role: .destructive) { Task { await store.turnOrbitOff() } }
        } message: {
            Text(OrbitOffText.askLine)
        }
    }
}

/// Settings → Features: one row per feature as the dashboard shows them (SetupTour.steps: files and screenshots are one,
/// so are the screen and the remote), name and what you get, a switch and an arrow. The switch turns it on or off; the
/// rest of the row opens its page (FeaturePageView, through `open`). Push is its own switch (PushCenter), whose page is
/// the flow it always had; the others are Features' own.
struct FeaturesSection: View {
    @Binding var open: String?
    @ObservedObject private var push = PushCenter.shared
    @State private var tick = 0

    var body: some View {
        Section {
            ForEach(SetupFile.steps, id: \.id) { f in
                HStack(spacing: 12) {
                    // The row opens the page; the switch beside it is its own control, each named for VoiceOver.
                    Button { open = f.id } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(f.name).foregroundStyle(.primary)
                            Text(f.line).font(.caption).foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(f.name)
                    .accessibilityHint("Opens its settings")
                    Toggle(f.name, isOn: FeatureSwitch.binding(f, push: push) { tick += 1 })
                        .labelsHidden()
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                        .accessibilityHidden(true)
                }
            }
        } header: {
            Text("Features")
        } footer: {
            Text("Turn off what you don’t use. Its settings are kept for when you turn it back on.")
        }
        .id(tick)
    }
}

/// A feature's switch: Push's is PushCenter's (its flow as always), the others Features' own.
enum FeatureSwitch {
    @MainActor
    static func binding(_ id: String, push: PushCenter, changed: @escaping () -> Void) -> Binding<Bool> {
        if id == "push" {
            return Binding(get: { push.on }, set: { on in Task { if on { await push.turnOn() } else { await push.turnOff() } } })
        }
        return Binding(get: { Features.isOn(id) }, set: { Features.set(id, on: $0); changed() })
    }

    /// A whole row's: on while any of its parts is; what it turns on is SetupTour.partsToTurnOn.
    @MainActor
    static func binding(_ s: SetupTour.Step, push: PushCenter, changed: @escaping () -> Void) -> Binding<Bool> {
        if s.parts.count == 1 { return binding(s.parts[0], push: push, changed: changed) }
        return Binding(get: { SetupFile.isOn(s) }, set: { on in
            for p in on ? SetupTour.partsToTurnOn(s, startsOff: Features.startsOff) : s.parts {
                binding(p, push: push, changed: {}).wrappedValue = on
            }
            changed()
        })
    }
}

/// A feature's page (Settings → Features → its row): its switch and line, then its settings. A row of several parts has
/// a switch for each, with what that part needs under it. While a part is off: only its switch and line. Push's page is
/// its own section, whose switch is the feature's and which takes the relay's address while it is off (that is how it
/// turns on).
struct FeaturePageView: View {
    let step: SetupTour.Step
    @ObservedObject private var push = PushCenter.shared
    @State private var tick = 0
    private static let words: [Features.Feature] = Features.list(SetupFile.data)

    var body: some View {
        List {
            if step.parts == ["push"] {
                Section { Text(step.line).font(.footnote).foregroundStyle(.secondary) }
                PushSettingsSection()
            } else if step.parts.count == 1 {
                part(step.parts[0], name: step.name, line: step.line)
                if !Features.isOn(step.parts[0]) || !FeatureExtras.ids.contains(step.parts[0]) {
                    Section {
                        Text(Features.isOn(step.parts[0]) ? FeaturePageText.nothingToSet : FeaturePageText.turnOn)
                            .foregroundStyle(.secondary)
                    }
                }
            } else {
                ForEach(step.parts, id: \.self) { id in
                    if id == "push" {
                        PushSettingsSection()
                    } else {
                        let w = Self.words.first { $0.id == id }
                        part(id, name: w?.name ?? step.name, line: w?.line ?? step.line)
                    }
                }
            }
        }
        .id(tick)
        .navigationTitle(step.name)
        .navigationBarTitleDisplayMode(.inline)
    }

    @MainActor @ViewBuilder private func part(_ id: String, name: String, line: String) -> some View {
        Section {
            Toggle(name, isOn: FeatureSwitch.binding(id, push: push) { tick += 1 })
        } footer: {
            Text(line)
        }
        if Features.isOn(id) && FeatureExtras.ids.contains(id) {
            FeatureExtras(id: id) // Parity/FeatureExtras.swift
        }
    }
}

/// The words of a feature's page (the same as Android's).
enum FeaturePageText {
    static let turnOn = "Turn it on to see its settings."
    static let nothingToSet = "Nothing to set here: it works by itself while it’s on."
}
