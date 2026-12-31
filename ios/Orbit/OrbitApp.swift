// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

@main
struct OrbitApp: App {
    @UIApplicationDelegateAdaptor(OrbitAppDelegate.self) private var appDelegate
    @StateObject private var store = Store()
    @State private var router = AppRouter()
    @State private var arrangement = ArrangementStore()
    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .modifier(AppExtras())
                .modifier(LiveConnections(home: store.home, active: phase == .active && !store.orbitOff))
                .environmentObject(store)
                .environment(router)
                .environment(arrangement)
                // The iPhone Camera scans the PC's QR code and opens orbit://pair here. Never pairs silently:
                // the confirmation sheet shows the PC's name and address first (docs/PROTOCOL.md 19.2).
                .onOpenURL { url in
                    switch PairLink.parse(url) {
                    case .success(let link):
                        router.sheet = .confirmPair(link)
                    case .failure(let p):
                        if url.scheme?.lowercased() == "orbit" { store.toast = PairLink.explain(p) }
                    }
                }
                .task(id: TaskKey(phase: phase, off: store.orbitOff)) {
                    // Poll independently of device refreshes and calendar sync.
                    guard phase == .active, !store.orbitOff else { return }
                    while !Task.isCancelled {
                        try? await Task.sleep(for: ForegroundSchedule.inboxInterval)
                        if !Task.isCancelled { store.refreshInbox() }
                    }
                }
                .task(id: TaskKey(phase: phase, off: store.orbitOff)) {
                    // Phone sync keeps its cadence even when all PCs send live updates.
                    // Turn Orbit off: the loop doesn't run; turning on starts it again (the task's id changes).
                    guard phase == .active, !store.orbitOff else { return }
                    PushCenter.shared.store = store
                    DeviceLooks.shared.sweep(listed: store.looksKept)
                    ScreenPictures.shared.sweep(paired: Set(store.agents.map(\.id)))
                    _ = PhoneSyncCenter.shared // before the first refresh: it notes when Screenshots is switched
                    PushNotification.clearRingRepeats() // Orbit is open: it rings itself from here (RingView)
                    // iPhone push, when turned on (Push/PushCenter.swift): beside the refresh, a slow relay holds up nothing.
                    Task { await PushCenter.shared.sync(force: false) }
                    let clock = ContinuousClock()
                    var schedule = ForegroundSchedule()
                    var opened = true
                    while !Task.isCancelled {
                        let start = clock.now
                        if schedule.refreshDue(at: start, refreshSeconds: store.live.refreshSeconds) {
                            await store.refresh(now: opened)
                            opened = false
                        }
                        guard !Task.isCancelled else { return }
                        await PhoneSyncCenter.shared.tick(store) // clipboard, calendar, screenshots, battery alerts
                        try? await clock.sleep(until: start + .seconds(10))
                    }
                }
        }
    }
}

/// The refresh loop's identity: it restarts when the app comes to the front or Orbit is turned on.
private struct TaskKey: Equatable {
    let phase: ScenePhase
    let off: Bool
}
