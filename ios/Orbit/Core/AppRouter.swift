// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import Observation

/// Where the app is: the tab, each tab's open pages, and the sheet over them. Everything that leads somewhere from
/// outside a screen (a notification, a quick action, a search result, a call) goes through here, so there is one way
/// to each place. Foundation only: the rules are tested without the UI.
@MainActor
@Observable
final class AppRouter {
    enum Tab: Hashable, CaseIterable { case devices, inbox, notes, search }

    /// A page of the Devices tab: a device's own page, by its id.
    struct DevicePageRoute: Hashable { var id: String }

    /// A page of the Inbox: an agent's message, by AgentItem.id.
    struct AgentMessageRoute: Hashable { var id: String }

    /// A page of notes, in the Notes tab or over Search's results.
    enum NotesRoute: Hashable {
        /// A folder of the vault ("" is its top).
        case folder(String)
        case collections(VaultCollectionKind)
        case collection(VaultCollectionKind, VaultCollection)
        case note(String)
        /// What a search for this finds (a tag tapped in a note).
        case search(String)
        /// Every meeting, and one of them by its folder's path in the vault.
        case meetings
        case meeting(String)

        /// Meetings has a switch of its own; with it off its pages aren't reachable from anywhere.
        var isOn: Bool {
            switch self {
            case .meetings, .meeting: return Meetings.canOpen(meetingsOn: Features.isOn("meetings"), notesOn: Features.isOn("notes"))
            case .folder, .note, .search, .collections, .collection: return Features.isOn("notes")
            }
        }
    }

    enum Sheet: Identifiable, Hashable {
        /// Settings, at a feature's page when one is named.
        case settings(feature: String?)
        case pair
        /// To one device's id, or to all of them (nil).
        case send(to: String?)
        case player
        /// Starting a meeting recording, or the controls of the one that runs. The recording itself goes on without it.
        case recordMeeting
        /// The main PC, the devices' order and what is hidden.
        case arrangeDevices
        /// A PC's screen, opened from outside its page: a cover over everything instead of a sheet.
        case screen(String)
        /// The PC to pair with, shown before anything is paired: a scanned or typed code, or an orbit://pair link.
        case confirmPair(PairLink)

        var id: Self { self }

        var isCover: Bool { if case .screen = self { return true } else { return false } }
    }

    /// What a device's page opens over its controls, which stay up under it.
    enum PageModal: Hashable, Identifiable {
        case send, screen, trackpad
        var id: Self { self }
    }

    var tab: Tab = .devices
    var devicesPath: [DevicePageRoute] = [] {
        didSet { if let id = devicesPath.last?.id { controlsDevice = id } }
    }
    var inboxPath: [AgentMessageRoute] = []
    var notesPath: [NotesRoute] = []
    var searchPath: [NotesRoute] = []
    var sheet: Sheet? { didSet { if sheet != nil, sheet != oldValue { arrivals += 1 } } }
    /// What is typed in Search.
    var query = ""

    init() {}

    // iOS shows one sheet at a time, and drops one that opens while another is still closing. A PC's page keeps its
    // controls in a sheet that is always up, so the two take turns: each waits until the other has left the screen.

    /// Set by the PC page: its controls are on screen, or still closing.
    var controlsOnScreen = false
    /// Set by RootView: `sheet` is on screen, or still closing.
    var sheetOnScreen = false
    /// The same for a `sheet` that is a cover.
    var coverOnScreen = false

    /// Counts what was asked for from outside the open page. A page's own sheet (PageSheet) closes then: it would stay
    /// in front of the place asked for.
    private(set) var arrivals = 0
    /// The pages' own sheets and previews on screen, or still closing.
    var pageSheets: Set<UUID> = []

    /// The sheet to show now: `sheet`, once the PC page's controls, a cover and a page's own sheet are gone.
    var presentedSheet: Sheet? { controlsOnScreen || coverOnScreen || !pageSheets.isEmpty || sheet?.isCover == true ? nil : sheet }
    /// The cover to show now, once the controls and a sheet are gone.
    var presentedCover: Sheet? { !controlsOnScreen && !sheetOnScreen && pageSheets.isEmpty && sheet?.isCover == true ? sheet : nil }

    /// iOS closed what `presentedSheet` or `presentedCover` showed. When something else was asked for meanwhile, that
    /// stays asked for.
    func closed(_ shown: Sheet?) {
        if shown != nil && sheet == shown { sheet = nil }
    }

