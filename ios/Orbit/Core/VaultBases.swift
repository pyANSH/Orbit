// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

enum VaultCollectionKind: Hashable {
    case databases, bases
}

struct VaultCollection: Decodable, Hashable, Identifiable {
    struct Field: Decodable, Hashable {
        var name: String?
        var type: String?
        var date: String?
        var image: String?
        var label: String { name.flatMap { $0.isEmpty ? nil : $0 } ?? type?.capitalized ?? "Table" }
    }

    let path: String
    var name: String?
    var description: String?
    var rows: Int?
    var fields: [Field]?
    var views: [Field]?

    var id: String { path }
    var label: String {
        if let name, !name.isEmpty { return name }
        let file = VaultEntry(path: path).name
        return file.lowercased().hasSuffix(".base") ? String(file.dropLast(5)) : file
    }
    var detail: String {
        var parts = [String]()
        if let description, !description.isEmpty { parts.append(description) }
        if let rows { parts.append(rows == 1 ? "1 row" : "\(rows) rows") }
        if let views { parts.append(views.map(\.label).joined(separator: ", ")) }
        return parts.joined(separator: ". ")
    }
}

struct VaultBase: Decodable {
    struct Column: Decodable, Identifiable {
        let id: String
        var name: String?
        var type: String?

        var key: String { id.hasPrefix("note.") ? String(id.dropFirst(5)) : id }
        var label: String { name.flatMap { $0.isEmpty ? nil : $0 } ?? key }

        func text(_ value: JSONValue?) -> String {
            switch value {
            case .array(let list): return list.map(text).filter { !$0.isEmpty }.joined(separator: ", ")
            case .bool(let b): return b ? "Yes" : "No"
            case .string(let s) where type == "checkbox" && ["true", "false"].contains(s.lowercased()):
                return s.lowercased() == "true" ? "Yes" : "No"
            case .string(let s) where type == "url":
                return s.replacingOccurrences(of: #"^https?://(www\.)?"#, with: "", options: [.regularExpression, .caseInsensitive])
            case .string(let s) where type == "date":
                guard let day = VaultBase.day(value) else { return s }
                return day.formatted(.dateTime.day().month().year()) + (s.count >= 16 ? ", " + s.dropFirst(11).prefix(5) : "")
            default: return Vault.propText(value)
            }
        }
    }

    struct Group: Decodable { var key: String?; var rows: [Int] }
    struct Issue: Decodable { var expr: String?; var error: String }
    struct Section {
        var label: String
        var rows: [VaultRow]
    }

    let view: VaultCollection.Field?
    let views: [VaultCollection.Field]
    let columns: [Column]
    let groupBy: String?
    let groups: [Group]
    let rows: [VaultRow]
    let total: Int?
    let issues: [Issue]
    private let indexed: [VaultRow?]

    private enum CodingKeys: CodingKey { case view, views, columns, groupBy, groups, rows, total, errors }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        view = try c.decodeIfPresent(VaultCollection.Field.self, forKey: .view)
        views = try c.list(VaultCollection.Field.self, .views)
        columns = try c.list(Column.self, .columns)
        groupBy = try c.decodeIfPresent(String.self, forKey: .groupBy)
        groups = try c.list(Group.self, .groups)
        total = try c.decodeIfPresent(Int.self, forKey: .total)
        issues = try c.list(Issue.self, .errors)
        var values = [VaultRow?]()
        if c.contains(.rows), try !c.decodeNil(forKey: .rows) {
            var items = try c.nestedUnkeyedContainer(forKey: .rows)
            while !items.isAtEnd {
                let item = try items.superDecoder()
                values.append(try? VaultRow(from: item))
            }
        }
        indexed = values
        rows = values.compactMap { $0 }
    }

    var shown: [Column] {
        columns.filter { $0.id != "file.name" && $0.id != "file.basename" && $0.id != groupBy && $0.id != view?.image }
    }

    var sections: [Section] {
        if view?.type == "calendar" {
            let byDay = Dictionary(grouping: rows) { row in view?.date.flatMap { Self.day(row.value($0)) } }
            var days = byDay.keys.compactMap { $0 }.sorted().map { date in
                Section(label: date.formatted(date: .abbreviated, time: .omitted), rows: byDay[date] ?? [])
            }
            if let undated = byDay[nil] { days.append(Section(label: "No date", rows: undated)) }
            return days
        }
        if groups.isEmpty { return [Section(label: "", rows: rows)] }
        let column = columns.first { $0.id == groupBy }
        return groups.map { group in
            let key = group.key ?? ""
            let title = key.isEmpty ? "No value" : column?.text(.string(key)) ?? key
            let items = group.rows.compactMap { indexed.indices.contains($0) ? indexed[$0] : nil }
            return Section(label: title, rows: items)
        }
    }

    static func day(_ value: JSONValue?) -> Date? {
        if case .array(let values) = value { return day(values.first) }
        guard case .string(let s) = value, s.count >= 10 else { return nil }
        let parts = s.prefix(10).split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3 else { return nil }
        let cal = Calendar(identifier: .gregorian)
        let components = DateComponents(year: parts[0], month: parts[1], day: parts[2])
        guard components.isValidDate(in: cal) else { return nil }
        return cal.date(from: components)
    }
}

extension VaultRow: Identifiable {
    var id: String { path }
    var label: String { VaultNote(path: path, title: title).displayTitle }

    func value(_ id: String) -> JSONValue? {
        if let result = values?[id] { return result }
        guard !["file.", "formula.", "this."].contains(where: id.hasPrefix) else { return nil }
        return props?[id.hasPrefix("note.") ? String(id.dropFirst(5)) : id]
    }
}

extension AgentClient {
    func vaultCollections(_ kind: VaultCollectionKind) async throws -> [VaultCollection] {
        struct Lists: Decodable {
            var bases: Lenient<VaultCollection>?
            var dbs: Lenient<VaultCollection>?
        }
        let result: Lists = try await send("GET", kind == .databases ? "/api/vault/dbs" : "/api/vault/bases")
        return (kind == .databases ? result.dbs : result.bases)?.items ?? []
    }

    func vaultBase(_ path: String, view: Int, text: String) async throws -> VaultBase {
        struct Query: Encodable { let path: String; let view: Int; let text: String }
        return try await send("POST", "/api/vault/base/query", body: Query(path: path, view: view, text: text), retry: true)
    }
}

extension VaultRow {
    func details(_ fields: [VaultCollection.Field]) -> String {
        fields.compactMap { field -> String? in
            guard let key = field.name else { return nil }
            let text = Vault.propText(props?[key])
            return text.isEmpty ? nil : "\(key): \(text)"
        }.joined(separator: ". ")
    }

    func summary(_ columns: [VaultBase.Column]) -> String {
        columns.compactMap { column -> String? in
            let text = column.text(value(column.id))
            return text.isEmpty ? nil : "\(column.label): \(text)"
        }.joined(separator: ". ")
    }
}
