// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct AgentSessionsView: View {
    @EnvironmentObject private var store: Store
    @State private var index = SessionIndex()

    var body: some View {
        let groups = SessionRow.groups(index.lists, paired: store.agents)
        List {
            ForEach(store.agents) { pc in
                if let error = index.errors[pc.id] {
                    NoticeRow("\(pc.name): \(error)").panelRow()
                }
            }
            if !index.errors.isEmpty {
                Button("Try again") { Task { await index.load(store) } }
            }
            if !index.loaded {
                WaitingRow("Checking your PCs…").panelRow()
            } else if groups.isEmpty && index.errors.isEmpty {
                ContentUnavailableView("No sessions yet", systemImage: "terminal",
                                       description: Text(store.agents.isEmpty ? "Pair a PC to see its sessions." :
                                           "Set up an agent in Orbithread Settings on your PC, then start a session."))
                    .listRowBackground(Color.clear)
            }
            ForEach(groups, id: \.state) { group in
                Section {
                    ForEach(group.rows) { row in
                        NavigationLink {
                            AgentSessionView(pc: row.pc, id: row.session.id)
                        } label: {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(row.session.title.isEmpty ? "Agent session" : row.session.title).font(.headline)
                                if let detail = row.session.detail { Text(detail).lineLimit(3) }
                                ViewThatFits(in: .horizontal) {
                                    HStack {
                                        Text(row.pc.name).fixedSize()
                                        Spacer(minLength: 8)
                                        if let date = IDs.parseDate(row.session.updated) {
                                            Text(date, format: .relative(presentation: .named)).fixedSize()
                                        }
                                    }
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(row.pc.name)
                                        if let date = IDs.parseDate(row.session.updated) {
                                            Text(date, format: .relative(presentation: .named))
                                        }
                                    }
                                }
                                .font(.subheadline).foregroundStyle(Palette.muted)
                            }
                            .padding(Metrics.margin)
                        }
                        .panelRow()
                    }
                } header: {
                    ListHeading(group.state.rawValue) {
                        Text(group.rows.count, format: .number).font(.subheadline.monospacedDigit()).foregroundStyle(Palette.muted)
                    }
                }
            }
        }
        .panelList()
        .navigationTitle("Agent sessions")
        .modifier(SessionRefresh { await index.load(store) })
    }
}

struct AgentSessionView: View {
    @EnvironmentObject private var store: Store
    let pc: PairedAgent
    let id: String
    @State private var model = SessionDetail()

    var body: some View {
        List {
            if store.agent(pc.id) == nil {
                NoticeRow("This PC is no longer paired.").panelRow()
            } else {
                if let error = model.error {
                    NoticeRow(error).panelRow()
                    Button("Try again") { Task { await model.load(store, pc: pc, id: id) } }
                }
                if let page = model.page {
                    SessionSummary(pc: pc, page: page, model: model)
                    if let problem = model.problem { NoticeRow(problem).panelRow() }
                    messages(page)
                    content(page)
                    if let steps = page.session.steps?.items, !steps.isEmpty { self.steps(steps) }
                } else if model.error == nil {
                    WaitingRow("Opening session…").panelRow()
                }
            }
        }
        .panelList()
        .scrollDismissesKeyboard(.interactively)
        .navigationTitle(model.page.map { $0.session.title.isEmpty ? "Agent session" : $0.session.title } ?? "Agent session")
        .navigationBarTitleDisplayMode(.inline)
        .modifier(SessionRefresh(pc: pc.id, session: id) { await model.load(store, pc: pc, id: id) })
    }

    @ViewBuilder private func messages(_ page: SessionPage) -> some View {
        if let prompts = page.prompts?.items, !prompts.isEmpty {
            Section {
                ForEach(prompts.reversed()) { prompt in
                    VStack(alignment: .leading, spacing: 8) {
                        Text(prompt.label).font(.headline)
                        if let text = prompt.text { Text(text).textSelection(.enabled) }
                        if let reason = prompt.reason { Text(reason).foregroundStyle(Palette.warn) }
                        if let by = prompt.by { Text(by).font(.subheadline).foregroundStyle(Palette.muted) }
                        if let label = prompt.stopLabel {
                            Button(label, role: .destructive) { model.change(store, pc: pc, stop: prompt.id) }
                                .buttonStyle(.bordered).frame(minHeight: 44)
                                .disabled(model.busy || model.error != nil)
                        }
                    }
                    .padding(Metrics.margin).panelRow()
                }
            } header: { ListHeading("Your messages") }
        }
    }

