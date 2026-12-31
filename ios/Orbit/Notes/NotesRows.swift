// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

extension EnvironmentValues {
    /// The tab a notes page is in: what it opens goes over it there (AppRouter.push).
    @Entry var notesTab: AppRouter.Tab = .notes
}

/// A row that opens a notes page.
struct NotesLink<Label: View>: View {
    @Environment(AppRouter.self) private var router
    @Environment(\.notesTab) private var tab
    let route: AppRouter.NotesRoute
    @ViewBuilder var label: Label

    var body: some View {
        Button { router.push(route, in: tab) } label: { label }.buttonStyle(.plain)
    }
}

/// A note, a file or a meeting from Recent or a search.
struct NotesEntryRow: View {
    let entry: NotesList.Entry

    var body: some View {
        switch entry {
        case .note(let h) where h.isNote:
            NotesLink(route: .note(h.path)) {
                RowLabel(h.label, icon: "note.text", detail: detail(h)) { RowChevron() }.lineLimit(2)
            }
        case .note(let h):
            VaultFileRow(entry: VaultEntry(path: h.path, kind: h.kind, size: nil, mtime: h.mtime, title: h.title, tags: h.tags))
        case .meeting(let m):
            NotesLink(route: .meeting(m.id)) {
                RowLabel(m.title, icon: "person.2", detail: m.line(today: Meetings.dayString(Date()))) { RowChevron() }.lineLimit(2)
            }
        }
    }

    /// The text found, else the folder it is in.
    private func detail(_ h: VaultHit) -> String {
        if let s = h.snippet?.split(whereSeparator: \.isWhitespace).joined(separator: " "), !s.isEmpty { return s }
        return VaultEntry(path: h.path).parent
    }
}

extension Meetings.Meeting {
    /// Under its title: the summary's first line, else who it was with, else its state or day.
    func line(today: String) -> String {
        let first = Meetings.firstLine(summary)
        if !first.isEmpty { return first }
        if !with.isEmpty { return "With " + with.joined(separator: ", ") }
        return Meetings.stateText(state) ?? Meetings.dayLabel(day, today: today)
    }
}

/// A file in the vault (an image, a PDF…): fetched from the PC and opened in Quick Look when tapped.
struct VaultFileRow: View {
    @EnvironmentObject private var store: Store
    @Environment(NotesModel.self) private var model
    let entry: VaultEntry
    @State private var progress: Double?
    @State private var preview: URL?

    var body: some View {
        if entry.path.lowercased().hasSuffix(".base") {
            NotesLink(route: .collection(.bases, VaultCollection(path: entry.path))) {
                RowLabel(entry.name, icon: "rectangle.3.group") { RowChevron() }
            }
        } else { fileRow }
    }

    private var fileRow: some View {
        Button { fetch { preview = $0 } } label: {
            RowLabel(entry.name, icon: Vault.isImage(entry.path) ? "photo" : "doc", detail: detail) {
                if let progress {
                    ProgressView(value: progress).frame(width: 44).accessibilityLabel("Download")
                } else {
                    Color.clear.frame(width: 44, height: 1)
                }
            }
        }
        .buttonStyle(.plain)
        .accessibilityHint("Opens it")
        .overlay(alignment: .trailing) {
            if progress == nil {
                Button {
                    fetch {
                        try TransferCenter.keep($0)
                        store.toast = "Saved in Files › Orbithread"
                    }
                } label: {
                    Image(systemName: "arrow.down.circle").font(.title3)
                        .frame(width: 44, height: 44).contentShape(.rect)
                }
                .accessibilityLabel("Download \(entry.name)")
                .buttonStyle(.borderless)
                .padding(.trailing, Metrics.margin)
            }
        }
        .quickLookPreview($preview)
        .pageSheet(preview != nil) { preview = nil }
    }

    private var detail: String? {
        guard let s = entry.size else { return entry.parent }
        return ByteCountFormatter.string(fromByteCount: s, countStyle: .file)
    }

    private func fetch(then use: @escaping @MainActor (URL) throws -> Void) {
        guard progress == nil else { return }
        progress = 0
        Task {
            defer { progress = nil }
            do {
                try use(try await model.download(entry) { n, total in progress = Double(n) / Double(max(total, 1)) })
            } catch {
                store.toast = model.text(error)
            }
        }
    }
}
