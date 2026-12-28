// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

@MainActor @Observable
final class MorningSummaries {
    private let file = URL.applicationSupportDirectory.appendingPathComponent("agent-mornings.json")
    private var book: MorningBook

    init() {
        book = (try? JSONDecoder().decode(MorningBook.self, from: Data(contentsOf: file))) ?? MorningBook()
    }

    func card(_ pc: String) -> MorningCard? {
        guard let card = book.cards[pc], card.expires > Date() else { return nil }
        return card
    }

    func hasCards(_ pcs: [PairedAgent]) -> Bool { pcs.contains { card($0.id) != nil } }

    func receive(_ messages: [Msg], from pc: String, now: Date) {
        guard Features.isOn("agents"), !OrbitOff.isOff, !messages.isEmpty else { return }
        var next = book
        next.receive(messages, from: pc, now: now)
        save(next)
    }

    func prune(_ pcs: [PairedAgent]) {
        var next = book
        next.prune(paired: Set(pcs.map(\.id)), now: Date())
        save(next)
    }

    func remove(_ pc: String, id: String) {
        var next = book
        next.remove(pc, id: id)
        save(next)
    }

    private func save(_ next: MorningBook) {
        guard next != book else { return }
        book = next
        InboxFile.write(try? JSONEncoder().encode(book), to: file)
    }
}

struct MorningSections: View {
    @EnvironmentObject private var store: Store

    var body: some View {
        ForEach(store.agents) { pc in
            if let card = store.mornings.card(pc.id) {
                MorningSection(pc: pc, card: card).id(card.id)
            }
        }
    }
}

private struct MorningSection: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let pc: PairedAgent
    let card: MorningCard
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        Section {
            VStack(alignment: .leading, spacing: 4) {
                Text(card.title).font(.headline)
                Text(pc.name).font(.subheadline).foregroundStyle(Palette.muted)
            }
            .padding(Metrics.margin).panelRow()
            ForEach(card.lines.indices, id: \.self) { i in
                let line = card.lines[i]
                if let id = line.id, !id.isEmpty {
                    Button { router.showAgentMessage(pc.id + "/" + id) } label: {
                        RowLabel(line.label, icon: "envelope") { RowChevron() }
                    }.panelRow()
                } else if let session = line.session, !session.isEmpty {
                    NavigationLink { AgentSessionView(pc: pc, id: session) } label: {
                        RowLabel(line.label, icon: "terminal")
                    }.panelRow()
                } else {
                    Text(line.label).padding(Metrics.margin).panelRow()
                }
            }
            if card.more > 0 {
                Text("And \(card.more) more").font(.subheadline).foregroundStyle(Palette.muted)
                    .padding(Metrics.margin).panelRow()
            }
            if let error { NoticeRow(error).panelRow() }
            Button(action: seen) {
                RowLabel(busy ? "Marking as seen…" : "Mark as seen", icon: "checkmark") {
                    if busy { ProgressView() }
                }
            }
            .disabled(busy).panelRow()
        } header: { ListHeading("Morning summary") }
    }

    private func seen() {
        guard !busy, store.mornings.card(pc.id)?.id == card.id else { return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await store.client(pc).morningSeen()
                store.mornings.remove(pc.id, id: card.id)
            } catch { self.error = AgentSession.error(error, pc: pc.name) }
        }
    }
}
