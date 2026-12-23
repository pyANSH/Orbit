// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Home (docs/REDESIGN.md 4.2), what Orbit opens on: one scrolling page of sections in the order, styles and look
/// chosen in Customise Home (HomeLayout, stored as `home_layout`). A call, the pairing card, what your devices sent
/// and a connection problem always come right under the greeting. The player is pinned at the bottom while a paired
/// PC plays something. Pull down to refresh.
@MainActor
struct HomeView: View {
    @EnvironmentObject var store: Store
    @ObservedObject private var push = PushCenter.shared
    @State private var showPair = false
    @State private var showSettings = false
    @State private var showSend = false
    @State private var showCustomise = false
    @State private var confirmScene: SceneItem?
    @State private var confirmAction: DeviceAction?
    @State private var path = NavigationPath()
    @AppStorage(HomeLayout.key) private var layoutJSON = ""
    /// Meetings seen by the Meetings screen (Home doesn't ask a PC for the vault).
    @AppStorage(Meetings.seenKey) private var meetingsSeen = 0
    /// Set up Orbit (SetupBar): done for good, put off with Later, the decisions, and where it is (nil: the first
    /// feature not decided yet). Reopened from the count, it shows even after Done.
    @AppStorage(SetupTour.doneKey) private var setupDone = false
    @AppStorage(SetupTour.laterKey) private var setupLater = false
    @AppStorage(SetupTour.decidedKey) private var setupDecided = ""
    @State private var setupReopened = false
    @State private var setupIndex: Int?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    /// The opening motion plays once per app start, not on every return to Home.
    private static var settled = false
    @State private var askOff = false

