// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class AgentSessionTests: XCTestCase {
    private let page = #"{"session":{"id":"a/b","steps":[{},{"kind":"prompt"}]},"ended":true,"talk":{"can":true,"how":"resume"},"prompts":[null,{"id":"p","state":"waiting"},{"id":"q","state":"delivered","running":true}],"items":[{"id":"1","kind":"diff","title":"f","added":2},{"id":"2","kind":"diff","title":"g"},{"id":"3","kind":"diff","title":"f","removed":1},{"id":"4","kind":"reply"},{"id":"5","kind":"output","hidden":"secret","text":"hidden text"},{}]}"#

    func testListSortsByStateAndDateAcrossPCs() throws {
        let a = PairedAgent(id: "a", name: "A", host: "", port: 80)
        let b = PairedAgent(id: "b", name: "B", host: "", port: 80)
        let first = #"{"sessions":[false,{"id":"x","state":"working","updated":"2026-01-01T00:00:00Z"}],"ended":[{"id":"x"},{"id":"z"}]}"#
        let second = #"{"sessions":[{"id":"x","state":"working","updated":"2026-01-02T00:00:00Z"},{"id":"y","state":"needs"}]}"#
        let lists = try [first, second].map { try JSONDecoder().decode(SessionList.self, from: Data($0.utf8)) }
        let groups = SessionRow.groups(["a": lists[0], "b": lists[1]], paired: [a, b])
        XCTAssertEqual(groups.map(\.state), [.needs, .working, .ended])
        XCTAssertEqual(groups.flatMap(\.rows).map(\.id), ["b/y", "b/x", "a/x", "a/z"])
    }

    func testContentAndPromptControls() async throws {
        let t = FakeTransport([.success((200, page))])
        let c = AgentClient(host: "100.64.0.1", port: 80, transport: t, tailscaleUp: { true })
        let view = try await c.agentSession("a/b")
        XCTAssertEqual(t.sent.first?.url?.absoluteString, "http://100.64.0.1:80/api/agent/sessions/a%2Fb")
        XCTAssertEqual(view.session.steps?.items.count, 1)
        XCTAssertEqual(view.changes.map(\.id), ["f", "g"])
        XCTAssertEqual(view.changes.first?.summary, "+2 −1")
        XCTAssertEqual(view.changes.first?.edits.map(\.id), ["1", "3"])
        XCTAssertEqual(view.output.map(\.id), ["5", "4"])
        XCTAssertFalse(view.output[0].body.contains("hidden text"))
        XCTAssertEqual(view.prompts?.items.compactMap(\.stopLabel), ["Take back", "Stop"])
        XCTAssertNil(SessionMessage(page: view, text: "   "))
        XCTAssertNotNil(SessionMessage.problem(String(repeating: "e\u{301}", count: 4001)))
    }

    func testNoWriteRetryOnDrop() async throws {
        let t = FakeTransport([.failure(URLError(.networkConnectionLost)), .success((200, #"{"ok":true}"#))])
        let c = AgentClient(host: "100.64.0.1", port: 80, transport: t, tailscaleUp: { true })
        let view = try JSONDecoder().decode(SessionPage.self, from: Data(page.utf8))
        let m = try XCTUnwrap(SessionMessage(page: view, text: " Continue "))
        XCTAssertTrue(m.resume)
        XCTAssertEqual(m.text, "Continue")
        do { _ = try await c.prompt(m); XCTFail("A dropped write must fail") } catch {}
        XCTAssertEqual(t.count, 1)
        try await c.stopPrompt("p")
        XCTAssertEqual(t.sent.map(\.httpMethod), ["POST", "DELETE"])
        XCTAssertEqual(t.sent.last?.url?.path, "/api/agent/prompts/p")
    }

    func testTimeoutOnlyClearsForANewMatchingPrompt() throws {
        let draft = SessionDraft(text: "  Continue ", previous: ["old"])
        let data = Data(#"[{"id":"old","text":"Continue"},{"id":"other","text":"Wait"},{"id":"new","text":"Continue"}]"#.utf8)
        let prompts = try JSONDecoder().decode([SessionPrompt].self, from: data)
        XCTAssertFalse(draft.confirmed(by: []))
        XCTAssertFalse(draft.confirmed(by: Array(prompts.prefix(2))))
        XCTAssertTrue(draft.confirmed(by: prompts))
        XCTAssertFalse(SessionDraft(text: "Continue").confirmed(by: prompts))
    }

    func testRestoresBothDraftTypesAndPrunesByPC() throws {
        var book = AgentDraftBook()
        book.forms["pc/m"] = FormDraft(typed: [0: "Yes"])
        book.sessions["pc"] = ["a": SessionDraft(text: "First", previous: []), "b": SessionDraft(text: "Second")]
        book.sessions["other"] = ["a": SessionDraft(text: "Other PC")]
        var saved = try JSONDecoder().decode(AgentDraftBook.self, from: JSONEncoder().encode(book))
        XCTAssertEqual(saved, book)
        saved.keepSessions(["a"], on: "pc")
        XCTAssertEqual(saved.sessions["pc"]?["a"]?.previous, [])
        XCTAssertNil(saved.sessions["pc"]?["b"])
        saved.keepSessions([], on: "pc")
        XCTAssertNil(saved.sessions["pc"])
        XCTAssertEqual(saved.sessions["other"]?["a"]?.text, "Other PC")
        XCTAssertEqual(saved.forms, book.forms)
    }

    func testContentBlocksKeepLongLines() throws {
        let body = "\n" + String(repeating: "long", count: 4100) + "\nend"
        let data = try JSONEncoder().encode(["id": "o", "kind": "output", "text": body])
        let blocks = try JSONDecoder().decode(SessionContent.self, from: data).blocks
        XCTAssertEqual(blocks.map(\.text).joined(), body)
        XCTAssertTrue(blocks.allSatisfy { $0.text.count <= 1024 && $0.style == .plain })
    }

    func testDiffKeepsSignsAndStyleAcrossLongLines() throws {
        let body = "@@ -1 +1 @@\n-before\n+" + String(repeating: "a", count: 1024) + "\n context"
        let data = try JSONEncoder().encode(["id": "d", "kind": "diff", "text": body])
        let blocks = try JSONDecoder().decode(SessionContent.self, from: data).blocks
        XCTAssertEqual(blocks.map(\.style), [.hunk, .removed, .added, .added, .plain])
        XCTAssertEqual(blocks.map(\.text).joined(), body)
        XCTAssertEqual(blocks[1].display, "-before")
        XCTAssertTrue(blocks[2].display.hasPrefix("+"))
        XCTAssertTrue(blocks.allSatisfy { $0.text.count <= 1024 })
    }

    func testSessionEventTargetsOnePage() {
        let event = LiveEvent(kind: .agenttalk, data: Data(#"{"session":"a"}"#.utf8))
        XCTAssertTrue(event.changesSession("a"))
        XCTAssertFalse(event.changesSession("b"))
    }
}
