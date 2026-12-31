// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// One replacement, in the UTF-16 coordinates used by UITextView.
struct NoteEdit {
    let range: NSRange
    let replacement: String
    let selection: NSRange

    enum Command: CaseIterable {
        case heading, list, todo, bold, italic, link, tag, code
    }

    private static func valid(_ range: NSRange, in text: String) -> Bool {
        guard range.location >= 0, range.length >= 0, range.location <= text.utf16.count,
              range.length <= text.utf16.count - range.location else { return false }
        return [range.location, NSMaxRange(range)].allSatisfy {
            String.Index(text.utf16.index(text.utf16.startIndex, offsetBy: $0), within: text) != nil
        }
    }

    static func format(_ command: Command, in text: String, selection: NSRange) -> NoteEdit? {
        guard valid(selection, in: text) else { return nil }
        let source = text as NSString
        func wrap(_ open: String, _ close: String) -> NoteEdit {
            let left = open.utf16.count, right = close.utf16.count
            let before = selection.location - left
            let after = NSMaxRange(selection)
            let selected = source.substring(with: selection)
            if before >= 0, after + right <= source.length,
               source.substring(with: NSRange(location: before, length: left)) == open,
               source.substring(with: NSRange(location: after, length: right)) == close {
                return NoteEdit(range: NSRange(location: before, length: left + selection.length + right), replacement: selected,
                                selection: NSRange(location: before, length: selection.length))
            }
            return NoteEdit(range: selection, replacement: open + selected + close,
                            selection: NSRange(location: selection.location + left, length: selection.length))
        }
        let prefix: String
        switch command {
        case .bold: return wrap("**", "**")
        case .italic: return wrap("*", "*")
        case .link: return wrap("[[", "]]")
        case .tag: return wrap("#", "")
        case .code: return wrap("`", "`")
        case .heading: prefix = "# "
        case .list: prefix = "- "
        case .todo: prefix = "- [ ] "
        }
        let range = source.lineRange(for: selection)
        var rows = (source.substring(with: range) as NSString).components(separatedBy: "\n")
        let count = rows.count - (rows.count > 1 && rows.last == "" ? 1 : 0)
        var start = selection.location, end = NSMaxRange(selection), position = range.location
        for i in 0..<count {
            let line = rows[i]
            let indent = String(line.prefix { $0 == " " || $0 == "\t" })
            let rest = String(line.dropFirst(indent.count))
            let old = ["- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ ", "# ", "## ", "### "].first(where: rest.hasPrefix) ?? ""
            let mark = old == prefix ? "" : prefix
            rows[i] = indent + mark + rest.dropFirst(old.count)
            let at = position + indent.utf16.count
            func shifted(_ offset: Int) -> Int {
                offset < at ? offset : max(at, offset - old.utf16.count) + mark.utf16.count
            }
            start = shifted(start)
            end = shifted(end)
            position += rows[i].utf16.count + 1
        }
        return NoteEdit(range: range, replacement: rows.joined(separator: "\n"), selection: NSRange(location: start, length: end - start))
    }

    static func enter(in text: String, selection: NSRange) -> NoteEdit? {
        guard selection.length == 0, valid(selection, in: text) else { return nil }
        let source = text as NSString
        let range = source.lineRange(for: selection)
        let line = source.substring(with: range).trimmingCharacters(in: .newlines)
        guard let item = Markdown.itemOf(line), selection.location >= range.location + item.textStart else { return nil }
        let task = Markdown.taskOf(item.text + " ")
        if (task?.text ?? item.text).isEmpty {
            return NoteEdit(range: NSRange(location: range.location, length: line.utf16.count), replacement: "",
                            selection: NSRange(location: range.location, length: 0))
        }
        let indent = line.prefix(while: \.isWhitespace)
        var marker = item.marker
        if let n = Int(marker.dropLast()) { marker = String(n + 1) + marker.suffix(1) }
        let added = "\n" + indent + marker + (task == nil ? " " : " [ ] ")
        return NoteEdit.insert(String(added), at: selection)
    }

    static func insert(_ text: String, at selection: NSRange) -> NoteEdit {
        NoteEdit(range: selection, replacement: text, selection: NSRange(location: selection.location + text.utf16.count, length: 0))
    }
}
