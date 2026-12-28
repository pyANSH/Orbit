// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

struct MarkdownEditor: UIViewRepresentable {
    @Binding var text: String
    let editor: Editing
    let enabled: Bool

    @MainActor
    final class Editing: NSObject, UITextViewDelegate {
        weak var view: UITextView?
        var update: ((String) -> Void)?

        func textViewDidChange(_ textView: UITextView) { update?(textView.text) }

        func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
            guard text == "\n", textView.markedTextRange == nil, textView.undoManager?.isUndoing != true, textView.undoManager?.isRedoing != true,
                  let edit = NoteEdit.enter(in: textView.text, selection: range) else { return true }
            apply(edit)
            return false
        }

        func format(_ command: NoteEdit.Command) {
            guard let view, let edit = NoteEdit.format(command, in: view.text, selection: view.selectedRange) else { return }
            apply(edit)
        }

        func insert(_ link: String) {
            guard let view else { return }
            apply(.insert(link, at: NSRange(location: NSMaxRange(view.selectedRange), length: 0)))
        }

        private func apply(_ edit: NoteEdit) {
            guard let view, let start = view.position(from: view.beginningOfDocument, offset: edit.range.location),
                  let end = view.position(from: start, offset: edit.range.length),
                  let range = view.textRange(from: start, to: end) else { return }
            view.replace(range, withText: edit.replacement)
            view.selectedRange = edit.selection
            view.scrollRangeToVisible(edit.selection)
            update?(view.text)
        }
    }

    func makeUIView(context: Context) -> UITextView {
        let view = UITextView()
        view.text = text
        view.accessibilityLabel = "Note text"
        view.font = .preferredFont(forTextStyle: .body)
        view.adjustsFontForContentSizeCategory = true
        view.delegate = editor
        editor.view = view
        return view
    }

    func updateUIView(_ view: UITextView, context: Context) {
        editor.update = { text = $0 }
        view.isEditable = enabled
    }
}

struct FormatBar: View {
    let editor: MarkdownEditor.Editing

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                key(.heading, "Heading", "textformat.size")
                key(.list, "List item", "list.bullet")
                key(.todo, "To-do", "checklist")
                key(.bold, "Bold", "bold")
                key(.italic, "Italic", "italic")
                key(.link, "Link to a note", "link")
                key(.tag, "Tag", "number")
                key(.code, "Code", "chevron.left.forwardslash.chevron.right")
            }
        }
    }

    private func key(_ command: NoteEdit.Command, _ label: String, _ symbol: String) -> some View {
        Button { editor.format(command) } label: {
            Image(systemName: symbol).frame(minWidth: 44, minHeight: 44).contentShape(.rect)
        }.accessibilityLabel(label)
    }
}