    var body: some View {
        let layout = HomePrefs.read(layoutJSON)
        NavigationStack(path: $path) {
            // Turn Orbit off: Home says so, with Turn on; Settings stays one tap away in the bar.
            Group { if store.orbitOff { OrbitOffView() } else { page(layout) } }
                .navigationTitle("Home")
                .navigationBarTitleDisplayMode(.inline)
                .navigationDestination(for: DeviceRoute.self) { DevicePage(id: $0.id) }
                .navigationDestination(for: HomeRoute.self) { route in
                    switch route {
                    case .agents: AgentInboxView()
                    case .agent(let item): AgentMessageView(item: item)
                    case .notes: NotesView()
                    // Meetings (MEET): with its switch or Notes' off there is no screen; a route into it goes back Home.
                    case .meetings:
                        if Meetings.canOpen(meetingsOn: Features.isOn("meetings"), notesOn: Features.isOn("notes")) {
                            MeetingsView()
                        } else {
                            Color.clear.onAppear { path = NavigationPath() }
                        }
                    }
                }
                .toolbar { bar }
                .sheet(isPresented: $showPair) { PairView() }
                .sheet(isPresented: $showSettings) { SettingsView() }
                .sheet(isPresented: $showSend) { SendView() }
                .sheet(isPresented: $showCustomise) { HomeCustomise() }
                .sheet(item: Binding(get: { store.pendingLink.map(LinkBox.init) },
                                     set: { if $0 == nil { store.pendingLink = nil } })) { box in
                    ConfirmPairView(link: box.link)
                }
                .fullScreenCover(isPresented: Binding(get: { !store.welcomeDone }, set: { if !$0 { store.welcomeDone = true } })) {
                    PermissionsView(firstRun: true)
                }
                .fullScreenCover(isPresented: Binding(get: { store.inbox.ringingFrom != nil }, set: { if !$0 { store.stopRinging() } })) {
                    RingView()
                }
                .modifier(AgentRingCover(store: store))
                .task(id: push.opened) { await showOpened() }
                .confirmationDialog(OrbitOffText.ask, isPresented: $askOff, titleVisibility: .visible) {
                    Button(OrbitOffText.turnOff, role: .destructive) { Task { await store.turnOrbitOff() } }
                } message: {
                    Text(OrbitOffText.askLine)
                }
                .confirmationDialog(confirmScene.map { "Run \($0.scene.name)?" } ?? "",
                                    isPresented: Binding(get: { confirmScene != nil }, set: { if !$0 { confirmScene = nil } }),
                                    titleVisibility: .visible) {
                    if let s = confirmScene {
                        Button("Run \(s.scene.name)", role: .destructive) { Task { await store.runScene(s) } }
                    }
                } message: {
                    Text("It shuts down, restarts or signs out a PC.")
                }
                .confirmationDialog(confirmAction.map { "\(Actions.label($0.action, custom: $0.device.customActions)) \($0.device.name)?" } ?? "",
                                    isPresented: Binding(get: { confirmAction != nil }, set: { if !$0 { confirmAction = nil } }),
                                    titleVisibility: .visible) {
                    if let c = confirmAction {
                        Button(Actions.label(c.action, custom: c.device.customActions), role: .destructive) {
                            Task { await store.run(c.action, on: c.device) }
                        }
                    }
                }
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
        showPair = false
        showSettings = false
        showSend = false
        showCustomise = false
        if !store.agentItems.contains(where: { $0.id == key }) {
            path = NavigationPath([HomeRoute.agents]) // it shows what is known meanwhile, and which PC doesn't answer
            await store.loadAgentMessages()
        }
        guard !Task.isCancelled, push.opened == key else { return }
        if let item = store.agentItems.first(where: { $0.id == key }) {
            path = NavigationPath([HomeRoute.agents, HomeRoute.agent(item)])
        } else {
            store.toast = "That question isn’t there any more, or its PC doesn’t answer"
        }
        push.opened = nil
    }

    // MARK: the bar

    /// Icons only: Settings and Customise Home on the left; agents (a dot while something is unread), Notes, Send
    /// and Pair on the right.
    @ToolbarContentBuilder private var bar: some ToolbarContent {
        ToolbarItemGroup(placement: .topBarLeading) {
            Button { showSettings = true } label: { Image(systemName: "gearshape") }
                .accessibilityLabel("Settings")
            Button { showCustomise = true } label: { Image(systemName: "square.grid.2x2") }
                .accessibilityLabel("Customise Home")
            // Turn Orbit off: always on Home, one tap and a question away.
            if !store.orbitOff {
                Button { askOff = true } label: { Image(systemName: "power") }
                    .accessibilityLabel("Turn Orbithread off")
            }
        }
        // The greeting is Home's title; the bar says nothing (the back button of a device page still says "Home").
        ToolbarItem(placement: .principal) { Text("").accessibilityHidden(true) }
        ToolbarItemGroup(placement: .topBarTrailing) {
            if !store.agents.isEmpty && !store.orbitOff {
                let unread = unreadCount
                if Features.isOn("agents") {
                Button { path.append(HomeRoute.agents) } label: {
                    Image(systemName: "sparkles")
                        .overlay(alignment: .topTrailing) {
                            if unread > 0 {
                                Circle().fill(HomePrefs.read(layoutJSON).accent.color).frame(width: 8, height: 8).offset(x: 4, y: -2)
                            }
                        }
                }
                .accessibilityLabel(unread == 0 ? "Agent messages" : unread == 1 ? "Agent messages, 1 unread" : "Agent messages, \(unread) unread")
                }
                // Features: Orbit Notes and Files and sending turned off take their buttons away.
                if Features.isOn("notes") {
                    Button { path.append(HomeRoute.notes) } label: { Image(systemName: "note.text") }
                        .accessibilityLabel("Notes")
                }
                if meetingsOffered {
                    Button { path.append(HomeRoute.meetings) } label: { Image(systemName: "person.2") }
                        .accessibilityLabel("Meetings")
                }
                if Features.isOn("files") {
                    Button { showSend = true } label: { Image(systemName: "paperplane") }
                        .accessibilityLabel("Send to your PCs")
                }
            }
            Button { showPair = true } label: { Image(systemName: "plus") }
                .accessibilityLabel("Pair a PC")
        }
    }

    private var unreadCount: Int { store.agentItems.filter(AgentsPanel.unread).count }

    /// Meetings (MEET): its switch and Notes' on, and a meeting seen before or a paired PC that records them.
    private var meetingsOffered: Bool {
        Meetings.offered(meetingsOn: Features.isOn("meetings"), notesOn: Features.isOn("notes"),
                         hasMeetings: meetingsSeen > 0, pcRecords: Meetings.records(store.devices))
    }

    // MARK: the page

    private func page(_ layout: HomeLayout) -> some View {
        let skin = HomeSkin(layout.look)
        let play = !Self.settled && !reduceMotion
        let noPCs = store.agents.isEmpty
        let loading = !noPCs && store.devices.isEmpty && store.refreshing
        // Until a PC was asked, the list from last time says nothing about now.
        let checking = !store.checked && store.refreshing
        let hero = HomeGlance.hero(store.devices)
        let questions = store.agentItems.filter { $0.msg.isOpen }
        let attention = HomeGlance.attention(store.devices, questions: questions.count)
        let shown = shownBlocks(layout, noPCs: noPCs, loading: loading, hero: hero, attention: attention)
        let rows = HomeLayout.rows(shown, board: skin.board)
        let player = store.devices.first { store.isPaired($0) && ($0.media?.isPlaying ?? false) }
            ?? store.devices.first { store.isPaired($0) && $0.media != nil }
        return ScrollViewReader { proxy in
            let cb = callbacks(proxy)
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    HomeHeader(style: layout.style(.header),
                               greeting: HomeGlance.greeting(hour: Calendar.current.component(.hour, from: Date())),
                               status: HomeGlance.status(checking ? [] : store.devices, noPCs: noPCs, loading: store.refreshing),
                               needs: attention.count, needsBelow: shown.first == .needs, play: play,
                               onStatus: statusTarget(shown, hero: hero, noPCs: noPCs, loading: loading).map { b -> () -> Void in { cb.scrollTo(b) } },
                               onNeeds: { cb.scrollTo(.needs) })
                    setup(noPCs: noPCs)
                    urgent(noPCs: noPCs)
                    ForEach(Array(rows.enumerated()), id: \.element) { i, row in
                        Group {
                            if row.count == 2 {
                                VStack(spacing: 8) {
                                    HStack(alignment: .top, spacing: 8) {
                                        ForEach(row, id: \.self) { halfTile($0, cb: cb) }
                                    }
                                    .fixedSize(horizontal: false, vertical: true)
                                    // Meetings sits with Notes: under the two tiles when Notes is one of them.
                                    if row.contains(.notes) && meetingsOffered { MeetingsPanel { cb.go(.meetings) } }
                                }
                                .padding(.horizontal, 16)
                            } else {
                                section(row[0], layout: layout, cb: cb, loading: loading, hero: hero,
                                        attention: attention, questions: questions, play: play)
                            }
                        }
                        .padding(.top, skin.gap)
                        .id("block-" + row[0].id)
                        .settleIn(play, 2 + i)
                    }
                }
                .padding(.bottom, 24)
            }
            .background(HomeInk.page)
            .refreshable { await store.refresh(force: true) }
            .safeAreaInset(edge: .bottom, spacing: 0) {
                VStack(spacing: 0) {
                    ToastView()
                    if let player {
                        MiniPlayer(device: player) { cb.open(player) }
                    }
                }
            }
            .task {
                try? await Task.sleep(nanoseconds: 1_500_000_000)
                await MainActor.run { Self.settled = true }
            }
        }
        .environment(\.homeSkin, skin)
        .environment(\.homeAccent, layout.accent.color)
    }

    /// The sections that are on and have something to show (or are loading), in the user's order.
    private func shownBlocks(_ layout: HomeLayout, noPCs: Bool, loading: Bool, hero: Device?,
                             attention: [HomeGlance.Attention]) -> [HomeBlock] {
        layout.blocks.filter { $0.on && $0.block != .header }.map(\.block).filter { b in
            switch b {
            case .header: return false
            case .needs: return !attention.isEmpty
            case .summary: return !noPCs
            case .pc: return hero != nil || loading
            // The PCs' scenes; the iPhone has no pinned actions of its own, so nothing to show without scenes.
            case .shortcuts: return !store.scenes.isEmpty
            case .devices: return loading || !noPCs || store.devices.contains { !($0.hidden ?? false) }
            // Hidden when there are none: the bar's icon is there already.
            case .agents: return !noPCs && !store.agentItems.isEmpty && Features.isOn("agents")
            case .notes: return !noPCs && Features.isOn("notes")
            }
        }
    }

    /// Where the status line leads: the main PC first, else the devices; nothing while pairing or loading.
    private func statusTarget(_ shown: [HomeBlock], hero: Device?, noPCs: Bool, loading: Bool) -> HomeBlock? {
        if noPCs || loading { return nil }
        if hero != nil && shown.contains(.pc) { return .pc }
        return shown.contains(.devices) ? .devices : nil
    }

    private func callbacks(_ proxy: ScrollViewProxy) -> HomeCallbacks {
        let reduce = reduceMotion
        return HomeCallbacks(
            open: { d in path.append(DeviceRoute(id: d.id)) },
            act: { d, a in
                if Actions.destructive.contains(a) {
                    confirmAction = DeviceAction(device: d, action: a)
                } else {
                    Task { await store.run(a, on: d) }
                }
            },
            go: { r in path.append(r) },
            scrollTo: { b in
                if reduce { proxy.scrollTo("block-" + b.id, anchor: .top) } else {
                    withAnimation { proxy.scrollTo("block-" + b.id, anchor: .top) }
                }
            },
            refresh: { Task { await store.refresh(force: true) } },
            pair: { showPair = true },
            runScene: { s in
                if s.scene.isDestructive { confirmScene = s } else { Task { await store.runScene(s) } }
            },
            actions: { d in store.actions(for: d) })
    }

    // MARK: under the greeting

    /// Set up Orbit right under the greeting once a PC is paired, else this iPhone's "N of M features on", which
    /// opens it again at the first feature not decided yet.
    @ViewBuilder private func setup(noPCs: Bool) -> some View {
        let steps = SetupFile.steps
        if !steps.isEmpty && !noPCs && !store.orbitOff {
            if SetupTour.shows(welcomeDone: store.welcomeDone, paired: !noPCs, orbitOff: store.orbitOff, done: setupDone,
                               later: setupLater, reopened: setupReopened) {
                let first = SetupTour.firstUndecided(steps, decided: SetupTour.decode(setupDecided)) ?? steps.count
                SetupBar(steps: steps,
                         index: Binding(get: { min(setupIndex ?? first, steps.count) }, set: { setupIndex = $0 }),
                         later: { setupLater = true; setupReopened = false; setupIndex = nil },
                         done: { setupDone = true; setupReopened = false; setupIndex = nil })
                    .padding(.horizontal, 16)
                    .padding(.top, 16)
                    .transition(.opacity)
            } else {
                SetupCountChip {
                    setupIndex = SetupTour.firstUndecided(steps, decided: SetupTour.decode(setupDecided)) ?? steps.count
                    setupLater = false
                    setupReopened = true
                }
                .padding(.horizontal, 16)
                .padding(.top, 12)
            }
        }
    }

    /// What can't wait: the pairing card without a PC, PCs that forgot this iPhone, a connection problem, what your
    /// devices sent.
    @ViewBuilder private func urgent(noPCs: Bool) -> some View {
        let problem: String? = !store.tailscaleUp && !store.home.enabled ? nil : store.lastError
        // Only when no way is left (the person turned Home network off, no Tailscale): never about Tailscale (HOMEFIRST).
        let homeOff = !noPCs && !store.tailscaleUp && !store.home.enabled
        if noPCs || homeOff || problem != nil || !store.needsPair.isEmpty || !store.inbox.received.isEmpty {
            VStack(alignment: .leading, spacing: 12) {
                if noPCs {
                    WelcomeView(showPair: $showPair).frame(maxWidth: .infinity).homePanel()
                }
                if homeOff {
                    VStack(alignment: .leading, spacing: 8) {
                        Label("Home network is off. Turn it on in Settings → Connections to reach your PCs on your Wi-Fi.", systemImage: "wifi.slash")
                            .font(.footnote)
                            .foregroundStyle(.orange)
                    }
                    .padding(16)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .homePanel()
                } else if let problem, !noPCs {
                    // "Not at home" is where the PC is, not an error (HOMEFIRST): a quiet line, no warning.
                    let away = problem.contains(Away.notHomeNote)
                    Label(problem, systemImage: away ? "house" : "exclamationmark.triangle")
                        .font(.footnote)
                        .foregroundStyle(away ? Color.secondary : Color.orange)
                        .padding(16)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .homePanel()
                }
                ForEach(store.needsPair) { a in
                    VStack(alignment: .leading, spacing: 6) {
                        Label("\(a.name) doesn't know this iPhone any more", systemImage: "link.badge.plus")
                            .font(.subheadline.weight(.semibold))
                        Text("It was removed in Orbithread on that PC. Choose **Add a phone** there and scan the code with this iPhone's Camera.")
                            .font(.footnote).foregroundStyle(.secondary)
                        Button("Remove \(a.name) from this iPhone", role: .destructive) { store.unpair(a) }
                            .font(.footnote)
                            .buttonStyle(.borderless)
                    }
                    .padding(16)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .homePanel()
                }
                if !store.inbox.received.isEmpty {
                    Text("From your devices").font(.headline).padding(.leading, 4).accessibilityAddTraits(.isHeader)
                    ForEach(store.inbox.received) { item in
                        ReceivedRow(item: item)
                            .padding(16)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .homePanel()
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 16)
        }
    }

    // MARK: sections

    @ViewBuilder private func section(_ block: HomeBlock, layout: HomeLayout, cb: HomeCallbacks, loading: Bool, hero: Device?,
                                      attention: [HomeGlance.Attention], questions: [AgentItem], play: Bool) -> some View {
        let style = layout.style(block)
        switch block {
        case .header:
            EmptyView()
        case .needs:
            HomeSection(title: "Needs you", meta: "\(attention.count)") {
                NeedsList(items: attention.map { needItem($0, questions: questions, cb: cb) })
            }
        case .summary:
            HomeSection(title: "At a glance") {
                GlanceView(cells: glanceCells(needs: attention.count, loading: loading, cb: cb), row: style == HomeStyle.row)
            }
        case .pc:
            HomeSection(title: "Main PC") {
                if let hero {
                    if style == HomeStyle.compact { PcRow(device: hero, cb: cb) } else { PcCard(device: hero, cb: cb) }
                } else {
                    SkeletonRows(count: 1)
                }
            }
        case .shortcuts:
            HomeSection(title: "Shortcuts", edgeToEdge: style == HomeStyle.chips) {
                ShortcutsView(scenes: store.scenes, style: style, run: cb.runScene)
            }
        case .devices:
            let visible = store.devices.filter { !($0.hidden ?? false) }
            let listed = layout.on(.pc) && hero != nil ? HomeGlance.others(visible, heroId: hero?.id) : visible
            HomeDevices(style: style, listed: listed, top: HomeGlance.topDevices(store.devices), loading: loading, play: play, cb: cb)
        case .agents:
            let unread = unreadCount
            HomeSection(title: "Agents", meta: unread > 0 ? "\(unread) unread" : nil, action: "All", onAction: { cb.go(.agents) }) {
                AgentsPanel(items: store.agentItems) { cb.go(.agent($0)) }
            }
        case .notes:
            HomeSection(title: "Notes", action: "Open", onAction: { cb.go(.notes) }) {
                VStack(spacing: 8) {
                    if meetingsOffered { MeetingsPanel { cb.go(.meetings) } }
                    NotesPanel { cb.go(.notes) }
                }
            }
        }
    }

    /// Agents or Notes as a half tile (Board).
    @ViewBuilder private func halfTile(_ block: HomeBlock, cb: HomeCallbacks) -> some View {
        if block == .agents {
            let unread = unreadCount
            HalfTile(icon: "sparkles", title: "Agents",
                     line: store.agentItems.isEmpty ? "No messages" : unread == 1 ? "1 unread" : unread > 1 ? "\(unread) unread"
                        : AgentsPanel.title(store.agentItems[0]),
                     count: unread > 0 ? "\(unread)" : nil,
                     tint: unread > 0 ? HomePrefs.read(layoutJSON).accent.color : .secondary) { cb.go(.agents) }
        } else {
            HalfTile(icon: "note.text", title: "Notes", line: "Your notes, on every device", count: nil, tint: .secondary) {
                cb.go(.notes)
            }
        }
    }

    /// One "Needs you" item: what happened and the one button that deals with it.
    private func needItem(_ a: HomeGlance.Attention, questions: [AgentItem], cb: HomeCallbacks) -> NeedItem {
        switch a {
        case .questions(let count):
            let first = questions.first
            let what = [first.map(AgentsPanel.title) ?? "", first?.agentName ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
            return NeedItem(id: a.key, icon: "sparkles", title: count == 1 ? "An agent is asking" : "\(count) agent questions are waiting",
                            text: what, action: "Answer", warn: false) {
                if count == 1, let first { cb.go(.agent(first)) } else { cb.go(.agents) }
            }
        case .pending(let d):
            let verb = HomeGlance.pendingVerb(d.pending?.action ?? "").lowercased()
            let at = IDs.parseDate(d.pending?.at).map { " at " + $0.formatted(date: .omitted, time: .shortened) } ?? ""
            if store.actions(for: d).contains("cancel") {
                return NeedItem(id: a.key, icon: "power", title: "\(d.name): \(verb)\(at)", text: "Tap Cancel to keep it on",
                                action: "Cancel", warn: true) { Task { await store.run("cancel", on: d) } }
            }
            return NeedItem(id: a.key, icon: "power", title: "\(d.name): \(verb)\(at)", text: "", action: "Open", warn: true) { cb.open(d) }
        case .lowBattery(let d, let level):
            return NeedItem(id: a.key, icon: "battery.25", title: "\(d.name) is at \(level)%", text: "Charge it soon",
                            action: "Open", warn: true) { cb.open(d) }
        }
    }

    /// The four numbers of "At a glance", each leading to what it counts.
    private func glanceCells(needs: Int, loading: Bool, cb: HomeCallbacks) -> [GlanceCell] {
        let g = HomeGlance.glance(store.devices, needs: needs, unread: unreadCount)
        let accent = HomePrefs.read(layoutJSON).accent.color
        let dash = "–"
        var toDevices: (() -> Void)?
        if g.count > 0 { toDevices = { cb.scrollTo(.devices) } }
        var toNeeds: (() -> Void)?
        if g.needs > 0 { toNeeds = { cb.scrollTo(.needs) } }
        var lowValue = dash
        var lowText = "No battery to show"
        var lowRing: Double?
        var toLowest: (() -> Void)?
        if let d = g.lowest, let level = g.lowestLevel {
            lowValue = "\(level)%"
            lowText = "Lowest battery: \(d.name), \(level) percent"
            lowRing = max(Double(level) / 100, 0.02)
            toLowest = { cb.open(d) }
        }
        let online = GlanceCell(
            id: "online", value: loading || g.count == 0 ? dash : "\(g.online) of \(g.count)", caption: "Online",
            description: g.count == 0 ? "No devices online yet" : "\(g.online) of \(g.count) devices online",
            color: Color.primary, onTap: toDevices,
            ring: g.count == 0 ? 1 : max(Double(g.online) / Double(g.count), 0.02),
            ringColor: g.online > 0 ? accent : Color.secondary)
        let battery = GlanceCell(
            id: "battery", value: lowValue, caption: g.lowest?.name ?? "Lowest battery", description: lowText,
            color: batteryTint(g.lowestLevel, normal: Color.primary), onTap: toLowest,
            ring: lowRing, ringColor: batteryTint(g.lowestLevel, normal: accent))
        let needsCell = GlanceCell(
            id: "needs", value: "\(g.needs)", caption: "Needs you",
            description: g.needs == 0 ? "Nothing needs you" : g.needs == 1 ? "1 thing needs you" : "\(g.needs) things need you",
            color: g.needs > 0 ? Color.orange : Color.primary, onTap: toNeeds,
            symbol: "exclamationmark.circle", symbolColor: g.needs > 0 ? Color.orange : HomeInk.faint)
        let unread = GlanceCell(
            id: "unread", value: "\(g.unread)", caption: "Unread",
            description: g.unread == 1 ? "1 unread agent message" : "\(g.unread) unread agent messages",
            color: Color.primary, onTap: { cb.go(.agents) },
            symbol: "sparkles", symbolColor: g.unread > 0 ? accent : HomeInk.faint)
        return [online, battery, needsCell, unread]
    }
}

/// A device action waiting for its confirmation (shut down, restart, sleep for good, sign out).
struct DeviceAction {
    var device: Device
    var action: String
}

private struct LinkBox: Identifiable {
    var link: PairLink
    var id: String { link.id + link.code }
}

struct WelcomeView: View {
    @Binding var showPair: Bool

    var body: some View {
        VStack(spacing: 20) {
            Image(systemName: "circle.circle")
                .font(.system(size: 64, weight: .light))
                .foregroundStyle(.secondary)
            Text("Control your PCs and Macs")
                .font(.title2.weight(.semibold))
            Text("Install Orbithread on a Windows PC or Mac. On the PC, open Orbithread, then **Add a phone**, and scan its code here or with this iPhone's Camera, on the same Wi-Fi.")
                .multilineTextAlignment(.center)
                .foregroundStyle(.secondary)
            Button { showPair = true } label: {
                Text("Connect to your PC").frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            Text(Privacy.line)
                .font(.footnote)
                .multilineTextAlignment(.center)
                .foregroundStyle(.secondary)
        }
        .padding(32)
    }
}

/// Something a PC sent: copy it, open it, or let it go.
struct ReceivedRow: View {
    @EnvironmentObject var store: Store
    @Environment(\.openURL) private var openURL
    let item: Received

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Label("\(item.title) from \(item.from)", systemImage: icon)
                .font(.subheadline.weight(.semibold))
            if item.sensitive {
                Text("A code (hidden). Copying keeps it on this iPhone for one minute.")
                    .font(.footnote).foregroundStyle(.secondary)
            } else if !item.text.isEmpty {
                Text(item.text).font(.footnote).lineLimit(4).foregroundStyle(.secondary)
            }
            HStack(spacing: 12) {
                switch item.kind {
                case .link:
                    Button("Open") {
                        if let u = URL(string: item.text) { openURL(u) }
                        store.discard(item)
                    }
                    Button("Copy") { store.copy(item) }
                case .clipboard, .text:
                    Button("Copy") { store.copy(item) }
                case .alert, .file:
                    EmptyView()
                }
                Spacer()
                Button("Dismiss", role: .cancel) { store.discard(item) }
                    .foregroundStyle(.secondary)
            }
            .buttonStyle(.borderless)
            .font(.footnote.weight(.medium))
        }
        .padding(.vertical, 2)
    }

    private var icon: String {
        switch item.kind {
        case .clipboard, .text: return "doc.on.clipboard"
        case .link: return "link"
        case .alert: return "exclamationmark.bubble"
        case .file: return "doc"
        }
    }
}

struct ToastView: View {
    @EnvironmentObject var store: Store

    var body: some View {
        if let t = store.toast {
            Text(t)
                .font(.subheadline.weight(.medium))
                .multilineTextAlignment(.center)
                .padding(.horizontal, 16).padding(.vertical, 10)
                .background(.thinMaterial, in: Capsule())
                .padding(.horizontal, 16)
                .padding(.bottom, 24)
                .transition(.move(edge: .bottom).combined(with: .opacity))
                .task(id: t) {
                    try? await Task.sleep(nanoseconds: 3_000_000_000)
                    withAnimation { store.toast = nil }
                }
        }
    }
}

/// An agent's call while Orbithread is open. Apart from HomeView's long chain, which the compiler has to type-check whole.
private struct AgentRingCover: ViewModifier {
    @ObservedObject var store: Store

    func body(content: Content) -> some View {
        content.fullScreenCover(item: $store.agentRing) { item in
            AgentRingView(item: item, answer: {
                store.agentRing = nil
                PushCenter.shared.open(pc: item.agentId, id: item.msg.id)
            }, later: { store.agentRing = nil })
        }
    }
}
