// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct ChecklistInfo: Codable, Hashable {
    var made: Int64?
    var by: String?
    var keep: Int?
    var expires: Int64?
    var done: Int?
    var steps: Int?

    func expired(_ now: Date) -> Bool {
        guard let expires, expires > 0 else { return false }
        return Double(expires) <= now.timeIntervalSince1970 * 1000
    }

    var progress: String {
        guard let steps, steps > 0 else { return "No steps yet" }
        return "\(done ?? 0) of \(steps) done"
    }

    func summary(_ now: Date, calendar: Calendar = .current) -> String {
        var parts = [String]()
        if let by, !by.isEmpty { parts.append(by.lowercased() == "you" ? "Made by you" : "From \(by)") }
        parts.append(progress)
        if let expires, expires > 0 {
            let end = Date(timeIntervalSince1970: Double(expires) / 1000)
            let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: end)).day ?? 0
            parts.append(days <= 0 ? "Removed later today" : days == 1 ? "Removed tomorrow" : "Removed in \(days) days")
        } else {
            parts.append("Kept until you delete it")
        }
        return parts.joined(separator: ". ")
    }
}

struct Checklist {
    struct Step: Codable, Equatable {
        let line: Int
        let end: Int
        let text: String
        let detail: String
        let done: Bool
    }

    enum Part {
        case text(String)
        case step(Step)
    }

    let info: ChecklistInfo
    private(set) var parts = [Part]()
    private(set) var steps = [Step]()
    private let lines: [String]
    private let headerEnd: Int
    private let keepLine: Int?

