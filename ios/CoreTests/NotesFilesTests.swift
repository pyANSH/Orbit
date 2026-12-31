// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

/// Orbit Notes (Vault, Markdown), files to and from PCs (Transfers, IncomingShare) and the quick actions (QuickMenu).
final class NotesFilesTests: XCTestCase {
    func testDraftsOutliveTheApp() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("drafts-\(UUID().uuidString)/d.json")
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        let at = Date(timeIntervalSince1970: 1_763_110_800)
        try NoteDrafts(file: file).put(NoteDraft(path: "a.md", base: "h1", text: "one", at: at))
        try NoteDrafts(file: file).put(NoteDraft(path: "a.md", base: "h1", text: "two", at: at))
        try NoteDrafts(file: file).put(NoteDraft(path: "b.md", base: "h2", text: "b", at: at))
        let d = NoteDrafts(file: file)
        XCTAssertEqual(d.draft("a.md"), NoteDraft(path: "a.md", base: "h1", text: "two", at: at), "the last text, the first version")
        d.move(from: "a.md", to: "c.md")
        XCTAssertNil(d.draft("a.md"))
        XCTAssertEqual(d.draft("c.md")?.text, "two")
        d.remove("c.md")
        XCTAssertNil(d.draft("c.md"))
        XCTAssertEqual(d.draft("b.md")?.text, "b")
        XCTAssertEqual(Vault.copyPath("Work/Plan.md", 1), "Work/Plan (iPhone).md")
        XCTAssertEqual(Vault.copyPath("Work/Plan.md", 2), "Work/Plan (iPhone 2).md")
    }

    // MARK: Vault

    func testInboxPathAndCaptureLine() {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "UTC")!
        XCTAssertEqual(Vault.inboxPath(Date(timeIntervalSince1970: 1_763_110_800), calendar: cal), "Inbox/2025-11-14.md")
        XCTAssertEqual(Vault.captureLine("  buy milk\nand eggs \n", time: "09:41"), "- 09:41 buy milk\n  and eggs")
    }

    func testNoteNames() {
        XCTAssertEqual(Vault.cleanName(" Plans "), "Plans")
        XCTAssertNil(Vault.cleanName("a/b"))
        XCTAssertNil(Vault.cleanName(".hidden"))
        XCTAssertNil(Vault.cleanName("ends."))
        XCTAssertNil(Vault.cleanName("what?"))
        XCTAssertNil(Vault.cleanName("con"))
        XCTAssertNil(Vault.cleanName("COM1.md"))
        XCTAssertNil(Vault.cleanName("a\u{202E}b"))
        XCTAssertEqual(Vault.notePath("Plans", in: "Work"), "Work/Plans.md")
        XCTAssertEqual(Vault.notePath("Ideas.MD", in: ""), "Ideas.MD")
        XCTAssertNil(Vault.notePath("", in: "Work"))
    }

    func testChildrenFoldersFirstThenByName() {
        let entries = [
            VaultEntry(path: "Work/b.md", kind: "note"),
            VaultEntry(path: "Work/Sub", kind: "folder"),
            VaultEntry(path: "Work/A.md", kind: "note"),
            VaultEntry(path: "Work/Sub/deep.md", kind: "note"),
            VaultEntry(path: "Top.md", kind: "note"),
        ]
        XCTAssertEqual(Vault.children(entries, of: "Work").map(\.path), ["Work/Sub", "Work/A.md", "Work/b.md"])
        XCTAssertEqual(Vault.children(entries, of: "").map(\.path), ["Top.md"])
    }

    func testPropText() {
        XCTAssertEqual(Vault.propText(.number(3)), "3")
        XCTAssertEqual(Vault.propText(.number(2.5)), "2.5")
        XCTAssertEqual(Vault.propText(.bool(true)), "yes")
        XCTAssertEqual(Vault.propText(.array([.string("a"), .string("b")])), "a, b")
        XCTAssertEqual(Vault.propText(nil), "")
    }

    func testNoteDecodesAndOrdersProps() throws {
        let json = """
        {"path":"Work/Plans.md","content":"---\\nstatus: draft\\nprio: 2\\n---\\n# Plans","props":{"prio":2,"status":"draft","tags":["a"]},
         "propOrder":["status","prio"],"hash":"abc","links":[{"target":"Ideas","path":"Ideas.md"}],"future":true}
        """
        let n = try JSONDecoder().decode(VaultNote.self, from: Data(json.utf8))
        XCTAssertEqual(n.orderedProps.map(\.0), ["status", "prio", "tags"])
        XCTAssertEqual(n.displayTitle, "Plans")
        XCTAssertEqual(Markdown.resolve("ideas", links: n.links ?? []), "Ideas.md")
        XCTAssertNil(Markdown.resolve("Nope", links: n.links ?? []))
    }

    func testVaultErrorTexts() {
        XCTAssertTrue(Vault.errorText(403, "files permission needed", pc: "Desk").contains("allow Files"))
        XCTAssertEqual(Vault.errorText(404, "", pc: "Desk"), "Update Orbithread on Desk to use Notes.")
        XCTAssertTrue(Vault.errorText(409, "changed", pc: "Desk").hasPrefix("It changed on another device"))
    }

    // MARK: Markdown

    func testParseBlocks() {
        let md = "---\ntitle: x\n---\n# Title\n\nSome **bold** text\n- [ ] todo\n- [x] done\n1. first\n\n---"
        XCTAssertEqual(Markdown.parse(md), [
            .heading(level: 1, spans: [MdSpan(text: "Title")]),
            .paragraph([MdSpan(text: "Some "), MdSpan(text: "bold", bold: true), MdSpan(text: " text")]),
            .item(depth: 0, marker: "•", checked: false, spans: [MdSpan(text: "todo")]),
            .item(depth: 0, marker: "•", checked: true, spans: [MdSpan(text: "done")]),
            .item(depth: 0, marker: "1.", checked: nil, spans: [MdSpan(text: "first")]),
            .rule,
        ])
    }

    func testCodeBlockIsLiteral() {
        XCTAssertEqual(Markdown.parse("```\n# not a heading\n**x**\n```"), [.code("# not a heading\n**x**")])
    }

    func testToggleTaskChangesOnlyThatItem() {
        let md = "---\na: 1\n---\n- [ ] one\n```\n- [ ] in code\n```\n- [x] two"
        XCTAssertEqual(Markdown.toggleTask(md, index: 1), "---\na: 1\n---\n- [ ] one\n```\n- [ ] in code\n```\n- [ ] two")
        XCTAssertEqual(Markdown.toggleTask(md, index: 0), "---\na: 1\n---\n- [x] one\n```\n- [ ] in code\n```\n- [x] two")
        XCTAssertNil(Markdown.toggleTask(md, index: 2))
    }

    func testInlineLinksAndTags() {
        XCTAssertEqual(Markdown.inline("see [[Plans|the plan]]"),
                       [MdSpan(text: "see "), MdSpan(text: "the plan", link: .note("Plans"))])
        XCTAssertEqual(Markdown.inline("#idea here"), [MdSpan(text: "#idea", link: .tag("idea")), MdSpan(text: " here")])
        XCTAssertEqual(Markdown.inline("go https://example.org/x."),
                       [MdSpan(text: "go "), MdSpan(text: "https://example.org/x", link: .url("https://example.org/x")), MdSpan(text: ".")])
        XCTAssertEqual(Markdown.inline("a * b"), [MdSpan(text: "a * b")])
    }

    /// A link to another scheme shows as its plain text, with no stray ")" (end to end test, 5.1.1).
    func testAnUnsafeLinkIsItsTextOnly() {
        let s = Markdown.inline("[link](javascript:alert(3)) after")
        XCTAssertEqual(s.map(\.text).joined(), "link after")
        XCTAssertTrue(s.allSatisfy { $0.link == nil })
        let wiki = Markdown.inline("[Foo](https://en.wikipedia.org/wiki/Foo_(bar)).")
        XCTAssertEqual(wiki.first?.link, .url("https://en.wikipedia.org/wiki/Foo_(bar)"))
    }

    func testLinkTargetsAreOnlyWebMailOrNotes() {
        XCTAssertNil(Markdown.target("javascript:alert(1)"))
        XCTAssertNil(Markdown.target("data:text/html,x"))
        XCTAssertEqual(Markdown.target("https://example.org"), .url("https://example.org"))
        XCTAssertEqual(Markdown.target("mailto:a@example.org"), .url("mailto:a@example.org"))
        XCTAssertEqual(Markdown.target("Notes/a%20b.md#part"), .note("Notes/a b.md"))
    }

    // MARK: files

    func testSafeFileName() {
        XCTAssertEqual(Transfers.safeFileName("../../etc/passwd"), "passwd")
        XCTAssertEqual(Transfers.safeFileName("C:\\Users\\x\\report.pdf"), "report.pdf")
        XCTAssertEqual(Transfers.safeFileName("a\u{202E}b.txt"), "ab.txt")
        XCTAssertEqual(Transfers.safeFileName("x:y?.pdf"), "x_y_.pdf")
        XCTAssertEqual(Transfers.safeFileName(".env"), "env")
        XCTAssertEqual(Transfers.safeFileName("..."), "file")
        XCTAssertEqual(Transfers.safeFileName(String(repeating: "a", count: 300) + ".pdf").count, 200)
    }

    func testFolderParts() {
        XCTAssertEqual(Transfers.folderParts(folder: "Photos", rel: "2024/trip/a.jpg"), ["Photos", "2024", "trip"])
        XCTAssertEqual(Transfers.folderParts(folder: "Photos", rel: "a.jpg"), ["Photos"])
        XCTAssertNil(Transfers.folderParts(folder: "Photos", rel: "../a.jpg"))
        XCTAssertNil(Transfers.folderParts(folder: "Photos", rel: "a//b.jpg"))
        XCTAssertNil(Transfers.folderParts(folder: "Photos", rel: "a\\b.jpg"))
        XCTAssertNil(Transfers.folderParts(folder: "Photos", rel: "/a.jpg"))
        XCTAssertNil(Transfers.folderParts(folder: nil, rel: "a.jpg"))
        XCTAssertNil(Transfers.folderParts(folder: "..", rel: "a.jpg"))
    }

    func testFreeNameAndExtensions() {
        let taken: Set<String> = ["a.txt", "a (1).txt", "README"]
        XCTAssertEqual(Transfers.freeName("a.txt") { taken.contains($0) }, "a (2).txt")
        XCTAssertEqual(Transfers.freeName("README") { taken.contains($0) }, "README (1)")
        XCTAssertEqual(Transfers.freeName("new.pdf") { taken.contains($0) }, "new.pdf")
        XCTAssertEqual(Transfers.splitExt("a.tar.gz").stem, "a.tar")
        XCTAssertEqual(Transfers.splitExt("a.tar.gz").ext, "gz")
        XCTAssertEqual(Transfers.splitExt(".bashrc").ext, "")
    }

    func testTransferRules() {
        XCTAssertEqual(Transfers.range(from: 10, length: 5), "bytes=10-14")
        XCTAssertEqual(Transfers.nextPart(after: 1 << 20, seconds: 5), 1 << 20)
        XCTAssertEqual(Transfers.nextPart(after: 1 << 20, seconds: 0.1), 2 << 20)
        XCTAssertEqual(Transfers.nextPart(after: 1 << 20, seconds: 100), 512 << 10)
        XCTAssertEqual(Transfers.nextPart(after: Transfers.minPart, seconds: 100), Transfers.minPart)
        XCTAssertEqual(Transfers.backoff(1), 2)
        XCTAssertEqual(Transfers.backoff(2), 4)
        XCTAssertEqual(Transfers.backoff(20), 60)
        XCTAssertTrue(Transfers.validSHA(String(repeating: "ab", count: 32)))
        XCTAssertFalse(Transfers.validSHA(String(repeating: "AB", count: 32)))
        XCTAssertTrue(Transfers.validFileId("0123456789abcdef"))
        XCTAssertFalse(Transfers.validFileId("0123456789abcde/"))
        XCTAssertFalse(Transfers.fits(100, free: 256 << 20))
        XCTAssertTrue(Transfers.fits(100, free: (256 << 20) + 100))
        XCTAssertTrue(Transfers.folderNeedsSave(count: 51, total: 0))
        XCTAssertTrue(Transfers.folderNeedsSave(count: 2, total: 300 << 20))
        XCTAssertFalse(Transfers.folderNeedsSave(count: 10, total: 1 << 20))
        XCTAssertEqual(Transfers.partName(via: "pc-1", fileId: "0123456789abcdef"), "pc-1-0123456789abcdef.part")
        XCTAssertNil(Transfers.partName(via: "../pc", fileId: "0123456789abcdef"))
    }

    func testQueryEncoding() {
        XCTAssertEqual(AgentClient.query("Notes/a b&c.md"), "Notes/a%20b%26c.md")
        XCTAssertEqual(AgentClient.query("é"), "%C3%A9")
    }

    private func fileMsg(id: String, via: String = "pc1", fileId: String = "0123456789abcdef", size: Int64 = 10) -> Msg {
        Msg(id: id, type: "share", from: "pc1", fromName: "Desk", to: "ios-1", time: nil,
            body: MsgBody(kind: "file", name: "../report.pdf", size: size, fileId: fileId, via: via))
    }

    func testIncomingShareParse() {
        let s = IncomingShare.parse(fileMsg(id: "m1"))
        XCTAssertEqual(s?.name, "report.pdf")
        XCTAssertEqual(s?.via, "pc1")
        XCTAssertEqual(s?.from, "Desk")
        XCTAssertNil(IncomingShare.parse(fileMsg(id: "m2", via: "../x")))
        XCTAssertNil(IncomingShare.parse(fileMsg(id: "m3", fileId: "nothex")))
        XCTAssertNil(IncomingShare.parse(fileMsg(id: "m4", size: Transfers.maxFile + 1)))
    }

    func testInboxKeepsFilesApartFromReceived() {
        var inbox = InboxState()
        inbox.apply([fileMsg(id: "m1"), fileMsg(id: "m1"), fileMsg(id: "m2", via: "")], now: Date())
        XCTAssertEqual(inbox.files.map(\.id), ["m1"])
        XCTAssertTrue(inbox.received.isEmpty)
    }

    // MARK: quick actions

    func testQuickMenu() {
        XCTAssertEqual(QuickMenu.items(agents: [], scenes: []).map(\.kind), [.notes])
        let pc = PairedAgent(id: "pc1", name: "Desk", host: "100.64.0.1", port: 17800)
        let scenes = [
            SharedScene(id: "s0", name: "Shut all", agentId: "pc1", destructive: true),
            SharedScene(id: "s1", name: "Movie", agentId: "pc1", destructive: false),
            SharedScene(id: "s2", name: "Work", agentId: "pc1", destructive: false),
        ]
        let items = QuickMenu.items(agents: [pc], scenes: scenes)
        XCTAssertEqual(items.map(\.kind), [.notes, .send, .lock, .scene])
        XCTAssertEqual(items[2].target, "pc1")
        XCTAssertEqual(items[3].target, "s1")
    }

    func testMuteAction() {
        var d = Device(id: "pc1", name: "Desk", actions: ["mute_on", "mute_off"], volume: Volume(level: 40, muted: true))
        XCTAssertEqual(QuickMenu.muteAction(for: d), "mute_off")
        d.volume = Volume(level: 40, muted: false)
        XCTAssertEqual(QuickMenu.muteAction(for: d), "mute_on")
        d.actions = ["mute"]
        XCTAssertEqual(QuickMenu.muteAction(for: d), "mute")
        XCTAssertEqual(QuickMenu.muteAction(for: nil), "mute")
    }
}
