// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct CollectionsPage: View {
    @Environment(NotesModel.self) private var model
    let kind: VaultCollectionKind
    @State private var items: [VaultCollection]?
    @State private var error: String?
    @State private var attempt = 0

    var body: some View {
        List {
            if let error {
                NoticeRow(error + " You can still read saved notes in All notes and files.").panelRow()
                Button("Try again") { attempt += 1 }
            } else if let items {
                if items.isEmpty {
                    ContentUnavailableView(kind == .databases ? "No databases yet" : "No bases yet",
                                           systemImage: kind == .databases ? "tablecells" : "rectangle.3.group")
                        .listRowBackground(Color.clear)
                }
                ForEach(items) { item in
                    NotesLink(route: .collection(kind, item)) {
                        RowLabel(item.label, icon: kind == .databases ? "tablecells" : "rectangle.3.group",
                                 detail: item.detail) { RowChevron() }
                    }.panelRow()
                }
            } else {
                WaitingRow(kind == .databases ? "Looking for databases…" : "Looking for bases…").panelRow()
            }
        }
        .panelList()
        .navigationTitle(kind == .databases ? "Databases" : "Bases")
        .task(id: attempt) { await read() }
        .refreshable { await read() }
    }

    private func read() async {
        error = nil
        do {
            let result = try await model.client().vaultCollections(kind)
            if !Task.isCancelled { items = result }
        } catch { if !Task.isCancelled { self.error = model.text(error) } }
    }
}

struct CollectionPage: View {
    @Environment(NotesModel.self) private var model
    let kind: VaultCollectionKind
    let item: VaultCollection
    @State private var filter = ""
    @State private var view = 0
    @State private var views = [VaultCollection.Field]()
    @State private var rows: [VaultRow]?
    @State private var result: VaultBase?
    @State private var error: String?
    @State private var attempt = 0

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 12) {
                if views.count > 1 {
                    Picker("View", selection: $view) {
                        ForEach(views.indices, id: \.self) { i in Text(views[i].label).tag(i) }
                    }
                    .pickerStyle(.menu)
                    .buttonStyle(PillButtonStyle())
                }
                if let error {
                    Panel {
                        NoticeRow(error)
                        Button("Try again") { attempt += 1 }.buttonStyle(PillButtonStyle())
                            .padding(.horizontal, Metrics.margin).padding(.bottom, 8)
                    }
                } else if let rows {
                    if let issue = result?.issues.first {
                        NoticeRow("Couldn't evaluate \(issue.expr ?? "an expression"). \(issue.error)")
                    }
                    if rows.isEmpty {
                        if filter.isEmpty { ContentUnavailableView("No rows yet", systemImage: "tablecells") }
                        else { ContentUnavailableView.search(text: filter) }
                    } else if let result {
                        if let total = result.total, total > rows.count {
                            Text("Showing \(rows.count) of \(total) notes").foregroundStyle(.secondary)
                        }
                        BaseRows(result: result)
                    } else {
                        ForEach(rows) { row in
                            NotesLink(route: .note(row.path)) {
                                Panel {
                                    RowLabel(row.label, icon: "note.text", detail: row.details(item.fields ?? [])) { RowChevron() }
                                }
                            }
                        }
                    }
                } else { WaitingRow("Reading rows…") }
            }.padding(Metrics.margin)
        }
        .background(Palette.page)
        .navigationTitle(item.label)
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $filter, prompt: "Filter rows")
        .task(id: "\(attempt)/\(view)/\(filter)") { await read() }
        .refreshable { await read() }
    }

    private func read() async {
        error = nil
        do {
            if !filter.isEmpty { try await Task.sleep(for: .milliseconds(250)) }
            try Task.checkCancellation()
            rows = nil
            let client = try model.client()
            if kind == .databases {
                let found = try await client.vaultQuery(item.path, text: filter)
                try Task.checkCancellation()
                rows = found
            } else {
                let base = try await client.vaultBase(item.path, view: view, text: filter)
                try Task.checkCancellation()
                result = base
                views = base.views.isEmpty ? item.views ?? [] : base.views
                rows = base.rows
            }
        } catch { if !Task.isCancelled { self.error = model.text(error) } }
    }
}

private struct BaseRows: View {
    let result: VaultBase
    @ScaledMetric private var width: CGFloat = 160

    var body: some View {
        let sections = result.sections
        let columns = result.shown
        switch result.view?.type {
        case "board":
            ScrollView(.horizontal) {
                LazyHStack(alignment: .top, spacing: 12) {
                    ForEach(sections.indices, id: \.self) { i in
                        LazyVStack(alignment: .leading, spacing: 8) {
                            heading(sections[i].label)
                            ForEach(sections[i].rows) { card($0, columns: columns) }
                        }.frame(width: max(240, width))
                    }
                }
            }
        case "cards":
            LazyVGrid(columns: [GridItem(.adaptive(minimum: width), spacing: 8)], alignment: .leading, spacing: 8) {
                ForEach(result.rows) { card($0, columns: columns) }
            }
        case "calendar":
            ForEach(sections.indices, id: \.self) { i in
                heading(sections[i].label)
                ForEach(sections[i].rows) { card($0, columns: columns) }
            }
        default:
            ScrollView(.horizontal) {
                LazyVStack(alignment: .leading, spacing: 8) {
                    HStack(spacing: 8) {
                        cell("Name")
                        ForEach(columns) { cell($0.label) }
                    }
                    .font(.subheadline.weight(.semibold))
                    .padding(12)
                    .card(radius: Metrics.tileRadius)
                    ForEach(sections.indices, id: \.self) { i in
                        heading(sections[i].label)
                        ForEach(sections[i].rows) { row in
                            NotesLink(route: .note(row.path)) {
                                HStack(alignment: .firstTextBaseline, spacing: 8) {
                                    cell(row.label).fontWeight(.medium)
                                    ForEach(columns) { column in
                                        let value = column.text(row.value(column.id))
                                        cell(value).foregroundStyle(Palette.muted)
                                            .accessibilityLabel(column.label)
                                            .accessibilityValue(value)
                                            .accessibilityHidden(value.isEmpty)
                                    }
                                }
                                .multilineTextAlignment(.leading)
                                .padding(.horizontal, 12)
                                .frame(minHeight: 44).contentShape(.rect)
                                .accessibilityElement(children: .combine)
                            }
                            Divider()
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder private func heading(_ label: String) -> some View {
        if !label.isEmpty { Text(label).font(.headline).accessibilityAddTraits(.isHeader) }
    }

    private func cell(_ text: String) -> some View {
        Text(text).frame(width: width, alignment: .leading)
    }

    private func card(_ row: VaultRow, columns: [VaultBase.Column]) -> some View {
        NotesLink(route: .note(row.path)) {
            Panel {
                VStack(alignment: .leading, spacing: 4) {
                    Text(row.label).font(.headline)
                    ForEach(columns) { column in
                        let value = column.text(row.value(column.id))
                        if !value.isEmpty {
                            Text("\(column.label): \(value)").font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                }
                .multilineTextAlignment(.leading)
                .padding(12)
                .frame(minHeight: 44, alignment: .leading)
            }.contentShape(.rect)
        }
    }
}
