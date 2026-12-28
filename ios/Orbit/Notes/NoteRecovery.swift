// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The tab can be closed while edits wait. Resume on foreground, including after an app restart.
struct NotesSyncModifier: ViewModifier {
    @Environment(\.scenePhase) private var phase
    @EnvironmentObject private var store: Store
    let model: NotesModel

    func body(content: Content) -> some View {
        content.task(id: "\(phase)-\(Features.isOn("notes"))-\(store.agents.map(\.id))") {
            guard phase == .active, Features.isOn("notes"), !store.orbitOff else {
                model.again = false
                model.syncTask?.cancel()
                return
            }
            model.attach(store)
            if model.syncTask?.isCancelled == true { await model.syncTask?.value }
            await model.load()
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(30)) } catch { return }
                if model.pending > 0 || model.error != nil { await model.load() }
            }
        }
    }
}

struct NoteRecovery: View {
    @Environment(NotesModel.self) private var model
    @EnvironmentObject private var store: Store
    @State private var item: NoteDraft?

    var body: some View {
        if !model.drafts.isEmpty || !model.detached.isEmpty {
            Section {
                ForEach(model.drafts, id: \.path) { draft in
                    Button { item = draft } label: {
                        RowLabel(draft.path, icon: "square.and.pencil", detail: "Continue editing") { RowChevron() }
                    }.panelRow()
                }
                ForEach(model.detached, id: \.id) { slot in
                    Button {
                        do { UIPasteboard.general.string = try model.disk.read(slot.id).note.text; store.toast = "Copied" }
                        catch { store.toast = model.text(error) }
                    } label: {
                        RowLabel(slot.entry.path, icon: "doc.on.doc", detail: "PC unpaired. Copy unsent text") { EmptyView() }
                    }.panelRow()
                }
            } header: { ListHeading("On this iPhone") }
            .sheet(item: $item, onDismiss: { model.publish() }) { draft in
                NoteEditor(note: (try? model.local(draft.path)?.note) ?? VaultNote(path: draft.path), saved: { _ in })
            }
        }
    }
}

extension NoteDraft: Identifiable {
    var id: String { path }
}
