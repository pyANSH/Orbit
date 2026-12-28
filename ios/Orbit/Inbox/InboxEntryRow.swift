// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

/// One row of the Inbox. A tap acts on it (opens the link, copies the text, previews the file, opens the message) and
/// it stays in the list as read.
struct InboxEntryRow: View {
    let entry: InboxEntry
    @Binding var preview: URL?
    /// Asks before an agent's message goes from all devices.
    let delete: (AgentItem) -> Void

    var body: some View {
        switch entry {
        case .received(let r): ReceivedItemRow(item: r, time: entry.time, preview: $preview)
        case .arriving(let a): ArrivingRow(item: a)
        case .agent(let i): AgentItemRow(item: i, time: entry.time, delete: delete)
        }
    }
}

/// The face of a row: like RowLabel, with the time and the unread dot at its end.
struct InboxRowFace: View {
    let icon: String
    let title: String
    let detail: String
    let time: Date
    let unread: Bool
    var lines = 2
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            RowLabel(title, icon: icon, detail: detail, emphasised: unread) {
                if !typeSize.isAccessibilitySize {
                    VStack(alignment: .trailing, spacing: 8) { metadata }
                        .lineLimit(1).fixedSize()
                }
            }
            .lineLimit(lines)
            if typeSize.isAccessibilitySize && (time != .distantPast || unread) {
                HStack(spacing: 8) { metadata }
                    .padding(.leading, Metrics.margin + Metrics.rowIcon + 12)
                    .padding(.bottom, 12)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityValue(unread ? "Unread" : "")
    }

    @ViewBuilder private var metadata: some View {
        if time != .distantPast { Text(time, style: .time).font(.subheadline).foregroundStyle(Palette.muted) }
        if unread { Circle().fill(Palette.live).frame(width: 8, height: 8).accessibilityHidden(true) }
    }
}

/// A text, link, alert or saved file.
private struct ReceivedItemRow: View {
    @EnvironmentObject private var store: Store
    @Environment(\.openURL) private var openURL
    let item: Received
    let time: Date
    @Binding var preview: URL?
    @State private var reading = false

    var body: some View {
        Button(action: open) {
            InboxRowFace(icon: item.symbol, title: item.heading, detail: item.line, time: time, unread: !item.read,
                         lines: item.kind == .alert || item.sensitive ? 6 : 2)
        }
        .buttonStyle(.plain)
        .accessibilityHint(hint)
        .swipeActions(edge: .trailing) {
            Button(item.kind == .file ? "Remove" : "Delete", systemImage: "trash", role: .destructive, action: remove)
        }
        .swipeActions(edge: .leading) { readButton.tint(Palette.live) }
        .contextMenu { menu }
        .sheet(isPresented: $reading) { ReceivedReader(item: item) }
        .pageSheet(reading) { reading = false }
    }

    @ViewBuilder private var menu: some View {
        if !item.sensitive, item.kind != .file, !item.text.isEmpty {
            Button(item.kind == .link ? "Show the address" : "Show all of it", systemImage: "text.alignleft") {
                store.setRead(item)
                reading = true
            }
        }
        switch item.kind {
        case .link:
            Button("Open link", systemImage: "safari", action: open)
            Button("Copy link", systemImage: "doc.on.doc") { store.copy(item) }
        case .clipboard, .text:
            Button("Copy", systemImage: "doc.on.doc") { store.copy(item) }
        case .alert:
            Button("Copy", systemImage: "doc.on.doc") { store.copy(item) }.disabled(item.text.isEmpty)
        case .file:
            if let url = item.url, item.file?.isFolder == false { ShareLink(item: url) }
            Button("Show in Files", systemImage: "folder") { openURL(TransferCenter.filesAppURL(item.folderURL)) }
        }
        if !item.sensitive, item.kind == .clipboard || item.kind == .text { ShareLink(item: item.text) }
        readButton
        Button(item.kind == .file ? "Remove from the list" : "Delete", systemImage: "trash", role: .destructive, action: remove)
    }

    private var readButton: some View {
        Button(item.read ? "Mark as unread" : "Mark as read", systemImage: item.read ? "envelope.badge" : "envelope.open") {
            store.setRead(item, !item.read)
        }
    }

