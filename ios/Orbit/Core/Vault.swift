// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Orbit Notes (docs/NOTES.md): a PC's vault of Markdown notes, files and databases, read and written through
// `/api/vault/…` with this iPhone's token (the PC must allow "files" for it). Every paired PC holds the same vault
// (they sync), so any one of them serves it. Foundation only, like the rest of Orbit/Core.

/// Any JSON value: a note's properties (front matter) are free-form.
enum JSONValue: Codable, Hashable {
    case string(String)
    case number(Double)
    case bool(Bool)
    case array([JSONValue])
    case object([String: JSONValue])
    case null

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() {
            self = .null
        } else if let b = try? c.decode(Bool.self) {
            self = .bool(b)
        } else if let n = try? c.decode(Double.self) {
            self = .number(n)
        } else if let s = try? c.decode(String.self) {
            self = .string(s)
        } else if let a = try? c.decode([JSONValue].self) {
            self = .array(a)
        } else {
            self = .object(try c.decode([String: JSONValue].self))
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .string(let s): try c.encode(s)
        case .number(let n): try c.encode(n)
        case .bool(let b): try c.encode(b)
        case .array(let a): try c.encode(a)
        case .object(let o): try c.encode(o)
        case .null: try c.encodeNil()
        }
    }
}

struct VaultEntry: Codable, Hashable, Identifiable {
    var path: String
    var kind: String? // note | file | folder
    var checklist: ChecklistInfo? = nil
    var size: Int64?
    var mtime: Int64? // milliseconds since 1970
    var title: String?
    var tags: [String]?

    var id: String { path }
    var name: String { path.split(separator: "/").last.map(String.init) ?? path }
    var parent: String { path.lastIndex(of: "/").map { String(path[..<$0]) } ?? "" }
    var isNote: Bool { kind == "note" }
    var isFolder: Bool { kind == "folder" }
    var label: String {
        if isNote, let t = title, !t.trimmingCharacters(in: .whitespaces).isEmpty { return t }
        return name
    }
}

struct VaultTree: Decodable {
    let entries: [VaultEntry]
    let complete: Bool

    private enum CodingKeys: CodingKey { case entries }
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let raw = try container.nestedUnkeyedContainer(forKey: .entries)
        entries = try container.list(VaultEntry.self, .entries)
        complete = raw.count == entries.count && entries.allSatisfy { $0.kind != nil && !$0.path.isEmpty }
    }
}

struct VaultLink: Codable, Hashable {
    var target: String
    var path: String?
}

struct VaultRef: Codable, Hashable {
    var path: String
    var title: String?
}

struct VaultNote: Codable, Hashable {
    var path: String
    var title: String?
    var content: String?
    var props: [String: JSONValue]?
    var propOrder: [String]?
    var tags: [String]?
    var links: [VaultLink]?
    var backlinks: [VaultRef]?
    var hash: String?
    var size: Int64?
    var mtime: Int64?

    var text: String { content ?? "" }
    var name: String { path.split(separator: "/").last.map(String.init) ?? path }
    var displayTitle: String {
        if let t = title, !t.trimmingCharacters(in: .whitespaces).isEmpty { return t }
        return name.hasSuffix(".md") ? String(name.dropLast(3)) : name
    }
    /// Properties in the note's own order, then any the order doesn't name.
    var orderedProps: [(String, JSONValue)] {
        let p = props ?? [:]
        let order = (propOrder ?? []).filter { p[$0] != nil }
        let rest = p.keys.filter { !order.contains($0) }.sorted()
        return (order + rest).compactMap { k in p[k].map { (k, $0) } }
    }
}

struct VaultHit: Codable, Hashable, Identifiable {
    var path: String
    var kind: String?
    var title: String?
    var score: Double?
    var snippet: String?
    var tags: [String]?
    var mtime: Int64?

    var id: String { path }
    var isNote: Bool { (kind ?? "note") == "note" }
    var label: String {
        if let t = title, !t.trimmingCharacters(in: .whitespaces).isEmpty { return t }
        return path.split(separator: "/").last.map(String.init) ?? path
    }
}

struct VaultHits: Decodable {
    var hits: Lenient<VaultHit>?
}

