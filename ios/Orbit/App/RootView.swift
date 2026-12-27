// SPDX-License-Identifier: GPL-3.0-or-later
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
            content(sheet).onAppear {
                shown = sheet
                router.sheetOnScreen = true
            }
        }
        .fullScreenCover(item: Binding(get: { router.presentedCover }, set: { if $0 == nil { router.closed(shown) } }),
                         onDismiss: { router.coverOnScreen = false }) { cover in
            content(cover).onAppear {
                shown = cover
                router.coverOnScreen = true
            }
        }
        .fullScreenCover(isPresented: Binding(get: { !store.welcomeDone }, set: { if !$0 { store.welcomeDone = true } })) {
            PermissionsView(firstRun: true)
        }
        .background { OverlayWindow() }
        .task(id: push.opened) { await showOpened() }
        .onChange(of: store.devices.map(\.id)) { _, ids in
            // Its page closes by itself: say why, unless the person is somewhere else (removing it in Settings).
            if let open = router.openDevice, !ids.contains(open) {
                store.toast = "That device isn’t on your list any more"
            }
            router.close(notes: Features.isOn("notes"), devices: Set(ids))
        }
        // No tabs, no page under them: its controls must not come up over what is shown instead.
        .onChange(of: store.orbitOff || store.agents.isEmpty) { _, noTabs in
            if noTabs { router.devicesPath = [] }
        }
        // The one coloured control of a screen is black on light and white on dark, like Orbithread everywhere.
        .tint(Tokens.accent)
    }

    @ViewBuilder private func content(_ sheet: AppRouter.Sheet) -> some View {
        switch sheet {
        case .settings(let feature): SettingsView(startFeature: feature)
        case .pair: PairView()
        case .send(let to): SendView(to: to)
        case .player: PlayerSheet()
        case .arrangeDevices: ArrangeDevicesView()
        case .screen(let id):
            if let d = store.devices.first(where: { $0.id == id }) { PCScreenView(device: d) }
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

/// The four tabs, with the player above the bar while a paired PC has something to play.
struct MainTabs: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router

    var body: some View {
        @Bindable var router = router
        TabView(selection: $router.tab) {
            Tab("Devices", systemImage: "desktopcomputer", value: AppRouter.Tab.devices) { DevicesTab() }
            Tab("Inbox", systemImage: "tray", value: AppRouter.Tab.inbox) { InboxTab() }
                .badge(InboxTab.unread(store))
            if Features.isOn("notes") {
                Tab("Notes", systemImage: "note.text", value: AppRouter.Tab.notes) { NotesTab() }
            }
            Tab(value: AppRouter.Tab.search, role: .search) { SearchTab() }
        }
        .searchable(text: $router.query, prompt: SearchTab.prompt)
        .tabViewSearchActivation(.searchTabSelection)
        .tabBarMinimizeBehavior(.onScrollDown)
        .tabViewBottomAccessory(isEnabled: store.player != nil && !router.showsDevicePage) {
            if let d = store.player { MiniPlayer(device: d) { router.sheet = .player } }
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
