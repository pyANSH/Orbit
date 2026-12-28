// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Edits a note's whole text (Markdown, front matter included) and saves it with the version it started from. What is
/// written is kept on this iPhone until it is saved or discarded (NoteDrafts).
struct NoteEditor: View {
    @EnvironmentObject private var store: Store
    @Environment(NotesModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    let note: VaultNote
    let saved: (VaultNote) -> Void
    private let drafts = NoteDrafts.shared
    @State private var editor = MarkdownEditor.Editing()
    @State private var text: String
    /// The version the text started from: the note's, or an earlier one when a draft goes on.
    @State private var base: String
    @State private var uploading = false
    @State private var saving = false
    @State private var error: String?
    @State private var conflict = false
    @State private var confirmDiscard = false

    init(note: VaultNote, saved: @escaping (VaultNote) -> Void) {
        self.note = note
        self.saved = saved
        let d = NoteDrafts.shared.draft(note.path)
        _text = State(initialValue: d?.text ?? note.text)
        _base = State(initialValue: d?.base ?? note.hash ?? "")
    }

    private var dirty: Bool { note.content == nil || text != note.text }

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 8) {
                if let error {
                    Label(error, systemImage: "exclamationmark.triangle").font(.subheadline).foregroundStyle(Palette.warn)
                }
                if conflict || note.content == nil {
                    Button("Save as a separate note") { save(copy: true) }.disabled(saving)
                }
                MarkdownEditor(text: $text, editor: editor, enabled: !saving)
                HStack(spacing: 4) {
                    NoteUploads(busy: $uploading, insert: editor.insert)
                    FormatBar(editor: editor)
                }.disabled(saving)
            }
            .padding(.horizontal)
            .navigationTitle(note.displayTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { if dirty { confirmDiscard = true } else { discard() } }
                        .disabled(saving || uploading)
                        .confirmationDialog("Discard your changes?", isPresented: $confirmDiscard, titleVisibility: .visible) {
                            Button("Discard changes", role: .destructive) { discard() }
                            Button("Keep editing", role: .cancel) {}
                        }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if saving {
                        ProgressView()
                    } else {
                        Button("Save") { save(copy: false) }.disabled(!dirty || uploading || note.content == nil)
                    }
                }
            }
            .task(id: text) {
                try? await Task.sleep(nanoseconds: 500_000_000) // typing: keep it once it pauses
                if !Task.isCancelled { keep() }
            }
            .onChange(of: scenePhase) { _, p in if p != .active { keep() } }
            .onDisappear { keep() } // closed from outside: a notification or a link opened another page
            .interactiveDismissDisabled(dirty || saving || uploading)
        }
    }

    private func keep() {
        guard !saving else { return }
        guard dirty else { return drafts.remove(note.path) }
        do {
            try drafts.put(NoteDraft(path: note.path, base: base, text: text, at: Date()))
        } catch {
            self.error = "This iPhone couldn’t keep a copy of your changes. Save before you leave Orbithread."
        }
    }

    private func discard() {
        saving = true // the pending keep() must not bring it back
        drafts.remove(note.path)
        dismiss()
    }

    private func save(copy: Bool) {
        keep()
        saving = true
        Task {
            do {
                if copy {
                    let to = try await model.saveCopy(note.path, content: text)
                    store.toast = "Saved as \(to.split(separator: "/").last.map { String($0.dropLast(3)) } ?? to)"
                } else {
                    saved(try await model.save(note.path, content: text, ifHash: base))
                    store.toast = "Saved on this iPhone"
                }
                drafts.remove(note.path)
                dismiss() // still `saving`: nothing is kept again on the way out
            } catch {
                conflict = (error as? APIError)?.status == 409
                self.error = conflict ? "This note changed on another device since you opened it. Your text is kept on this iPhone."
                    : model.text(error)
                saving = false
            }
        }
    }
}
