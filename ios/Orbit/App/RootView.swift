// SPDX-License-Identifier: GPL-3.0-or-later
import Combine
import SwiftUI

/// What Orbithread opens on: the tabs, or, before the first PC is paired and while Orbithread is off, a page that
/// says so. App-wide sheets and what a notification opens are here, so they work from every screen.
struct RootView: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @ObservedObject private var push = PushCenter.shared
    /// The app-wide sheet or cover on screen, or still closing.
    @State private var shown: AppRouter.Sheet?

    var body: some View {
        Group {
            if store.orbitOff {
                NavigationStack { OrbitOffView().toolbar { settingsButton } }
            } else if store.agents.isEmpty {
                NavigationStack { WelcomeView { router.sheet = .pair }.toolbar { settingsButton } }
            } else {
                MainTabs()
            }
        }
        .modifier(PCControlsPresenter())
        .sheet(item: Binding(get: { router.presentedSheet }, set: { if $0 == nil { router.closed(shown) } }),
               onDismiss: { router.sheetOnScreen = false }) { sheet in
            content(sheet).orbitControls().onAppear {
                shown = sheet
                router.sheetOnScreen = true
            }
        }
        .fullScreenCover(item: Binding(get: { router.presentedCover }, set: { if $0 == nil { router.closed(shown) } }),
                         onDismiss: { router.coverOnScreen = false }) { cover in
            content(cover).orbitControls().onAppear {
                shown = cover
                router.coverOnScreen = true
            }
        }
        .fullScreenCover(isPresented: Binding(get: { !store.welcomeDone }, set: { if !$0 { store.welcomeDone = true } })) {
            PermissionsView(firstRun: true)
        }
        .modifier(MeetingLifecycle()) // outside the sheets, which use its recorder
        .background { OverlayWindow() }
        .task(id: push.opened) { await showOpened() }
        .onChange(of: Reachable(store)) { _, now in
            // Its page closes by itself: say why, unless the person is somewhere else (removing it in Settings).
            if let open = router.openDevice, !now.devices.contains(open) {
                store.toast = "That device isn’t on your list any more"
            }
            router.close(notes: now.notes, meetings: now.meetings, agents: now.agents, devices: now.devices)
        }
        // No tabs, no page under them: its controls must not come up over what is shown instead.
        .onChange(of: store.orbitOff || store.agents.isEmpty) { _, noTabs in
            if noTabs {
                router.devicesPath = []
                if router.sheet == .recordMeeting { router.sheet = nil }
            }
        }
        .orbitControls()
    }

    @ViewBuilder private func content(_ sheet: AppRouter.Sheet) -> some View {
        switch sheet {
        case .settings(let feature): SettingsView(startFeature: feature)
        case .pair: PairView()
        case .send(let to): SendView(to: to)
        case .player: PlayerSheet()
        case .recordMeeting: MeetingRecordView()
        case .arrangeDevices: ArrangeDevicesView()
        case .screen(let id):
            if let d = store.devices.first(where: { $0.id == id }) { ScreenAccess(device: d) }
        case .confirmPair(let link): ConfirmPairView(link: link)
        }
    }

    private var settingsButton: some ToolbarContent {
        ToolbarItem(placement: .topBarLeading) {
            Button("Settings", systemImage: "gearshape") { router.sheet = .settings(feature: nil) }
        }
    }

    /// A notification or a call was opened: its question, over whatever was on the screen. It may have to be read from
    /// the PC first.
    private func showOpened() async {
        guard let key = push.opened else { return }
        guard Features.isOn("agents"), !store.orbitOff else {
            push.opened = nil
            return
        }
        if !store.agentItems.contains(where: { $0.id == key }) {
            router.showInbox() // it shows what is known meanwhile, and which PC doesn't answer
            await store.loadAgentMessages()
        }
        guard !Task.isCancelled, push.opened == key else { return }
        if store.agentItems.contains(where: { $0.id == key }) {
            router.showAgentMessage(key)
        } else {
            store.toast = "That question isn’t there any more, or its PC doesn’t answer"
        }
        push.opened = nil
    }
}

/// What the open pages depend on: a feature turned off, or a device removed, closes its pages.
private struct Reachable: Equatable {
    let notes, meetings, agents: Bool
    let devices: Set<String>

    @MainActor init(_ store: Store) {
        notes = Features.isOn("notes")
        meetings = Features.isOn("meetings")
        agents = Features.isOn("agents")
        devices = Set(store.devices.map(\.id))
    }
}

/// The four tabs, with the player above the bar while a paired PC has something to play.
struct MainTabs: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    /// Shared by Notes and Search.
    @State private var notes = NotesModel()
    /// Rows of files in the Inbox that wait for the user. Counted apart, because a transfer's progress changes often.
    @State private var filesWaiting = 0

    var body: some View {
        @Bindable var router = router
        TabView(selection: $router.tab) {
            Tab("Devices", systemImage: "desktopcomputer", value: AppRouter.Tab.devices) { DevicesTab() }
            Tab("Inbox", systemImage: "tray", value: AppRouter.Tab.inbox) { InboxTab() }
                .badge(InboxTab.unread(store, files: filesWaiting))
            if Features.isOn("notes") {
                Tab("Notes", systemImage: "note.text", value: AppRouter.Tab.notes) { NotesTab() }
            }
            Tab(value: AppRouter.Tab.search, role: .search) { SearchTab() }
        }
        .tabViewSearchActivation(.searchTabSelection)
        .tabBarMinimizeBehavior(.onScrollDown)
        .tabViewBottomAccessory(isEnabled: store.player != nil && !router.showsDevicePage) {
            if let d = store.player { MiniPlayer(device: d) { router.sheet = .player }
                // The bar keeps its height, as the tab bar does: larger text would be cut off.
                .dynamicTypeSize(...DynamicTypeSize.xLarge) }
        }
        .environment(notes)
        .modifier(NotesSyncModifier(model: notes))
        .onChange(of: store.agents, initial: true) { notes.attach(store) }
        .onReceive(TransferCenter.shared.$jobs.map { _ in }.receive(on: RunLoop.main)) {
            let n = Arriving.rows(TransferCenter.shared.arriving, saved: []).filter(\.needsUser).count
            if n != filesWaiting { filesWaiting = n }
        }
        .onChange(of: router.devicesPath.last) { _, p in if let p { store.recents.add(.device(p.id)) } }
        .onChange(of: router.notesPath.last) { _, p in opened(p) }
        .onChange(of: router.searchPath.last) { _, p in opened(p) }
    }
}

private extension MainTabs {
    func opened(_ page: AppRouter.NotesRoute?) {
        switch page {
        case .note(let path): store.recents.add(.note(path))
        case .meeting(let id): store.recents.add(.meeting(id))
        case .folder, .search, .meetings, .collections, .collection, nil: break
        }
    }
}

extension Store {
    /// The paired PC the player shows: one that plays, else one that has something paused.
    var player: Device? {
        guard Features.isOn("media") else { return nil }
        let mine = devices.filter { isPaired($0) && $0.isOnline && $0.media != nil }
        return mine.first { $0.media?.isPlaying ?? false } ?? mine.first
    }
}