    init?(_ content: String) {
        // Split on the byte, since Swift treats CRLF as one Character. Leave CR in the source for edits.
        guard content.hasPrefix("---") || content.hasPrefix("\u{FEFF}---") else { return nil }
        lines = (content as NSString).components(separatedBy: "\n")
        let rows = lines.map { $0.hasSuffix("\r") ? String($0.dropLast()) : $0 }
        guard rows[0] == "---" || rows[0] == "\u{FEFF}---",
              let end = rows.indices.dropFirst().first(where: { rows[$0] == "---" || rows[$0] == "..." }) else { return nil }
        headerEnd = end
        var keys = [String: String]()
        var keepAt: Int?
        for i in 1..<end {
            let pair = rows[i].split(separator: ":", maxSplits: 1)
            guard pair.count == 2, !rows[i].hasPrefix(" ") else { continue }
            let key = pair[0].trimmingCharacters(in: .whitespaces)
            keys[key] = String(pair[1]).replacingOccurrences(of: #"[ \t]+#.*$"#, with: "", options: .regularExpression)
                .trimmingCharacters(in: CharacterSet(charactersIn: " \t\"'"))
            if key == "keep" { keepAt = i }
        }
        guard keys["type"]?.lowercased() == "checklist" else { return nil }
        keepLine = keepAt
        let made = keys["made"].flatMap(Self.date)
        let keep = keys["keep"].flatMap(Int.init).flatMap { (0...100000).contains($0) ? $0 : nil }
        let expiry = (keep ?? 0) > 0 ? made?.addingTimeInterval(Double(keep ?? 0) * 86400) : nil
        var i = end + 1
        var start = i
        func prose(_ start: Int, _ end: Int, first: Bool) -> String {
            var body = rows[start..<end].drop(while: { $0.isEmpty })
            if first, body.first?.hasPrefix("# ") == true { body = body.dropFirst() }
            return body.joined(separator: "\n").trimmingCharacters(in: .newlines)
        }
        while i < rows.count {
            let line = rows[i]
            if let fence = Markdown.fenceOf(line.trimmingCharacters(in: .whitespaces)) {
                i += 1
                while i < rows.count && !Markdown.closes(rows[i], fence) { i += 1 }
                i = min(rows.count, i + 1)
                continue
            }
            guard let mark = line.first, "-*+".contains(mark), let item = Markdown.itemOf(line),
                  let task = Markdown.taskOf(item.text + " ") else { i += 1; continue }
            let text = prose(start, i, first: steps.isEmpty)
            if !text.isEmpty { parts.append(.text(text)) }
            var last = i
            var j = i + 1
            while j < rows.count {
                let row = rows[j]
                if !row.allSatisfy(\.isWhitespace) {
                    guard row.hasPrefix("  ") || row.hasPrefix("\t") || row.hasPrefix(" \t") else { break }
                    last = j
                }
                j += 1
            }
            let notes = rows[(i + 1)..<(last + 1)].drop(while: { $0.allSatisfy(\.isWhitespace) })
            let cut = notes.filter { !$0.allSatisfy(\.isWhitespace) }.map { $0.prefix(while: \.isWhitespace).count }.min() ?? 0
            let step = Step(line: i, end: last, text: task.text,
                            detail: notes.map { $0.dropFirst(cut) }.joined(separator: "\n"), done: task.done)
            steps.append(step)
            parts.append(.step(step))
            i = last + 1
            start = i
        }
        let tail = prose(start, rows.count, first: steps.isEmpty)
        if !tail.isEmpty { parts.append(.text(tail)) }
        info = ChecklistInfo(made: made.map { Int64($0.timeIntervalSince1970 * 1000) }, by: keys["by"], keep: keep,
                             expires: expiry.map { Int64($0.timeIntervalSince1970 * 1000) },
                             done: steps.filter(\.done).count, steps: steps.count)
    }

    private static func date(_ s: String) -> Date? {
        var t = s.replacingOccurrences(of: " ", with: "T")
        if t.count == 10 { t += "T00:00:00" }
        if !t.hasSuffix("Z"), !t.dropFirst(10).contains(where: { "+-".contains($0) }) { t += "Z" }
        return (try? Date(t, strategy: .iso8601)) ?? (try? Date(t, strategy: .iso8601.time(includingFractionalSeconds: true)))
    }

    func applying(_ edit: VaultOperation, rebasing: Bool = false) -> String? {
        var out = lines
        let cr = lines[0].hasSuffix("\r") ? "\r" : ""
        switch edit {
        case .tick(let original):
            let matches = steps.filter { $0.text == original.text && $0.detail == original.detail }
            guard let step = rebasing ? (matches.count == 1 ? matches.first : nil) : matches.first(where: { $0.line == original.line }),
                  let bracket = out[step.line].firstIndex(of: "[") else { return nil }
            if step.done == original.done {
                let box = out[step.line].index(after: bracket)
                out[step.line].replaceSubrange(box...box, with: step.done ? " " : "x")
            }
        case .append, .task: return nil
        case .add(let text, let occurrence):
            let clean = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
            guard !clean.isEmpty else { return nil }
            if rebasing && steps.filter({ $0.text == clean }).count >= occurrence { return lines.joined(separator: "\n") }
            let last = steps.last
            let after = last?.end ?? lines.lastIndex(where: { !$0.allSatisfy(\.isWhitespace) }) ?? headerEnd
            let bullet = last.map { String(lines[$0.line].prefix(1)) } ?? "-"
            out.insert("\(bullet) [ ] \(clean)\(cr)", at: after + 1)
            if last == nil && after > headerEnd { out.insert(cr, at: after + 1) }
        case .keep(let days):
            if rebasing, let current = info.keep, current == 0 || (days > 0 && current >= days) {
                return lines.joined(separator: "\n")
            }
            if let i = keepLine, let colon = out[i].firstIndex(of: ":") {
                let comment = out[i].firstIndex(of: "#").map { " " + out[i][$0...] } ?? cr
                out[i] = String(out[i][...colon]) + " \(days)" + comment
            } else {
                out.insert("keep: \(days)\(cr)", at: headerEnd)
            }
        }
        return out.joined(separator: "\n")
    }
}

extension AgentClient {
    func vaultChecklists() async throws -> [VaultEntry] {
        struct Reply: Decodable { var checklists: Lenient<VaultEntry> }
        let reply: Reply = try await send("GET", "/api/vault/checklists")
        return reply.checklists.items
    }
}
