// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// A note's Markdown blocks as SwiftUI text. Links carry an orbit-note: / orbit-tag: URL for notes and tags; the
/// view around it decides what a tap does (OpenURLAction). To-dos call `toggle` with their index.
struct MarkdownView: View {
    let blocks: [MdBlock]
    var toggle: ((Int) -> Void)?
    /// A picture of the vault in the text (target as written, caption, Obsidian embed); nil shows it as a link.
    var image: ((String, String, Bool) -> AnyView)?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            let taskIndex = toggle == nil ? [:] : Self.taskIndexes(blocks)
            ForEach(blocks.indices, id: \.self) { i in
                block(blocks[i], task: taskIndex[i])
            }
        }
        .textSelection(.enabled)
        .padding(.vertical, 4)
    }

    @ViewBuilder
    private func block(_ b: MdBlock, task: Int?) -> some View {
        switch b {
        case .heading(let level, let spans):
            Text(Self.text(spans)).font(level == 1 ? .title2.bold() : level == 2 ? .title3.bold() : level == 3 ? .headline : .subheadline.bold())
                .padding(.top, 4)
        case .paragraph(let spans):
            Text(Self.text(spans))
        case .item(let depth, let marker, let checked, let spans):
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                if let checked {
                    let symbol = checked ? "checkmark.square.fill" : "square"
                    if let task, let toggle {
                        Button { toggle(task) } label: {
                            Image(systemName: symbol).frame(minWidth: 44, minHeight: 44).contentShape(.rect)
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(checked ? "Mark incomplete" : "Mark complete")
                    } else {
                        Image(systemName: symbol).accessibilityLabel(checked ? "Done" : "To do")
                    }
                } else {
                    Text(marker).foregroundStyle(.secondary)
                }
                Text(Self.text(spans)).strikethrough(checked == true).foregroundStyle(checked == true ? .secondary : .primary)
            }
            .padding(.leading, CGFloat(depth) * 16)
        case .quote(let spans):
            HStack(spacing: 8) {
                RoundedRectangle(cornerRadius: 1).fill(.secondary).frame(width: 3)
                Text(Self.text(spans)).foregroundStyle(.secondary)
            }
        case .code(let code):
            ScrollView(.horizontal, showsIndicators: false) {
                Text(code).font(.system(.footnote, design: .monospaced)).padding(8)
            }
            .background(Color.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
        case .table(let rows):
            ScrollView(.horizontal, showsIndicators: false) {
                Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 6) {
                    ForEach(Array(rows.enumerated()), id: \.offset) { r, cells in
                        GridRow {
                            ForEach(Array(cells.enumerated()), id: \.offset) { _, c in
                                Text(Self.text(c)).fontWeight(r == 0 ? .semibold : .regular)
                            }
                        }
                        if r == 0 { Divider() }
                    }
                }
            }
        case .rule:
            Divider()
        case .image(let target, let alt, let wiki):
            if let image {
                image(target, alt, wiki)
            } else {
                Label {
                    Text(Self.text([MdSpan(text: alt.isEmpty ? target : alt, link: .picture(target: target, alt: alt, wiki: wiki))]))
                } icon: { Image(systemName: "photo") }
            }
        }
    }

    /// For each to-do block, its number among the to-dos (what `Markdown.toggleTask` counts).
    static func taskIndexes(_ blocks: [MdBlock]) -> [Int: Int] {
        var out: [Int: Int] = [:]
        var n = 0
        for (i, b) in blocks.enumerated() {
            if case .item(_, _, let checked, _) = b, checked != nil {
                out[i] = n
                n += 1
            }
        }
        return out
    }

    static func text(_ spans: [MdSpan]) -> AttributedString {
        var out = AttributedString()
        for s in spans {
            var a = AttributedString(s.text)
            var intent: InlinePresentationIntent = []
            if s.bold { intent.insert(.stronglyEmphasized) }
            if s.italic { intent.insert(.emphasized) }
            if s.strike { intent.insert(.strikethrough) }
            if s.code { intent.insert(.code) }
            if !intent.isEmpty { a.inlinePresentationIntent = intent }
            if let l = s.link, let u = url(l) { a.link = u }
            out += a
        }
        return out
    }

    private static let notePrefix = "orbit-note:"
    private static let tagPrefix = "orbit-tag:"
    private static let picturePrefix = "orbit-picture:"
    private static let embedPrefix = "orbit-embed:" // ![[name.png]]: found by name too

    static func url(_ t: MdTarget) -> URL? {
        let any = CharacterSet.alphanumerics
        switch t {
        case .url(let s): return URL(string: s)
        case .note(let n): return n.addingPercentEncoding(withAllowedCharacters: any).flatMap { URL(string: notePrefix + $0) }
        case .tag(let n): return n.addingPercentEncoding(withAllowedCharacters: any).flatMap { URL(string: tagPrefix + $0) }
        case .picture(let n, _, let wiki):
            return n.addingPercentEncoding(withAllowedCharacters: any).flatMap { URL(string: (wiki ? embedPrefix : picturePrefix) + $0) }
        }
    }

    /// What a tapped link points at: a note, a picture, a tag, or a web or mail link (only those).
    static func target(of url: URL) -> MdTarget? {
        let s = url.absoluteString
        if s.hasPrefix(notePrefix) { return String(s.dropFirst(notePrefix.count)).removingPercentEncoding.map { .note($0) } }
        if s.hasPrefix(tagPrefix) { return String(s.dropFirst(tagPrefix.count)).removingPercentEncoding.map { .tag($0) } }
        for (prefix, wiki) in [(picturePrefix, false), (embedPrefix, true)] where s.hasPrefix(prefix) {
            return String(s.dropFirst(prefix.count)).removingPercentEncoding.map { .picture(target: $0, alt: "", wiki: wiki) }
        }
        if let scheme = url.scheme?.lowercased(), ["http", "https", "mailto"].contains(scheme) { return .url(s) }
        return nil
    }
}