struct VaultWriteRequest: Codable {
    var content: String
    var ifHash: String
}

struct VaultAppendRequest: Codable {
    var text: String
}

/// `POST /api/vault/query` (docs/NOTES.md 2): a folder's notes with their properties (Meetings reads its database so).
struct VaultQueryRequest: Codable {
    var text: String? = nil
    var path: String
    var limit: Int
}

struct VaultRow: Codable, Hashable {
    var values: [String: JSONValue]? = nil
    var path: String
    var title: String?
    var props: [String: JSONValue]?
    var mtime: Int64?
}

struct VaultQueryResult: Decodable {
    var rows: Lenient<VaultRow>?
}

struct VaultMoveRequest: Codable {
    var from: String
    var to: String
}

enum Vault {
    static let inbox = "Inbox"
    /// `ifHash` for a note that must not exist yet.
    static let ifNew = "new"

    /// Where a quick capture goes: `Inbox/2026-11-14.md` (this iPhone's local date).
    static func inboxPath(_ day: Date, calendar: Calendar = .current) -> String {
        let c = calendar.dateComponents([.year, .month, .day], from: day)
        return inbox + "/" + String(format: "%04d-%02d-%02d.md", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    /// A capture line: "- 09:41 text" (more lines indented under it).
    static func captureLine(_ text: String, time: String) -> String {
        let lines = text.trimmingCharacters(in: .whitespacesAndNewlines).components(separatedBy: "\n")
        return "- \(time) " + lines[0] + lines.dropFirst().map { "\n  \($0)" }.joined()
    }

    /// What to tell the user for an error answer from the vault API (the same wording as on Android).
    static func errorText(_ status: Int, _ message: String, pc: String) -> String {
        let m = message.lowercased()
        switch status {
        case 403 where m.contains("files") || m.contains("forbidden") || m.contains("permission"):
            return "\(pc) doesn't share notes with this iPhone. On \(pc): Orbithread → Settings → Paired devices → this iPhone → allow Files."
        case 404 where m.contains("not found"):
            return "Not found (deleted or moved?)"
        case 404, 405:
            return "Update Orbithread on \(pc) to use Notes."
        case 409:
            return "It changed on another device since you opened it. Your text is kept here: copy it, reload, and edit again."
        case 503:
            return message.isEmpty ? "\(pc) can't open its notes folder." : AgentClient.capitalized(message)
        default:
            return message.isEmpty ? "\(pc) answered with an error (\(status))." : AgentClient.capitalized(message)
        }
    }

    /// Entries directly inside `folder` ("" = the vault's top): folders first, then by name.
    static func children(_ entries: [VaultEntry], of folder: String) -> [VaultEntry] {
        entries.filter { $0.parent == folder }.sorted { a, b in
            if a.isFolder != b.isFolder { return a.isFolder }
            return a.label.localizedCaseInsensitiveCompare(b.label) == .orderedAscending
        }
    }

    /// A property value as text: lists joined with ", ", whole numbers without ".0".
    static func propText(_ v: JSONValue?) -> String {
        switch v {
        case .none, .some(.null): return ""
        case .some(.string(let s)): return s
        case .some(.bool(let b)): return b ? "yes" : "no"
        case .some(.number(let d)):
            if d == d.rounded(), abs(d) < 1e15 { return String(Int64(d)) }
            return String(d)
        case .some(.array(let a)): return a.map { propText($0) }.joined(separator: ", ")
        case .some(.object(let o)):
            let data = try? JSONEncoder().encode(o)
            return data.flatMap { String(data: $0, encoding: .utf8) } ?? ""
        }
    }

    static func isImage(_ path: String) -> Bool {
        let ext = path.split(separator: ".").last.map { $0.lowercased() } ?? ""
        return path.contains(".") && ["png", "jpg", "jpeg", "gif", "webp", "bmp", "avif", "heic"].contains(ext)
    }

    /// Where a picture or link written in the note `from` points, as vault paths to try in order (docs/NOTES.md 1 and 4):
    /// first relative to the note's folder (`./` and `../` allowed), then from the vault's root. `target` is the path
    /// as written with its %-escapes already decoded. A path that climbs out of the vault is never one; empty = none.
    static func candidates(from: String, target: String) -> [String] {
        let t = target.trimmingCharacters(in: .whitespaces).replacingOccurrences(of: "\\", with: "/")
        guard !t.isEmpty else { return [] }
        let dir = from.lastIndex(of: "/").map { String(from[..<$0]) } ?? ""
        let near = t.hasPrefix("/") || dir.isEmpty ? nil : normalize(dir + "/" + t)
        var out: [String] = []
        for p in [near, normalize(t)] { if let p, !p.isEmpty, !out.contains(p) { out.append(p) } }
        return out
    }

    /// `p` without `.`, `..` and empty parts; nil when a `..` would climb above the vault's root.
    static func normalize(_ p: String) -> String? {
        var out: [Substring] = []
        for s in p.split(separator: "/", omittingEmptySubsequences: false) {
            if s.isEmpty || s == "." { continue }
            if s == ".." {
                if out.isEmpty { return nil }
                out.removeLast()
            } else {
                out.append(s)
            }
        }
        return out.joined(separator: "/")
    }

    /// The vault path of a picture written in the note `from`, given the vault's `paths` (the folder list) and the
    /// note's `links` (resolved by the PC): next to the note, then from the root, in the vault's own spelling; a
    /// `![[name.png]]` also by name. Not found: the first place to try (it may be new); nil when out of the vault.
    static func picturePath(_ target: String, wiki: Bool, from: String, paths: [String], links: [VaultLink]) -> String? {
        let tries = candidates(from: from, target: target)
        for t in tries {
            if let p = paths.first(where: { $0.lowercased() == t.lowercased() }) { return p }
        }
        if wiki {
            if let p = Markdown.resolve(target, links: links) { return p }
            let name = "/" + target.lowercased()
            if let p = paths.first(where: { ("/" + $0.lowercased()).hasSuffix(name) }) { return p }
        }
        return tries.first
    }

    /// The vault path of a link to another note or file written in the note `from`: next to the note first, then
    /// from the root, then as the PC resolved it (wiki links by name).
    static func linkPath(_ target: String, from: String, paths: [String], links: [VaultLink]) -> String? {
        for t in candidates(from: from, target: target) {
            if let p = paths.first(where: { $0.lowercased() == t.lowercased() }) { return p }
        }
        return Markdown.resolve(target, links: links)
    }

    /// Windows device names the vault refuses as a name (also before an extension).
    private static let reserved: Set<String> = Set(["con", "prn", "aux", "nul", "conin$", "conout$"])
        .union((1...9).map { "com\($0)" }).union((1...9).map { "lpt\($0)" })

    /// A name typed for a new note or a rename, as the vault accepts it (docs/NOTES.md 3), or nil: no slashes,
    /// control or bidi characters, `<>:"|?*`, leading dot, trailing space or dot, or a Windows device name.
    static func cleanName(_ s: String) -> String? {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !t.isEmpty, t.count <= 200, !t.hasPrefix("."), !t.hasSuffix("."), !t.hasSuffix(" ") else { return nil }
        for u in t.unicodeScalars {
            if u.properties.generalCategory == .control || u.properties.generalCategory == .format { return nil }
            if "<>:\"|?*/\\".unicodeScalars.contains(u) { return nil }
        }
        let stem = t.split(separator: ".", maxSplits: 1).first.map { $0.trimmingCharacters(in: .whitespaces).lowercased() } ?? ""
        return reserved.contains(stem) ? nil : t
    }

    /// The path of a new note named `name` in `folder` ("" = top): `.md` is added when missing.
    static func notePath(_ name: String, in folder: String) -> String? {
        guard var n = cleanName(name) else { return nil }
        if !n.lowercased().hasSuffix(".md") { n += ".md" }
        return folder.isEmpty ? n : folder + "/" + n
    }

    /// Where a second version of the note at `path` goes: "Plan (iPhone).md", then "Plan (iPhone 2).md"…
    static func copyPath(_ path: String, _ n: Int) -> String {
        let base = path.lowercased().hasSuffix(".md") ? String(path.dropLast(3)) : path
        return base + (n < 2 ? " (iPhone).md" : " (iPhone \(n)).md")
    }
}

// MARK: Markdown

// A small, safe Markdown reader for showing notes (the same rules as Android's): the text becomes blocks of styled
// spans. Nothing is ever interpreted as HTML; links are only http(s)/mailto URLs, other notes ([[wiki links]],
// relative .md links) or tags.

enum MdTarget: Hashable {
    case url(String)
    /// A link to another note or file as written; resolve it with the note's `links`.
    case note(String)
    case tag(String)
    /// A picture of the vault: `![alt](path)` (`target` decoded, relative to the note: Vault.candidates) or
    /// Obsidian's `![[name.png]]` (`wiki`: also found by name). Web pictures are never one: they stay `.url`.
    case picture(target: String, alt: String, wiki: Bool)
}

struct MdSpan: Hashable {
    var text: String
    var bold = false
    var italic = false
    var strike = false
    var code = false
    var link: MdTarget?
}

enum MdBlock: Hashable {
    case heading(level: Int, spans: [MdSpan])
    case paragraph([MdSpan])
    /// A list item; marker "•" or "1."; checked non-nil for task items.
    case item(depth: Int, marker: String, checked: Bool?, spans: [MdSpan])
    case quote([MdSpan])
    case code(String)
    case table([[[MdSpan]]])
    case rule
    /// A picture of the vault written in a paragraph: shown in place (in a list, quote or table it stays a link).
    case image(target: String, alt: String, wiki: Bool)
}

enum Markdown {
    /// The lines of a text, "\r" removed from line ends.
    private static func lines(_ s: String) -> [String] {
        s.components(separatedBy: "\n").map { $0.hasSuffix("\r") ? String($0.dropLast()) : $0 }
    }

    /// The body of a note without its front matter (properties are shown on their own).
    static func body(_ content: String) -> String {
        let c = content.hasPrefix("\u{FEFF}") ? String(content.dropFirst()) : content
        guard c.hasPrefix("---\n") || c.hasPrefix("---\r\n") else { return content }
        let ls = lines(c)
        for i in 1..<ls.count where ls[i] == "---" || ls[i] == "..." {
            return ls[(i + 1)...].joined(separator: "\n")
        }
        return content
    }

    static func parse(_ content: String) -> [MdBlock] {
        let ls = lines(body(content))
        var out: [MdBlock] = []
        var para = ""
        func flush() {
            if !para.trimmingCharacters(in: .whitespaces).isEmpty {
                out.append(contentsOf: pictures(inline(para.trimmingCharacters(in: .whitespaces))))
            }
            para = ""
        }
        var i = 0
        while i < ls.count {
            let line = ls[i]
            let t = line.trimmingCharacters(in: .whitespaces)
            if let fence = fenceOf(t) {
                flush()
                var code: [String] = []
                i += 1
                while i < ls.count, !closes(ls[i], fence) {
                    code.append(ls[i])
                    i += 1
                }
                out.append(.code(code.joined(separator: "\n")))
            } else if t.isEmpty {
                flush()
            } else if isRule(line) {
                flush()
                out.append(.rule)
            } else if line.hasPrefix("#"), let h = headingOf(t) {
                flush()
                out.append(.heading(level: h.level, spans: inline(h.text)))
            } else if t.hasPrefix(">") {
                flush()
                var q = ""
                while i < ls.count, ls[i].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    if !q.isEmpty { q += " " }
                    q += String(ls[i].trimmingCharacters(in: .whitespaces).dropFirst()).trimmingCharacters(in: .whitespaces)
                    i += 1
                }
                out.append(.quote(inline(q)))
                continue
            } else if let m = itemOf(line) {
                flush()
                var text = m.text
                var checked: Bool?
                if let tk = taskOf(text) {
                    checked = tk.done
                    text = tk.text
                }
                let marker = m.marker.first?.isNumber == true
                    ? String(m.marker.dropLast()) + "." : "•"
                out.append(.item(depth: min(m.depth, 6), marker: marker, checked: checked, spans: inline(text)))
            } else if t.hasPrefix("|"), i + 1 < ls.count, isTableSep(ls[i + 1]) {
                flush()
                var rows = [cells(t)]
                i += 2
                while i < ls.count, ls[i].trimmingCharacters(in: .whitespaces).hasPrefix("|") {
                    rows.append(cells(ls[i].trimmingCharacters(in: .whitespaces)))
                    i += 1
                }
                out.append(.table(rows))
                continue
            } else {
                if !para.isEmpty { para += line.hasSuffix("  ") ? "\n" : " " }
                para += t
            }
            i += 1
        }
        flush()
        return out
    }

    /// A paragraph's spans, its pictures taken out as blocks of their own (the text around them stays paragraphs).
    static func pictures(_ spans: [MdSpan]) -> [MdBlock] {
        func picture(_ s: MdSpan) -> MdBlock? {
            if case .picture(let t, let a, let w)? = s.link { return .image(target: t, alt: a, wiki: w) }
            return nil
        }
        guard spans.contains(where: { picture($0) != nil }) else { return [.paragraph(spans)] }
        var out: [MdBlock] = []
        var run: [MdSpan] = []
        func text() {
            if run.contains(where: { !$0.text.trimmingCharacters(in: .whitespaces).isEmpty }) {
                run[0].text = String(run[0].text.drop { $0 == " " })
                while run[run.count - 1].text.hasSuffix(" ") { run[run.count - 1].text.removeLast() }
                out.append(.paragraph(run))
            }
            run = []
        }
        for s in spans {
            if let p = picture(s) {
                text()
                out.append(p)
            } else {
                run.append(s)
            }
        }
        text()
        return out
    }

    /// Task positions exclude front matter and fences, as in the reader.
    private static func taskBoxes(_ content: String) -> [(line: Int, box: Int, text: String, done: Bool)] {
        let all = lines(content)
        var i = max(0, all.count - lines(body(content)).count)
        var result = [(Int, Int, String, Bool)]()
        while i < all.count {
            let line = all[i]
            let t = line.trimmingCharacters(in: .whitespaces)
            if let fence = fenceOf(t) {
                i += 1
                while i < all.count, !closes(all[i], fence) { i += 1 }
            } else if !t.isEmpty, !isRule(line), let m = itemOf(line), let task = taskOf(m.text) {
                result.append((i, m.textStart + 1, task.text, task.done))
            }
            i += 1
        }
        return result
    }

    static func taskEdit(_ content: String, index: Int) -> (text: String, operation: VaultOperation)? {
        let tasks = taskBoxes(content)
        guard tasks.indices.contains(index) else { return nil }
        let task = tasks[index]
        var all = (content as NSString).components(separatedBy: "\n")
        var chars = Array(all[task.line])
        chars[task.box] = task.done ? " " : "x"
        all[task.line] = String(chars)
        return (all.joined(separator: "\n"), .task(task.text, done: !task.done))
    }

    static func toggleTask(_ content: String, index: Int) -> String? {
        taskEdit(content, index: index)?.text
    }

    static func setTask(_ content: String, text: String, done: Bool) -> String? {
        let matches = taskBoxes(content).enumerated().filter { $0.element.text == text }
        guard matches.count == 1, let match = matches.first else { return nil }
        return match.element.done == done ? content : toggleTask(content, index: match.offset)
    }

    /// `# Title` → (1, "Title"); nil when it isn't a heading (`#tag`, 7 or more #).
    static func headingOf(_ t: String) -> (level: Int, text: String)? {
        let level = t.prefix { $0 == "#" }.count
        guard (1...6).contains(level) else { return nil }
        let rest = t.dropFirst(level)
        guard let f = rest.first, f.isWhitespace else { return nil }
        var text = rest.trimmingCharacters(in: .whitespaces)
        while text.hasSuffix("#") { text.removeLast() }
        return (level, text.trimmingCharacters(in: .whitespaces))
    }

    struct ItemMatch {
        var depth: Int
        var marker: String
        var text: String
        /// Where `text` starts in the line, in characters.
        var textStart: Int
    }

    /// A list item: indent, `-`, `*`, `+` or `1.` / `1)`, at least one space, the text.
    static func itemOf(_ line: String) -> ItemMatch? {
        let c = Array(line)
        var i = 0
        var indent = 0
        while i < c.count, c[i] == " " || c[i] == "\t" {
            indent += c[i] == "\t" ? 2 : 1
            i += 1
        }
        guard i < c.count else { return nil }
        var marker = ""
        if "-*+".contains(c[i]) {
            marker = String(c[i])
            i += 1
        } else {
            var digits = 0
            while i < c.count, c[i].isASCII, c[i].isNumber, digits < 10 {
                marker.append(c[i])
                digits += 1
                i += 1
            }
            guard (1...9).contains(digits), i < c.count, c[i] == "." || c[i] == ")" else { return nil }
            marker.append(c[i])
            i += 1
        }
        guard i < c.count, c[i].isWhitespace else { return nil }
        while i < c.count, c[i].isWhitespace { i += 1 }
        return ItemMatch(depth: indent / 2, marker: marker, text: String(c[i...]), textStart: i)
    }

    /// `[ ] text` / `[x] text` → (done, text).
    static func taskOf(_ text: String) -> (done: Bool, text: String)? {
        let c = Array(text)
        guard c.count >= 4, c[0] == "[", c[2] == "]", c[1] == " " || c[1] == "x" || c[1] == "X", c[3].isWhitespace else { return nil }
        let rest = String(c[3...]).trimmingCharacters(in: .whitespaces)
        return (c[1] != " ", rest)
    }

    /// A thematic break: up to 3 spaces, then three or more of the same `-`, `*` or `_` (spaces between).
    static func isRule(_ line: String) -> Bool {
        let c = Array(line)
        var i = 0
        while i < c.count, i < 3, c[i] == " " { i += 1 }
        guard i < c.count, "-*_".contains(c[i]) else { return false }
        let mark = c[i]
        var n = 0
        for ch in c[i...] {
            if ch == mark { n += 1 } else if !ch.isWhitespace { return false }
        }
        return n >= 3
    }

    /// The `|---|:--:|` line under a table's header.
    static func isTableSep(_ line: String) -> Bool {
        var t = line.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("|") { t.removeFirst() }
        if t.hasSuffix("|") { t.removeLast() }
        let parts = t.components(separatedBy: "|")
        return parts.allSatisfy { p in
            var s = Substring(p.trimmingCharacters(in: .whitespaces))
            if s.hasPrefix(":") { s = s.dropFirst() }
            if s.hasSuffix(":") { s = s.dropLast() }
            return s.count >= 2 && s.allSatisfy { $0 == "-" }
        }
    }

    /// The opening fence of a code block (3+ backticks or tildes; a backtick fence's info has none).
    static func fenceOf(_ t: String) -> String? {
        guard let c = t.first, c == "`" || c == "~" else { return nil }
        let run = t.prefix { $0 == c }
        if run.count < 3 || (c == "`" && t.dropFirst(run.count).contains("`")) { return nil }
        return String(run)
    }

    /// Whether `line` closes the block `fence` opened: the same character, at least as many, nothing after.
    static func closes(_ line: String, _ fence: String) -> Bool {
        let t = line.trimmingCharacters(in: .whitespaces)
        guard let f = fence.first else { return false }
        return t.count >= fence.count && t.allSatisfy { $0 == f }
    }

    private static func cells(_ row: String) -> [[MdSpan]] {
        var t = row.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("|") { t.removeFirst() }
        if t.hasSuffix("|") { t.removeLast() }
        return t.components(separatedBy: "|").map { inline($0.trimmingCharacters(in: .whitespaces)) }
    }

    /// The ")" that closes a link's target: parentheses inside it pair up (`(javascript:alert(3))`, `Foo_(bar)`).
    private static func closing(_ s: [Character], from: Int) -> Int? {
        var depth = 0
        var k = from
        while k < s.count, s[k] != "\n" {
            if s[k] == ")" {
                if depth == 0 { return k }
                depth -= 1
            } else if s[k] == "(" {
                depth += 1
            }
            k += 1
        }
        return nil
    }

    private static func find(_ s: [Character], _ pat: String, from: Int) -> Int? {
        let p = Array(pat)
        guard !p.isEmpty, from >= 0, s.count >= p.count, from <= s.count - p.count else { return nil }
        for i in from...(s.count - p.count) where s[i] == p[0] && Array(s[i..<(i + p.count)]) == p {
            return i
        }
        return nil
    }

    private static func isWordChar(_ c: Character) -> Bool { c.isLetter || c.isNumber }

    /// `300` or `300x200`: an Obsidian picture size.
    private static func isSize(_ s: String) -> Bool {
        let parts = s.split(separator: "x", maxSplits: 1, omittingEmptySubsequences: false)
        return !s.isEmpty && parts.allSatisfy { !$0.isEmpty && $0.allSatisfy { $0.isASCII && $0.isNumber } }
    }

    private static func fileName(_ path: String) -> String {
        path.split(separator: "/").last.map(String.init) ?? path
    }

    /// Inline Markdown to spans. Emphasis only toggles when its closing marker follows, so a lone "*" is text.
    static func inline(_ str: String) -> [MdSpan] {
        let s = Array(str)
        var out: [MdSpan] = []
        var buf = ""
        var bold = false, italic = false, strike = false
        func emit(_ span: MdSpan? = nil) {
            if !buf.isEmpty {
                out.append(MdSpan(text: buf, bold: bold, italic: italic, strike: strike))
                buf = ""
            }
            if var sp = span {
                sp.bold = sp.bold || bold
                sp.italic = sp.italic || italic
                sp.strike = sp.strike || strike
                out.append(sp)
            }
        }
        func starts(_ at: Int, _ p: String) -> Bool {
            let pc = Array(p)
            return at + pc.count <= s.count && Array(s[at..<(at + pc.count)]) == pc
        }
        var i = 0
        // One rule per position, like a `when`: the first rule whose start matches decides; when it can't finish
        // (no closing marker), the character is plain text.
        while i < s.count {
            let c = s[i]
            if c == "\\", i + 1 < s.count, !isWordChar(s[i + 1]) {
                buf.append(s[i + 1])
                i += 2
                continue
            } else if c == "`" {
                if let end = find(s, "`", from: i + 1) {
                    emit(MdSpan(text: String(s[(i + 1)..<end]), code: true))
                    i = end + 1
                    continue
                }
            } else if starts(i, "![[") || starts(i, "[[") {
                let open = c == "!" ? 3 : 2
                if let end = find(s, "]]", from: i + open) {
                    let inner = String(s[(i + open)..<end])
                    let parts = inner.split(separator: "|", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
                    let beforeBar = parts[0]
                    let target = (beforeBar.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? "")
                        .trimmingCharacters(in: .whitespaces)
                    var label = parts.count > 1 ? parts[1].trimmingCharacters(in: .whitespaces) : ""
                    if label.isEmpty { label = beforeBar.trimmingCharacters(in: .whitespaces) }
                    if c == "!", Vault.isImage(target) {
                        // ![[shot.png|300]]: Obsidian's size, not a caption.
                        var alt = parts.count > 1 ? parts[1].trimmingCharacters(in: .whitespaces) : ""
                        if isSize(alt) { alt = "" }
                        emit(MdSpan(text: "🖼 " + (alt.isEmpty ? fileName(target) : alt),
                                    link: .picture(target: target, alt: alt, wiki: true)))
                    } else if !target.isEmpty || !label.isEmpty {
                        emit(MdSpan(text: (c == "!" ? "📎 " : "") + label, link: target.isEmpty ? nil : .note(target)))
                    }
                    i = end + 2
                    continue
                }
            } else if c == "[" || starts(i, "![") {
                let img = c == "!"
                let textStart = i + (img ? 2 : 1)
                // `(<a path with spaces>)`: the brackets hold the path, a ")" inside it included.
                let close = find(s, "](", from: textStart)
                var open = (close ?? 0) + 2
                while close != nil, open < s.count, s[open] == " " { open += 1 }
                let gt = close != nil && open < s.count && s[open] == "<" ? find(s, ">", from: open + 1) : nil
                if let close, let end = gt != nil ? find(s, ")", from: gt! + 1) : closing(s, from: close + 2),
                   !s[i..<end].contains("\n") {
                    let text = String(s[textStart..<close])
                    var href: String
                    if let gt {
                        href = String(s[(open + 1)..<gt]).trimmingCharacters(in: .whitespaces)
                    } else {
                        href = String(s[(close + 2)..<end]).trimmingCharacters(in: .whitespaces)
                        if href.hasPrefix("<") { href.removeFirst() }
                        if let g = href.firstIndex(of: ">") { href = String(href[..<g]) }
                        if let q = href.range(of: " \"") { href = String(href[..<q.lowerBound]) }
                        href = href.trimmingCharacters(in: .whitespaces)
                    }
                    let link = target(href)
                    if img, case .note(let path)? = link, Vault.isImage(path) {
                        let alt = text.trimmingCharacters(in: .whitespaces)
                        emit(MdSpan(text: "🖼 " + (alt.isEmpty ? fileName(path) : alt), link: .picture(target: path, alt: alt, wiki: false)))
                    } else {
                        let label = (img ? "🖼 " : "") + (text.trimmingCharacters(in: .whitespaces).isEmpty ? href : text)
                        emit(MdSpan(text: label, link: link))
                    }
                    i = end + 1
                    continue
                }
            } else if starts(i, "**") || starts(i, "__") {
                let m = String(s[i..<(i + 2)])
                if bold || (find(s, m, from: i + 2).map { $0 > i + 2 } ?? false) {
                    emit()
                    bold.toggle()
                    i += 2
                    continue
                }
            } else if starts(i, "~~") {
                if strike || (find(s, "~~", from: i + 2).map { $0 > i + 2 } ?? false) {
                    emit()
                    strike.toggle()
                    i += 2
                    continue
                }
            } else if c == "*" || c == "_" {
                let wordInside = c == "_" && i > 0 && isWordChar(s[i - 1]) && i + 1 < s.count && isWordChar(s[i + 1])
                if !wordInside && (italic || (find(s, String(c), from: i + 1).map { $0 > i + 1 } ?? false)) {
                    emit()
                    italic.toggle()
                    i += 1
                    continue
                }
            } else if c == "#", i == 0 || s[i - 1].isWhitespace || "(,;".contains(s[i - 1]) {
                var j = i + 1
                while j < s.count, isWordChar(s[j]) || "_/-".contains(s[j]) { j += 1 }
                let name = String(s[(i + 1)..<j])
                if let f = name.first, !name.allSatisfy({ $0.isNumber }), isWordChar(f) || f == "_" {
                    emit(MdSpan(text: "#" + name, link: .tag(name)))
                    i = j
                    continue
                }
            } else if (starts(i, "https://") || starts(i, "http://")) && (i == 0 || !isWordChar(s[i - 1])) {
                var j = i
                while j < s.count, !s[j].isWhitespace, !"<>\"".contains(s[j]) { j += 1 }
                while j > i, ".,;:!?)".contains(s[j - 1]) { j -= 1 }
                let url = String(s[i..<j])
                emit(MdSpan(text: url, link: .url(url)))
                i = j
                continue
            }
            buf.append(c)
            i += 1
        }
        emit()
        return merge(out)
    }

    /// The target of a Markdown link: web and mail links, or another note / file of the vault. Other schemes
    /// (javascript:, data:, …) are never links.
    static func target(_ href: String) -> MdTarget? {
        let h = href.trimmingCharacters(in: .whitespaces)
        let lower = h.lowercased()
        if lower.hasPrefix("https://") || lower.hasPrefix("http://") || lower.hasPrefix("mailto:") { return .url(h) }
        let first = h.split(separator: "/", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
        if first.contains(":") || h.hasPrefix("#") || h.isEmpty { return nil }
        let path = h.split(separator: "#", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? h
        return .note(path.replacingOccurrences(of: "+", with: "%2B").removingPercentEncoding ?? path)
    }

    private static func merge(_ spans: [MdSpan]) -> [MdSpan] {
        var out: [MdSpan] = []
        for s in spans where !s.text.isEmpty {
            if var last = out.last, last.link == nil, s.link == nil, last.bold == s.bold, last.italic == s.italic,
               last.strike == s.strike, last.code == s.code {
                last.text += s.text
                out[out.count - 1] = last
            } else {
                out.append(s)
            }
        }
        return out
    }

    /// Resolves a link target with a note's `links` (the PC resolved them): the vault path, or nil.
    static func resolve(_ target: String, links: [VaultLink]) -> String? {
        if let p = links.first(where: { $0.target == target })?.path, !p.isEmpty { return p }
        if let p = links.first(where: { $0.target.lowercased() == target.lowercased() })?.path, !p.isEmpty { return p }
        return nil
    }
}
