// SPDX-License-Identifier: GPL-3.0-or-later
import Combine
import SwiftUI
import UIKit
import WidgetKit

/// What goes on around the screens (OrbitApp puts it on RootView): received files are fetched, the paired PCs are
/// shared with the widgets and the share extension, and a quick action from the app icon is done.
struct AppExtras: ViewModifier {
    @EnvironmentObject var store: Store
    @Environment(AppRouter.self) private var router
    @ObservedObject private var quick = QuickActionRouter.shared

    @Environment(\.scenePhase) private var phase
    @State private var shortcuts = ForegroundShortcuts()

    func body(content: Content) -> some View {
        let choice = router.canPresentShortcut ? shortcuts.confirmation : nil
        let obstructed = !router.canPresentShortcut && (shortcuts.confirmation != nil || shortcuts.picture != nil)
        return content
            .onAppear {
                TransferCenter.shared.attach(store)
                TransferCenter.shared.offer(store.inbox.files)
            }
            .onChange(of: store.inbox.files) { _, files in TransferCenter.shared.offer(files) }
            .onAppear { WidgetBridge.update(store) }
            .onChange(of: store.agents) { _, _ in WidgetBridge.update(store) }
            .onChange(of: store.devices) { _, _ in WidgetBridge.update(store) }
            .onChange(of: store.refreshing) { if !store.refreshing { WidgetBridge.update(store) } }
            .onChange(of: store.scenes) { _, _ in WidgetBridge.update(store) }
            .onReceive(store.home.$links.dropFirst().receive(on: RunLoop.main)) { _ in WidgetBridge.update(store) }
            .onReceive(store.home.$enabled.dropFirst().receive(on: RunLoop.main)) { _ in WidgetBridge.update(store) }
            .onChange(of: store.orbitOff) {
                if store.orbitOff { shortcuts.stop() }
                WidgetBridge.update(store)
            }
            .onChange(of: quick.pending, initial: true) { consume() }
            .onChange(of: phase) {
                if phase == .background { shortcuts.stop() }
                else { consume() }
            }
            .task(id: obstructed) {
                guard obstructed else { return }
                do { try await Task.sleep(for: .seconds(5)) } catch { return }
                guard !Task.isCancelled, !router.canPresentShortcut else { return }
                shortcuts.stop()
                store.toast = "Close the open sheet and try the shortcut again"
            }
            .confirmationDialog(choice?.question ?? "", isPresented: Binding(
                get: { choice != nil }, set: { if !$0 { shortcuts.confirmation = nil } }
            ), titleVisibility: .visible, presenting: choice) { choice in
                Button(choice.label, role: .destructive) { shortcuts.start(choice.run) }
            }
            .sheet(item: Binding(get: { router.canPresentShortcut ? shortcuts.picture : nil },
                                 set: { shortcuts.picture = $0 })) { image in
                NavigationStack {
                    Image(uiImage: image.value).resizable().scaledToFit()
                        .accessibilityLabel("PC screenshot")
                        .toolbar {
                            Button("Done") { shortcuts.picture = nil }
                            ShareLink(item: Image(uiImage: image.value), preview: SharePreview("Screenshot", image: Image(uiImage: image.value)))
                        }
                }
            }
    }

    private func consume() {
        guard phase == .active, let type = quick.pending else { return }
        quick.pending = nil
        guard !store.orbitOff else { return }
        guard let request = QuickMenu.Request(type, pins: QuickPin.load(OrbitOff.store) ?? [], protected: ActionAuthentication.selection) else {
            store.toast = "Shortcut unavailable"
            return
        }
        guard !shortcuts.busy else { store.toast = "A shortcut is already running"; return }
        switch request {
        case .notes: if Features.isOn("notes") { router.showNotes() }
        case .send: if Features.isOn("files"), !store.agents.isEmpty { router.sheet = .send(to: nil) }
        case .run, .scene, .screenshot:
            router.prepareShortcut()
            shortcuts.start { await shortcuts.perform(request, store: store) }
        }
    }
}

@MainActor @Observable
private final class ForegroundShortcuts {
    var confirmation: ShortcutConfirmation?
    var picture: ShortcutPicture?
    private var task: Task<Void, Never>?
    var busy: Bool { task != nil || confirmation != nil || picture != nil }

    func start(_ work: @escaping @MainActor () async -> Void) {
        guard task == nil else { return }
        task = Task {
            defer { task = nil }
            if !Task.isCancelled { await work() }
        }
    }

    func stop() {
        task?.cancel()
        confirmation = nil
        picture = nil
    }

    func perform(_ request: QuickMenu.Request, store: Store) async {
        switch request {
        case .notes, .send: break
        case .scene(let id):
            if !store.checked { await store.refresh(now: true) }
            if let s = store.scenes.first(where: { $0.scene.id == id }) {
                await run(.scene(pc: s.agentId, id: id), store: store)
            } else { store.toast = "Scene unavailable" }
        case .run(let target): await run(target, store: store)
        case .screenshot(let id):
            guard let pc = store.agent(id), Features.isOn("screen") else { return }
            do {
                let data = try await ActionAuthentication.gate.screenshot(on: store.client(pc))
                try Task.checkCancellation()
                guard let image = UIImage(data: data) else { store.toast = "Couldn’t read the screenshot"; return }
                picture = ShortcutPicture(value: image)
            } catch {
                if (error as? APIError)?.status == 404 { store.toast = "Update Orbithread on the PC to take screenshots" }
                else { store.show(error, from: pc) }
            }
        }
    }