    /// The device whose page shows its controls now, or nil: the page on top of the Devices tab, with no sheet over it.
    var openDevice: String? {
        tab == .devices && sheet == nil && !sheetOnScreen && !coverOnScreen ? devicesPath.last?.id : nil
    }

    // The controls' own turns. What they opened (`pageModal`) closes before they do, and they open again only after
    // they have left the screen: iOS can lose either one when two of them move at once.

    /// The device in the controls: `openDevice`, and the last one while they close.
    private(set) var controlsDevice: String?
    /// The controls were told to close and are still on screen.
    private(set) var controlsClosing = false
    /// What the page opened over its controls.
    var pageModal: PageModal?
    /// Set by the controls: `pageModal` is on screen, or still closing.
    var pageModalOnScreen = false

    var showsControls: Bool { !controlsClosing && (openDevice != nil || pageModalOnScreen) }
    var presentedPageModal: PageModal? { openDevice == nil ? nil : pageModal }

    /// `showsControls` became false.
    func controlsLeave() {
        if controlsOnScreen { controlsClosing = true }
    }

    /// The controls have left the screen.
    func controlsGone() {
        controlsOnScreen = false
        controlsClosing = false
        pageModal = nil
        pageModalOnScreen = false
    }

    /// A device's page is open, whatever is over it.
    var showsDevicePage: Bool { tab == .devices && !devicesPath.isEmpty }

    func showDevice(_ id: String) {
        arrivals += 1
        sheet = nil
        tab = .devices
        if devicesPath.last?.id != id { devicesPath = [DevicePageRoute(id: id)] }
    }

    /// From a row: over the page the row is on, so Back leads there (an accessory on its PC's page).
    func pushDevice(_ id: String) {
        if devicesPath.last?.id != id { devicesPath.append(DevicePageRoute(id: id)) }
    }

    /// The page's own menu: another device in the place of this one.
    func switchDevice(_ id: String) {
        guard !devicesPath.isEmpty else { return showDevice(id) }
        devicesPath[devicesPath.count - 1] = DevicePageRoute(id: id)
    }

    /// A confirmation or a screenshot must wait for the PC controls and any page sheet to close.
    func prepareShortcut() {
        arrivals += 1
        sheet = nil
        if tab == .devices { devicesPath = [] }
    }

    var canPresentShortcut: Bool {
        !controlsOnScreen && !coverOnScreen && !sheetOnScreen && pageSheets.isEmpty && sheet == nil
    }

    func showInbox() {
        arrivals += 1
        sheet = nil
        tab = .inbox
        inboxPath = []
    }

    /// A message over the Inbox, so Back leads to the list.
    func showAgentMessage(_ id: String) {
        arrivals += 1
        sheet = nil
        tab = .inbox
        inboxPath = [AgentMessageRoute(id: id)]
    }

    func showNotes(_ route: NotesRoute? = nil) {
        arrivals += 1
        sheet = nil
        tab = .notes
        notesPath = route.map { $0.isOn ? [$0] : [] } ?? []
    }

    /// Opens a page over the notes page the user is on, which is in the Notes tab or in Search.
    func push(_ route: NotesRoute, in tab: Tab) {
        guard route.isOn else { return }
        if tab == .search { searchPath.append(route) } else { notesPath.append(route) }
    }

    /// A feature was turned off, or a device removed: what is open must still exist.
    func close(notes: Bool, meetings: Bool = true, agents: Bool = true, devices: Set<String>) {
        if !notes {
            if sheet == .recordMeeting { sheet = nil }
            notesPath = []
            searchPath = []
            if tab == .notes { tab = .devices }
        } else if !meetings {
            if sheet == .recordMeeting { sheet = nil }
            notesPath = Self.withoutMeetings(notesPath)
            searchPath = Self.withoutMeetings(searchPath)
        }
        if !agents { inboxPath = [] }
        devicesPath.removeAll { !devices.contains($0.id) }
        if case .screen(let id) = sheet, !devices.contains(id) { sheet = nil }
    }

    /// Up to the first page of Meetings: what was opened from there goes with it.
    private static func withoutMeetings(_ path: [NotesRoute]) -> [NotesRoute] {
        Array(path.prefix { r in
            switch r {
            case .meetings, .meeting: return false
            case .folder, .note, .search, .collections, .collection: return true
            }
        })
    }
}
