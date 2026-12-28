// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class NoteEditTests: XCTestCase {
    func testFormatting() throws {
        let text = "🍏\n👩🏽‍💻 work\ntwo\nthree"
        let range = (text as NSString).range(of: "👩🏽‍💻 work\ntwo\n")
        let edit = try XCTUnwrap(NoteEdit.format(.todo, in: text, selection: range))
        let changed = (text as NSString).replacingCharacters(in: edit.range, with: edit.replacement)
        XCTAssertEqual(changed, "🍏\n- [ ] 👩🏽‍💻 work\n- [ ] two\nthree")
        XCTAssertEqual((changed as NSString).substring(with: edit.selection), "👩🏽‍💻 work\n- [ ] two\n")
        for command in NoteEdit.Command.allCases {
            let change = try XCTUnwrap(NoteEdit.format(command, in: text, selection: range))
            let new = (text as NSString).replacingCharacters(in: change.range, with: change.replacement)
            let back = try XCTUnwrap(NoteEdit.format(command, in: new, selection: change.selection))
            XCTAssertEqual((new as NSString).replacingCharacters(in: back.range, with: back.replacement), text)
        }
        XCTAssertNil(NoteEdit.format(.bold, in: text, selection: NSRange(location: 1, length: 0)))
    }

    func testEnter() throws {
        for (text, expected) in [("- [x] 🍏", "\n- [ ] "), ("  9. two", "\n  10. "), ("+ a", "\n+ "), ("- [ ] ", "")] {
            let edit = try XCTUnwrap(NoteEdit.enter(in: text, selection: NSRange(location: text.utf16.count, length: 0)))
            XCTAssertEqual(edit.replacement, expected)
            if expected.isEmpty { XCTAssertEqual(edit.range.length, text.utf16.count) }
        }
    }

    func testChecklist() throws {
        let note = "---\r\ntype: checklist\r\nkeep: 7 # days\r\nmade: 2026-01-01\r\n---\r\n# Title\r\n~~~\r\n- [ ] hidden\r\n~~~\r\n* [X] First\r\n  details\r\n  - [ ] subtask\r\nTail"
        let list = try XCTUnwrap(Checklist(note))
        XCTAssertEqual(list.steps.count, 1)
        XCTAssertEqual(list.info.done, 1)
        XCTAssertNotNil(list.info.expires)
        let step = try XCTUnwrap(list.steps.first)
        XCTAssertEqual(step.detail, "details\n- [ ] subtask")
        XCTAssertEqual(list.applying(.tick(step)), note.replacingOccurrences(of: "[X]", with: "[ ]"))
        XCTAssertEqual(list.applying(.keep(0)), note.replacingOccurrences(of: "7 #", with: "0 #"))
        XCTAssertEqual(list.applying(.add("Next")), note.replacingOccurrences(of: "Tail", with: "* [ ] Next\r\nTail"))
    }
}
