// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The tab can be closed while edits wait. Resume on foreground, including after an app restart.
struct NotesSyncModifier: ViewModifier {
    @Environment(\.scenePhase) private var phase
    @EnvironmentObject private var store: Store
    let model: NotesModel
    /// Counts what the PCs said about their notes. A burst of changes is one sync.
    @State private var changes = 0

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
        .onReceive(store.live.events) { update in
            switch update.event.kind {
            case .vault: if update.pc == model.pcId { changes += 1 }
            case .hello: if model.pending > 0 { changes += 1 } // a PC is back: send what waited for it
            default: break
            }
        }
        .task(id: changes) {
            guard changes > 0 else { return }
            do { try await Task.sleep(for: .seconds(1)) } catch { return }
            guard phase == .active, Features.isOn("notes"), !store.orbitOff else { return }
            model.requestSync()
        }
    }
}

struct NoteRecovery: View {
    @Environment(NotesModel.self) private var model
    @EnvironmentObject private var store: Store
    @State private var item: NoteDraft?

    var body: some View {
        if !model.drafts.isEmpty || !model.detached.isEmpty || !model.recovery.isEmpty {
            Section {
                ForEach(model.drafts, id: \.path) { draft in
                    Button { item = draft } label: {
                        RowLabel(draft.path, icon: "square.and.pencil", detail: "Continue editing") { RowChevron() }
                    }.panelRow()
                }
                ForEach(model.recovery) { file in
                    if file.notePath != nil {
                        Button {
                            do { UIPasteboard.general.string = try model.disk.recoveredText(file); store.toast = "Copied" }
                            catch { store.toast = model.text(error) }
                        } label: {
                            RowLabel(file.title, icon: "doc.on.doc", detail: "Duplicate note. Copy saved text")
                        }.panelRow()
                    } else {
                        NoticeRow(file.title + ". Orbithread kept the original file on this iPhone.").panelRow()
                    }
                }
                ForEach(model.detached, id: \.id) { slot in
                    Button {
                        do { UIPasteboard.general.string = try model.disk.read(slot.id).note.text; store.toast = "Copied" }
                        catch { store.toast = model.text(error) }
                    } label: {
                        RowLabel(slot.entry.path, icon: "doc.on.doc", detail: slot.peers.isEmpty ? "Note changed. Copy unsent text" : "PC unpaired. Copy unsent text") { EmptyView() }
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
