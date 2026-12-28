// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class VaultBasesTests: XCTestCase {
    func testGroupIndicesSurviveUnreadableRows() throws {
        let json = """
        {"view":{"type":"board"},"columns":[{"id":"file.name"},{"id":"note.status"},{"id":"formula.cost"}],
         "groupBy":"note.status","groups":[{"key":"Done","rows":[1,2,8,-1]},{"key":"","rows":[0]}],
         "rows":[{"path":"First.md"},false,{"path":"Last.md","props":{"status":"Done"},"values":{"formula.cost":5}}]}
        """
        let result = try JSONDecoder().decode(VaultBase.self, from: Data(json.utf8))
        XCTAssertEqual(result.rows.count, 2)
        XCTAssertEqual(result.shown.map(\.id), ["formula.cost"])
        XCTAssertEqual(result.sections[0].rows.map(\.path), ["Last.md"])
        XCTAssertEqual(result.sections[1].label, "No value")
        XCTAssertEqual(result.rows[1].value("note.status"), .string("Done"))
        XCTAssertEqual(result.rows[1].summary(result.shown), "formula.cost: 5")
    }

    func testAgenda() throws {
        let json = """
        {"view":{"type":"calendar","date":"due"},"rows":[{"path":"B","props":{"due":["2026-10-05"]}},
        {"path":"C","props":{"due":"2026-02-30"}},{"path":"A","values":{"due":"2026-04-01T03:00"}}]}
        """
        let result = try JSONDecoder().decode(VaultBase.self, from: Data(json.utf8))
        XCTAssertEqual(result.sections.flatMap(\.rows).map(\.path), ["A", "B", "C"])
        XCTAssertEqual(result.sections.last?.label, "No date")
        XCTAssertEqual(VaultBase.Column(id: "site", type: "url").text(.string("https://www.example.org")), "example.org")
    }
}
