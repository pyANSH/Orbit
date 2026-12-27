// SPDX-License-Identifier: GPL-3.0-or-later
import Combine
import SwiftUI
import UIKit
import WidgetKit

/// What sits around Home for files, widgets and quick actions (OrbitApp puts it on HomeView): the received-files
/// bar, the bridge that shares the paired PCs with the widgets and the share extension, and the quick actions.
struct AppExtras: ViewModifier {
    @EnvironmentObject var store: Store
    @ObservedObject private var camera = CameraCenter.shared
    @ObservedObject private var router = QuickActionRouter.shared
    @State private var sheet: ExtraSheet?

    func body(content: Content) -> some View {
        content
            .safeAreaInset(edge: .bottom, spacing: 0) { IncomingFilesBar() }
            .sheet(item: $sheet) { s in
                switch s {
                case .notes:
                    NavigationStack {
                        NotesView()
                            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { sheet = nil } } }
                    }
                case .send:
                    SendView()
                }
            }
            // A PC's camera viewer asks for this iPhone's camera (Parity/CameraCenter.swift).
            .fullScreenCover(isPresented: Binding(get: { camera.shown }, set: { if !$0 { camera.ask = nil; camera.error = nil } })) {
                CameraLinkView()
            }
            .onAppear { WidgetBridge.update(store) }
            .onChange(of: store.agents) { _, _ in WidgetBridge.update(store) }
            .onChange(of: store.devices) { _, _ in WidgetBridge.update(store) }
            .onChange(of: store.scenes) { _, _ in WidgetBridge.update(store) }
            .onReceive(store.home.$links.dropFirst().receive(on: RunLoop.main)) { _ in WidgetBridge.update(store) }
            .onReceive(store.home.$enabled.dropFirst().receive(on: RunLoop.main)) { _ in WidgetBridge.update(store) }
            .onChange(of: router.pending, initial: true) { _, p in
                guard let p else { return }
                router.pending = nil
                perform(p)
            }
    }

    private func perform(_ type: String) {
        let parts = type.split(separator: ":", maxSplits: 1).map(String.init)
        switch (parts.first, parts.count > 1 ? parts[1] : nil) {
        case ("notes"?, _):
            sheet = .notes
        case ("send"?, _):
            if !store.agents.isEmpty { sheet = .send }
        case ("lock"?, let id?):
            guard let d = store.devices.first(where: { $0.id == id }) ?? store.agent(id).map({ Device(id: $0.id, name: $0.name, agent: true) }) else {
                store.toast = "Pair a PC first"
                return
            }
            Task { await store.run("lock", on: d) }
        case ("scene"?, let id?):
            Task {
                // Just opened: the PC says first what the scene does now, or that it is gone.
                if !store.checked { await store.refresh(now: true) }
                guard let s = store.scenes.first(where: { $0.id == id }) else {
                    store.toast = "That scene isn't there any more"
                    return
                }
                // Scenes that power a PC off aren't quick actions; one that became one since asks in the app instead.
                if s.scene.isDestructive { store.toast = "Run \(s.scene.name) from Home: it asks first" } else { await store.runScene(s) }
            }
        default:
            break
        }
    }
}

enum ExtraSheet: String, Identifiable {
    case notes, send
    var id: String { rawValue }
}

/// Shares what the widgets, App Intents and the share extension need through the app group, keeps the token copies
/// in step with the pairings, and sets the quick actions.
@MainActor
enum WidgetBridge {
    private static var last: SharedSnapshot?
    private static var lastItems: [QuickMenu.Item] = []
    private static var reloadedAt = Date.distantPast

    static func update(_ store: Store) {
        let scenes = store.scenes.map {
            SharedScene(id: $0.scene.id, name: $0.scene.name, agentId: $0.agentId, destructive: $0.scene.isDestructive)
        }
        let snap = SharedSnapshot(phoneId: store.phoneId, agents: store.agents, devices: store.devices, scenes: scenes, at: Date(),
                                  lan: store.home.enabled ? store.home.links : nil)
        let items = QuickMenu.items(agents: store.agents, scenes: scenes)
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
        last = snap
        if listChanged || Date().timeIntervalSince(reloadedAt) > 60 {
            reloadedAt = Date()
            WidgetCenter.shared.reloadAllTimelines()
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