    private var hint: String {
        switch item.kind {
        case .link: return "Opens the link"
        case .clipboard, .text: return "Copies it"
        case .alert: return "Marks it as read"
        case .file: return "Opens it"
        }
    }

    private func open() {
        switch item.kind {
        case .clipboard, .text:
            store.copy(item)
        case .link:
            if let u = URL(string: item.text) { openURL(u) }
            store.setRead(item)
        case .alert:
            store.setRead(item)
        case .file:
            store.setRead(item)
            guard let url = item.url, FileManager.default.fileExists(atPath: url.path) else {
                store.toast = "\(item.title) isn’t in Files any more"
                return
            }
            if item.file?.isFolder == true { openURL(TransferCenter.filesAppURL(url)) } else { preview = url }
        }
    }

    private func remove() {
        store.discard(item)
        if item.kind == .file { store.toast = "Removed from the list. It is still in Files › Orbithread." }
    }
}

/// An agent's message that isn't an open question.
private struct AgentItemRow: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let item: AgentItem
    let time: Date
    let delete: (AgentItem) -> Void

    var body: some View {
        Button { router.showAgentMessage(item.id) } label: {
            InboxRowFace(icon: item.msg.isQuestion ? "questionmark.bubble" : "sparkles", title: item.msg.heading, detail: detail, time: time,
                         unread: item.msg.isUnread)
        }
        .buttonStyle(.plain)
        .accessibilityHint("Opens the message")
        .swipeActions(edge: .trailing) {
            // Not a destructive button: that one takes the row away before the question is answered.
            if !item.msg.isOpen { Button("Delete", systemImage: "trash") { delete(item) }.tint(Palette.danger) }
        }
        .swipeActions(edge: .leading) {
            if item.msg.isUnread { Button("Mark as read", systemImage: "envelope.open") { store.markRead([item]) }.tint(Palette.live) }
        }
        .contextMenu {
            if item.msg.isUnread { Button("Mark as read", systemImage: "envelope.open") { store.markRead([item]) } }
            if !item.msg.isOpen { Button("Delete", systemImage: "trash", role: .destructive) { delete(item) } }
        }
    }

    private var detail: String {
        let from = [item.msg.agent, item.msg.device ?? item.agentName].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " on ")
        return [item.msg.outcome(Date()), from].compactMap { $0 }.joined(separator: "\n")
    }
}

extension Received {
    var symbol: String {
        switch kind {
        case .clipboard, .text: return sensitive ? "key" : "doc.on.clipboard"
        case .link: return "link"
        case .alert: return "exclamationmark.bubble"
        case .file: return Self.fileSymbol(title, folder: file?.isFolder ?? false)
        }
    }

    static func fileSymbol(_ name: String, folder: Bool) -> String { folder ? "folder" : Vault.isImage(name) ? "photo" : "doc" }

    /// The row's first line. A secret's text is never in it.
    var heading: String {
        switch kind {
        case .clipboard, .text:
            if sensitive { return "Hidden code" }
            return String(text.prefix(400)).split(whereSeparator: \.isWhitespace).joined(separator: " ")
        case .link: return title == "Link" ? host : title
        case .alert, .file: return title
        }
    }

    var line: String {
        switch kind {
        case .clipboard where sensitive, .text where sensitive: return "From \(from). Copying keeps it on this iPhone for one minute."
        case .clipboard: return "Copied text from \(from)"
        case .text: return "Text from \(from)"
        case .link: return "\(host) from \(from)"
        case .alert: return text.isEmpty ? "From \(from)" : "\(text)\nFrom \(from)"
        case .file:
            let size = Self.bytes(file?.size ?? 0)
            if let n = file?.files { return "\(n == 1 ? "1 file" : "\(n) files"), \(size) from \(from)" }
            return "\(size) from \(from)"
        }
    }

    private var host: String { URL(string: text)?.host() ?? text }

    static func bytes(_ n: Int64) -> String { ByteCountFormatter.string(fromByteCount: n, countStyle: .file) }
}

@MainActor
private extension Received {
    var url: URL? { file.map { TransferCenter.saveFolder.appendingPathComponent($0.path) } }

    /// Where Files shows it: a folder send's own folder, else Orbithread's.
    var folderURL: URL { file?.isFolder == true ? url ?? TransferCenter.saveFolder : TransferCenter.saveFolder }
}
