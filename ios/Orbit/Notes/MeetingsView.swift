// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Meetings (MEET; docs/PROTOCOL.md 49.9): every meeting a PC recorded, newest first by day, searchable. Read-only: it
/// reads the vault the way Notes does (NotesModel), so it works wherever Notes works. Starting, stopping, writing notes
/// and reading again stay on the PC.
struct MeetingsView: View {
    @Environment(NotesModel.self) private var model
    @State private var query = ""

    var body: some View {
        let all = model.meetings
        let shown = Meetings.search(all, query)
        let q = query.trimmingCharacters(in: .whitespaces)
        List {
            if let err = model.error {
                Section { NoticeRow(err).panelRow() }
            }
            if all.isEmpty {
                if model.loading || (!model.loaded && model.error == nil) {
                    Section { WaitingRow("Getting your meetings…").panelRow() }
                } else if model.error == nil {
                    ContentUnavailableView("No meetings yet", systemImage: "person.2",
                                           description: Text("Meetings recorded on your Windows PC or Mac show here with their notes."))
                        .listRowBackground(Color.clear)
                }
            } else if shown.isEmpty {
                ContentUnavailableView.search(text: q).listRowBackground(Color.clear)
            }
            ForEach(Meetings.byDay(shown, today: Meetings.dayString(Date()))) { day in
                Section {
                    ForEach(day.meetings) { m in
                        NotesLink(route: .meeting(m.id)) { MeetingRow(meeting: m) }.panelRow()
                    }
                } header: {
                    ListHeading(day.label)
                }
            }
        }
        .panelList()
        .navigationTitle("Meetings")
        .searchable(text: $query, prompt: "Search meetings and people")
        .refreshable { await model.load() }
        .task { await model.load() }
    }
}

/// One meeting in the list: its title, the summary's first line (or who it was with), its state when it has no notes,
/// and its time.
private struct MeetingRow: View {
    let meeting: Meetings.Meeting

    var body: some View {
        RowLabel(meeting.title, icon: "person.2", detail: detail) {
            if let t = meeting.time, t != "00:00" { Text(t).font(.subheadline.monospacedDigit()).foregroundStyle(Palette.muted).fixedSize() }
            RowChevron()
        }
        .lineLimit(3)
        .accessibilityElement(children: .combine)
    }

    private var detail: String {
        let first = Meetings.firstLine(meeting.summary)
        let about = first.isEmpty ? (meeting.with.isEmpty ? nil : "With " + meeting.with.joined(separator: ", ")) : first
        return [about, Meetings.stateText(meeting.state)].compactMap { $0 }.joined(separator: "\n")
    }
}