    @ViewBuilder private func content(_ page: SessionPage) -> some View {
        if page.content == true {
            let files = page.changes
            let output = page.output
            if files.isEmpty && output.isEmpty {
                Text("No file changes or replies yet.").foregroundStyle(Palette.muted).padding(Metrics.margin).panelRow()
            }
            Section {
                ForEach(files) { file in
                    NavigationLink {
                        SessionReader(title: file.id, items: file.edits)
                    } label: {
                        RowLabel(file.id, icon: "doc", detail: file.summary)
                    }.panelRow()
                }
            } header: { if !files.isEmpty { ListHeading("Files changed") } }
            Section {
                ForEach(output) { item in
                    NavigationLink {
                        SessionReader(title: item.heading, items: [item])
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(item.heading).font(.headline).lineLimit(3)
                            if item.failed == true { Text("Failed").foregroundStyle(Palette.warn) }
                            if item.kind == "reply" { Text(String(item.body.prefix(320))).lineLimit(5) }
                            if let at = IDs.parseDate(item.at) { Text(at, format: .relative(presentation: .named)).font(.subheadline).foregroundStyle(Palette.muted) }
                        }
                        .padding(Metrics.margin)
                    }.panelRow()
                }
            } header: { if !output.isEmpty { ListHeading("Output and replies") } }
        } else {
            NoticeRow("To see changes and output, turn them on in Orbithread Settings under AI agents on \(pc.name).",
                      icon: "terminal").panelRow()
        }
    }

    private func steps(_ steps: [AgentSession.Step]) -> some View {
        Section {
            ForEach(steps.indices.reversed(), id: \.self) { i in
                VStack(alignment: .leading, spacing: 4) {
                    Text(steps[i].label).font(.headline)
                    if let text = steps[i].text { Text(text) }
                    if let at = IDs.parseDate(steps[i].at) { Text(at, format: .relative(presentation: .named)).font(.subheadline).foregroundStyle(Palette.muted) }
                }
                .padding(Metrics.margin).panelRow()
            }
        } header: { ListHeading("Steps") }
    }
}

/// Keep draft edits local to the composer. Grouping file changes and output doesn't depend on the text being typed.
private struct SessionSummary: View {
    @EnvironmentObject private var store: Store
    let pc: PairedAgent
    let page: SessionPage
    let model: SessionDetail

    var body: some View {
        let id = page.session.id
        let draft = store.agentDrafts[pc.id, id]
        let text = Binding(get: { store.agentDrafts[pc.id, id].text },
                           set: { store.agentDrafts[pc.id, id] = SessionDraft(text: $0) })
        VStack(alignment: .leading, spacing: 12) {
            Text("\(page.session.status.rawValue) on \(pc.name)").font(.headline)
            if let branch = page.session.branch, !branch.isEmpty {
                Label(branch, systemImage: "arrow.triangle.branch")
                    .font(.subheadline.monospaced()).foregroundStyle(Palette.muted)
                    .textSelection(.enabled)
            }
            if let detail = page.session.detail { Text(detail) }
            if let hint = page.talk?.hint(pc: pc.name) {
                Text(hint).font(.subheadline).foregroundStyle(Palette.muted)
            }
            if draft.previous != nil && !model.busy {
                Text("No confirmation from \(pc.name). Check your messages before you send again.")
                    .font(.subheadline).foregroundStyle(Palette.warn)
            }
            if page.talk?.can == true {
                TextField("Write to this session", text: text, axis: .vertical)
                    .lineLimit(2...6)
                    .padding(12)
                    .background(Palette.raised, in: .rect(cornerRadius: Metrics.tileRadius))
                let problem = SessionMessage.problem(draft.text)
                if !draft.text.isEmpty, let problem {
                    Text(problem).font(.subheadline).foregroundStyle(Palette.warn)
                }
                AnswerButton(page.talk?.how == "resume" ? "Continue in background" : "Send message", tone: .main) {
                    model.change(store, pc: pc)
                }
                .disabled(problem != nil)
            }
            if model.busy {
                ProgressView(page.talk?.ask == true ? "Waiting for \(pc.name)…" : "Updating session…")
            }
        }
        .disabled(model.busy || model.error != nil)
        .padding(Metrics.margin)
        .panelRow()
    }
}

private struct SessionReader: View {
    let title: String
    let items: [SessionContent]

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                ForEach(items) { item in
                    if let at = IDs.parseDate(item.at) {
                        Text(at.formatted()).font(.subheadline).foregroundStyle(Palette.muted).padding(.vertical, 12)
                    }
                    let blocks = item.blocks
                    ForEach(blocks.indices, id: \.self) { i in
                        let block = blocks[i]
                        Text(verbatim: block.display)
                            .font(item.kind == "reply" ? .body : .callout.monospaced())
                            .foregroundStyle(block.style == .hunk ? Palette.muted : Palette.text)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(tint(block.style))
                            .textSelection(.enabled)
                    }
                    if let cut = item.cut, cut > 0 { Text("\(cut) characters omitted.").foregroundStyle(Palette.muted) }
                }
            }
            .padding(Metrics.margin)
        }
        .background(Palette.page)
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
    }

    private func tint(_ style: SessionContent.Block.Style) -> Color {
        switch style {
        case .added: return Palette.live.opacity(0.16)
        case .removed: return Palette.warn.opacity(0.16)
        default: return .clear
        }
    }
}