    private func run(_ target: QuickPin.Target, store: Store) async {
        guard !Task.isCancelled, !OrbitOff.isOff else { return }
        switch target {
        case .clipboard(let id):
            guard let pc = store.agent(id), Features.isOn("files") else { store.toast = "Send unavailable"; return }
            guard let text = UIPasteboard.general.string, !text.isEmpty else {
                store.toast = "Copy text and allow pasting to send it"
                return
            }
            _ = await store.send(text, to: pc.id, clipboard: true)
        case .scene(let pc, let id):
            if !store.checked { await store.refresh(now: true) }
            guard !Task.isCancelled, let s = store.scenes.first(where: { $0.agentId == pc && $0.scene.id == id }) else {
                store.toast = "Scene unavailable"
                return
            }
            if s.scene.isDestructive {
                confirmation = ShortcutConfirmation(label: "Run \(s.scene.name)", question: "Run \(s.scene.name)? This scene includes a power action.") {
                    await store.runScene(s)
                }
            } else { await store.runScene(s) }
        case .action(let id, let action):
            if !store.checked { await store.refresh(now: true) }
            guard !Task.isCancelled, let d = store.devices.first(where: { $0.id == id }), QuickMenu.enabled(action),
                  (store.isPaired(d) ? QuickMenu.options(d) : store.actions(for: d)).contains(action) else {
                store.toast = "Action unavailable. Check your devices."
                return
            }
            if ActionGate.needsConfirmation(action) {
                let label = Actions.label(action, custom: d.customActions)
                confirmation = ShortcutConfirmation(label: label, question: "\(label) on \(d.name)?") { await store.run(action, on: d) }
            } else { await store.run(action, on: d) }
        case .command(let id, let command):
            guard let pc = store.agent(id), Features.isOn("commands") else { store.toast = "Command unavailable"; return }
            let client = store.client(pc)
            do {
                guard let c = try await client.commands().commands?.first(where: { $0.id == command }), !Task.isCancelled else {
                    store.toast = "Command unavailable"
                    return
                }
                let choice = ShortcutConfirmation(label: "Run \(c.title)", question: "Run \(c.title) on \(pc.name)?") {
                    do {
                        _ = try await ActionAuthentication.gate.startCommand(command, on: client)
                        store.toast = "Started \(c.title)"
                    } catch { store.toast = RunCommands.explain(error, pc: pc.name) }
                }
                if c.oneTap == true { await choice.run() } else { confirmation = choice }
            } catch { store.toast = RunCommands.explain(error, pc: pc.name) }
        }
    }
}

private struct ShortcutConfirmation {
    let label: String
    let question: String
    let run: @MainActor () async -> Void
}

private struct ShortcutPicture: Identifiable {
    let id = UUID()
    let value: UIImage
}

/// Shares what the widgets, App Intents and the share extension need through the app group, keeps the token copies
/// in step with the pairings, and sets the quick actions.
@MainActor
enum WidgetBridge {
    private static var last: SharedSnapshot?
    private static var lastItems: [QuickMenu.Item]?
    private static var reloadedAt = Date.distantPast

    static func update(_ store: Store) {
        if lastItems == nil {
            Features.changed.append { [weak store] _ in
                Task { @MainActor in
                    guard let store else { return }
                    update(store)
                    WidgetCenter.shared.reloadAllTimelines()
                    ControlCenter.shared.reloadAllControls()
                }
            }
        }
        let scenes = store.scenes.map {
            SharedScene(id: $0.scene.id, name: $0.scene.name, agentId: $0.agentId, destructive: $0.scene.isDestructive)
        }
        let snap = SharedSnapshot(phoneId: store.phoneId, agents: store.agents, devices: store.devices, scenes: scenes, at: Date(),
                                  lan: store.home.enabled ? store.home.links : nil, seenAt: store.seenAt)
        let pins = QuickPin.load(OrbitOff.store)
        let items = store.orbitOff ? [] : pins.map(QuickMenu.items(pins:)) ?? QuickMenu.items(agents: store.agents, scenes: scenes).filter {
            ($0.kind != .notes || Features.isOn("notes")) && ($0.kind != .send || Features.isOn("files"))
        }
        if items != lastItems {
            lastItems = items
            UIApplication.shared.shortcutItems = QuickActionRouter.shortcutItems(items)
        }
        guard AppGroup.defaults != nil else { return }
        syncTokens(store.agents)
        // The widgets redraw when what they show changed, and at most once a minute for battery levels.
        var same = last
        same?.at = snap.at
        let listChanged = last.map { $0.agents != snap.agents || $0.scenes != snap.scenes || $0.devices.map(\.id) != snap.devices.map(\.id) } ?? true
        guard same != snap else { return }
        AppGroup.save(snap)
        let song = { (s: SharedSnapshot?) in
            s.flatMap { WidgetCards.player($0.devices, paired: Set($0.agents.map(\.id))) }.map { [$0.id, "\($0.media?.isPlaying ?? false)", $0.media?.line ?? ""] }
        }
        let songChanged = song(last) != song(snap)
        last = snap
        if listChanged || Date().timeIntervalSince(reloadedAt) > 60 {
            reloadedAt = Date()
            WidgetCenter.shared.reloadAllTimelines()
            ControlCenter.shared.reloadAllControls()
        } else if songChanged {
            WidgetCenter.shared.reloadTimelines(ofKind: "now.playing")
        }
    }

    /// The extensions' copy of each paired PC's token, and none for a PC no longer paired.
    private static func syncTokens(_ agents: [PairedAgent]) {
        for a in agents {
            guard let t = TokenStore.get(a.id), SharedTokens.get(a.id) != t else { continue }
            SharedTokens.set(t, for: a.id)
        }
        let ids = Set(agents.map(\.id))
        for id in SharedTokens.accounts() where !ids.contains(id) { SharedTokens.delete(id) }
    }
}
