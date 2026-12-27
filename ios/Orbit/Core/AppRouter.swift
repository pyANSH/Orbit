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
            case .folder, .note, .search: return Features.isOn("notes")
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
        /// The PC to pair with, shown before anything is paired: a scanned or typed code, or an orbit://pair link.
        case confirmPair(PairLink)

        var id: Self { self }
    }

    var tab: Tab = .devices
    var devicesPath: [DevicePageRoute] = []
    var inboxPath: [AgentMessageRoute] = []
    var notesPath: [NotesRoute] = []
    var searchPath: [NotesRoute] = []
    var sheet: Sheet?
    /// What is typed in Search.
    var query = ""

    init() {}

    // iOS shows one sheet at a time, and drops one that opens while another is still closing. A PC's page keeps its
    // controls in a sheet that is always up, so the two take turns: each waits until the other has left the screen.

    /// Set by the PC page: its controls are on screen, or still closing.
    var controlsOnScreen = false
    /// Set by RootView: `sheet` is on screen, or still closing.
    var sheetOnScreen = false

    /// The sheet to show now: `sheet`, once the PC page's controls are gone.
    var presentedSheet: Sheet? { controlsOnScreen ? nil : sheet }

    /// The device whose page shows its controls now, or nil: the page on top of the Devices tab, with no sheet over it.
    var openDevice: String? {
        tab == .devices && sheet == nil && !sheetOnScreen ? devicesPath.last?.id : nil
    }

    func showDevice(_ id: String) {
        sheet = nil
        tab = .devices
        if devicesPath.last?.id != id { devicesPath = [DevicePageRoute(id: id)] }
    }

    func showInbox() {
        sheet = nil
        tab = .inbox
        inboxPath = []
    }

    /// A message over the Inbox, so Back leads to the list.
    func showAgentMessage(_ id: String) {
        sheet = nil
        tab = .inbox
        inboxPath = [AgentMessageRoute(id: id)]
    }

    func showNotes(_ route: NotesRoute? = nil) {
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
            notesPath = []
            searchPath = []
            if tab == .notes { tab = .devices }
        } else if !meetings {
            notesPath = Self.withoutMeetings(notesPath)
            searchPath = Self.withoutMeetings(searchPath)
        }
        if !agents { inboxPath = [] }
        devicesPath.removeAll { !devices.contains($0.id) }
    }

    /// Up to the first page of Meetings: what was opened from there goes with it.
    private static func withoutMeetings(_ path: [NotesRoute]) -> [NotesRoute] {
        Array(path.prefix { r in
            switch r {
            case .meetings, .meeting: return false
            case .folder, .note, .search: return true
            }
        })
    }
}
