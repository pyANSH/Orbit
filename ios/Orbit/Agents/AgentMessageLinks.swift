// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct AgentMessageLinks: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let item: AgentItem
    @State private var opening = false

    var body: some View {
        if let pc = store.agent(item.agentId), Features.isOn("agents") {
            if Features.isOn("notes"), let path = item.msg.note, !path.isEmpty {
                Panel {
                    Button { router.showNotes(.note(path)) } label: {
                        RowLabel("Open in Notes", icon: "note.text")
                    }
                }
            }
            if let session = item.msg.session, !session.isEmpty {
                Panel {
                    NavigationLink { AgentSessionView(pc: pc, id: session) } label: {
                        RowLabel("View session", icon: "terminal") { RowChevron() }
                    }
                }
            }
            if item.msg.open?.supported == true {
                Panel {
                    Button { open(pc) } label: {
                        RowLabel("Open in T3 Code on \(pc.name)", icon: "desktopcomputer") {
                            if opening { ProgressView() }
                        }
                    }
                    .disabled(opening)
                }
            }
        }
    }

    private func open(_ pc: PairedAgent) {
        guard !opening else { return }
        opening = true
        Task {
            defer { opening = false }
            do {
                let result = try await store.client(pc).openAgentMessage(item.msg.id)
                store.toast = result.description(pc: pc.name)
            } catch { store.toast = AgentSession.error(error, pc: pc.name) }
        }
    }
}
