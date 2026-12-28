// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class VaultSyncTests: XCTestCase {
    let now = Date(timeIntervalSince1970: 10)
    let peers: Set<String> = ["pc1", "pc2"]

    func record(_ text: String = "original") -> VaultRecord {
        VaultRecord(note: VaultNote(path: "Plan.md", content: text, hash: "base", size: 8, mtime: 10), peers: peers, source: "pc1")
    }

    func testAtomicWriteRestoresAndIsolatesPairings() async throws {
        let disk = VaultDisk(root: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString))
        defer { try? FileManager.default.removeItem(at: disk.root) }
        let edit = try record().editing("offline", now: now, paired: peers)
        try disk.save(edit)
        let index = try await disk.index(paired: ["pc2"])
        XCTAssertTrue(try XCTUnwrap(index.slots["Plan.md"]).pending)
        XCTAssertEqual(try disk.read(edit.id).note.text, "offline")
        let retired = try await disk.index(paired: ["pc3"])
        XCTAssertTrue(retired.slots.isEmpty)
        XCTAssertEqual(retired.detached.first?.id, edit.id)
        let moved = edit.copy(to: "Copy.md")
        try disk.save(moved)
        let updated = try await disk.index(paired: peers)
        XCTAssertEqual(Set(updated.slots.keys), ["Copy.md"])
        XCTAssertEqual(try disk.read(edit.id).base, Vault.ifNew)
        let blocked = VaultDisk(root: disk.root.appendingPathComponent(edit.id.uuidString))
        XCTAssertThrowsError(try blocked.save(edit))
        XCTAssertEqual(try disk.read(edit.id).note.path, "Copy.md")
    }

    func testConcurrentEditAndLostReply() throws {
        let sent = try record().editing("first", now: now, paired: peers)
        let latest = try sent.editing("second", now: now, paired: peers)
        XCTAssertEqual(latest.base, "base")
        let answer = VaultNote(path: "Plan.md", content: "first", hash: "changed")
        let next = try XCTUnwrap(VaultSync.settled(sent, latest: latest, answer: answer, peer: "pc2"))
        XCTAssertEqual(next.base, "changed")
        XCTAssertEqual(next.note.text, "second")
        XCTAssertNil(VaultSync.settled(sent, latest: latest, answer: record().note, peer: "pc2"))
        guard case .accepted = VaultSync.conflict(sent, remote: answer, now: now) else { return XCTFail() }
        XCTAssertFalse(try XCTUnwrap(VaultSync.settled(sent, latest: sent, answer: answer, peer: "pc2")).pending)
        for remote in [nil, record().note] {
            guard case .copy = VaultSync.conflict(sent, remote: remote, now: now) else { return XCTFail() }
        }
        XCTAssertEqual(VaultSync.copyPath("Plan.md", occupied: ["Plan (iPhone).md"]), "Plan (iPhone 2).md")
    }

    func testTickReappliedOnlyToSameStep() throws {
        let source = "---\ntype: checklist\n---\n- [ ] Target"
        let list = try XCTUnwrap(Checklist(source))
        let step = try XCTUnwrap(list.steps.first)
        let edited = try record(source).editing(try XCTUnwrap(list.applying(.tick(step))), operation: .tick(step), now: now, paired: peers)
        let changed = source.replacingOccurrences(of: "- [ ] Target", with: "- [x] New\n- [ ] Target\nAgent text")
        let remote = VaultNote(path: "Plan.md", content: changed, hash: "other")
        guard case .reapply(let result) = VaultSync.conflict(edited, remote: remote, now: now) else { return XCTFail() }
        XCTAssertEqual(result.base, "other")
        XCTAssertEqual(result.note.text, changed.replacingOccurrences(of: "[ ]", with: "[x]"))
        for text in [source + "\n- [ ] Target", source + " changed", source + "\n  new detail"] {
            guard case .recover = VaultSync.conflict(edited, remote: record(text).note, now: now) else { return XCTFail() }
        }
        guard case .accepted = VaultSync.conflict(edited, remote: record(result.note.text).note, now: now) else { return XCTFail() }
    }

    func testDeletionAndIncompleteResponses() throws {
        let old = record()
        let local = ["Plan.md": VaultSlot(old)]
        let partial = try JSONDecoder().decode(VaultTree.self, from: Data(#"{"entries":[{"path":"Other.md","kind":"note"},42]}"#.utf8))
        XCTAssertFalse(partial.complete)
        XCTAssertEqual(VaultSync.plan(local: local, remote: partial.entries, peer: "pc1", complete: partial.complete),
                       VaultSync.Plan(fetch: ["Other.md"]))
        XCTAssertEqual(VaultSync.plan(local: local, remote: [], peer: "pc1", complete: true).drop, ["Plan.md"])
        XCTAssertTrue(VaultSync.plan(local: local, remote: [], peer: "pc2", complete: true).drop.isEmpty)
        XCTAssertTrue(VaultSync.plan(local: local, remote: [old.entry], peer: "pc1", complete: true).fetch.isEmpty)
        XCTAssertEqual(VaultSync.plan(local: local, remote: [old.entry], peer: "pc2", complete: true).fetch, ["Plan.md"])
        let edit = try old.editing("pending", now: now, paired: peers)
        for remote in [[], [old.entry]] {
            XCTAssertEqual(VaultSync.plan(local: ["Plan.md": VaultSlot(edit)], remote: remote, peer: "pc1", complete: true), VaultSync.Plan())
        }
    }

    func testDraftRecoveryAndUnreadableFile() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: file) }
        let drafts = NoteDrafts(file: file)
        let legacy = NoteDraft(path: "old.md", base: "old", text: "draft", at: now)
        try JSONEncoder().encode([legacy]).write(to: file)
        for i in 1...51 { try drafts.put(NoteDraft(path: "\(i).md", base: "h", text: "", at: now)) }
        XCTAssertEqual(drafts.draft("old.md"), legacy)
        try Data("unreadable".utf8).write(to: file)
        XCTAssertThrowsError(try drafts.put(legacy))
        XCTAssertEqual(try Data(contentsOf: file), Data("unreadable".utf8))
    }

    func testLocalSearchAndLimits() throws {
        let entry = VaultEntry(path: "Work/Plan.md", kind: "note", tags: ["project/mobile"])
        XCTAssertNotNil(VaultSearch("in:work tag:project \"two words\" -none").hit(entry, text: "Two words here"))
        XCTAssertNil(VaultSearch("#project -draft").hit(entry, text: "a draft"))
        let client = AgentClient(host: "100.64.0.1", port: 1234, tailscaleUp: { true })
        let req = try client.vaultUploadRequest(name: "two words.jpg", size: Vault.maxFile, unpack: false, folder: "")
        XCTAssertEqual(req.value(forHTTPHeaderField: "X-Orbit-Name"), "two%20words.jpg")
        XCTAssertEqual(req.url?.path, "/api/vault/upload")
        XCTAssertThrowsError(try client.vaultUploadRequest(name: "big", size: Vault.maxFile + 1, unpack: true, folder: ""))
        XCTAssertEqual(Vault.attachment("Files/pic.jpg"), "![[Files/pic.jpg]]")
        XCTAssertEqual(Vault.appended("link", to: "before"), "before\nlink\n")
    }
}

extension VaultSyncTests {
    func testPendingPairingsAndChecklistCopy() throws {
        XCTAssertEqual(VaultSync.order(["new", "old"], selected: "new", pending: [["old"]]), ["old", "new"])
        XCTAssertEqual(VaultSync.order(["a", "b"], selected: "b", pending: []), ["b", "a"])
        let expired = "---\ntype: checklist\nmade: 2020-01-01\nkeep: 1\n---\n- [x] Done"
        let copy = record(expired).copy(to: "Plan (iPhone).md")
        XCTAssertEqual(Checklist(copy.note.text)?.info.keep, 0)
        XCTAssertEqual(copy.base, Vault.ifNew)
        XCTAssertThrowsError(try record().editing("unsent", now: now, paired: []))
        var invalid = record()
        invalid.note.hash = ""
        XCTAssertThrowsError(try invalid.editing("unsafe", now: now, paired: peers))
    }
}

extension VaultSyncTests {
    func testReplayCapturesAfterLostReplyAndConcurrentAppend() throws {
        let line = "- 10:30 Call back\n  before lunch"
        let before = record("First\n")
        let first = try before.editing(Vault.appended(line, to: before.note.text), operation: .append(line), now: now, paired: peers)
        let other = VaultNote(path: "Plan.md", content: "First\nPC edit\n", hash: "p1")
        guard case .reapply(let rebased) = VaultSync.conflict(first, remote: other, now: now) else { return XCTFail() }
        XCTAssertEqual(rebased.base, "p1")
        XCTAssertEqual(rebased.note.text, "First\nPC edit\n\(line)\n")
        let delivered = VaultNote(path: "Plan.md", content: rebased.note.text + "Later edit\n", hash: "p2")
        guard case .accepted(let answer) = VaultSync.conflict(rebased, remote: delivered, now: now) else { return XCTFail() }
        XCTAssertEqual(answer, delivered)

        let twice = try first.editing(Vault.appended(line, to: first.note.text), operation: .append(line), now: now, paired: peers)
        let restored = try JSONDecoder().decode(VaultRecord.self, from: JSONEncoder().encode(twice))
        guard case .reapply(let remaining) = VaultSync.conflict(restored, remote: delivered, now: now) else { return XCTFail() }
        XCTAssertEqual(remaining.note.text, delivered.text + line + "\n")
        let confirmed = try XCTUnwrap(VaultSync.settled(first, latest: twice,
            answer: VaultNote(path: "Plan.md", content: first.note.text, hash: "first"), peer: "pc1"))
        XCTAssertEqual(confirmed.operations, [.append(line, occurrence: 2)])
        XCTAssertEqual(confirmed.base, "first")
        let freeText = try twice.editing("Rewrite", now: now, paired: peers)
        guard case .copy = VaultSync.conflict(freeText, remote: other, now: now) else { return XCTFail() }
    }

    func testChecklistOperationsReplayTogetherAndOnlyOnce() throws {
        let source = "---\ntype: checklist\nkeep: 7\n---\n- [ ] One\n"
        var local = record(source)
        let step = try XCTUnwrap(Checklist(source)?.steps.first)
        for operation in [VaultOperation.tick(step), .add("Second"), .keep(0)] {
            let result = try XCTUnwrap(Checklist(local.note.text)?.applying(operation))
            local = try local.editing(result, operation: operation, now: now, paired: peers)
        }
        let changed = source.replacingOccurrences(of: "- [ ]", with: "- [x] Before\n- [ ]")
        guard case .reapply(let merged) = VaultSync.conflict(local, remote: record(changed).note, now: now) else { return XCTFail() }
        XCTAssertEqual(merged.note.text, "---\ntype: checklist\nkeep: 0\n---\n- [x] Before\n- [x] One\n- [ ] Second\n")
        let newer = record(merged.note.text + "- [ ] Later\n").note
        guard case .accepted(let answer) = VaultSync.conflict(merged, remote: newer, now: now) else { return XCTFail() }
        XCTAssertEqual(answer, newer)
    }

    func testIndexKeepsBadFilesAndContinuesAcrossRestarts() async throws {
        let disk = VaultDisk(root: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString))
        defer { try? FileManager.default.removeItem(at: disk.root) }
        let clean = record("Other version")
        var other = record("Readable")
        other.note.path = "Good.md"
        let pending = try record().editing("unsent", now: now, paired: peers)
        try disk.save(clean)
        try disk.save(other)
        try disk.save(pending)
        let bad = Data("broken".utf8)
        try bad.write(to: disk.root.appendingPathComponent("tree.json"))
        try bad.write(to: disk.root.appendingPathComponent(UUID().uuidString))
        for _ in 0..<2 {
            let index = try await disk.index(paired: peers)
            XCTAssertEqual(index.slots.count, 2)
            XCTAssertEqual(index.slots["Good.md"]?.id, other.id)
            XCTAssertEqual(index.slots["Plan.md"]?.id, pending.id)
            XCTAssertEqual(index.recovery.count, 3)
            let duplicate = try XCTUnwrap(index.recovery.first(where: { $0.notePath != nil }))
            XCTAssertEqual(try disk.recoveredText(duplicate), "Other version")
            for file in index.recovery where file.notePath == nil {
                XCTAssertEqual(try Data(contentsOf: file.file), bad)
            }
            try disk.save(VaultDisk.Snapshot(peer: "pc1", entries: [other.entry]))
        }
    }

    func testSharePickerSearch() {
        let note = VaultEntry(path: "Travel/Plan.md", kind: "note", title: "Weekend")
        XCTAssertEqual(Vault.notesMatching(" week ", in: [note]), [note])
        XCTAssertEqual(Vault.notesMatching("travel/pl", in: [note]), [note])
        XCTAssertTrue(Vault.notesMatching("work", in: [note]).isEmpty)
    }
}

extension VaultSyncTests {
    func testRegularTaskReplaySkipsFences() throws {
        let edit = try XCTUnwrap(Markdown.taskEdit("- [ ] task", index: 0))
        let other = "~~~\n- [ ] task\n~~~\n- [ ] Added\n- [ ] task"
        let expected = "~~~\n- [ ] task\n~~~\n- [ ] Added\n- [x] task"
        XCTAssertEqual(edit.operation.replay(on: other, now: now), expected)
        XCTAssertEqual(edit.operation.replay(on: expected, now: now), expected)
        XCTAssertNil(edit.operation.replay(on: other + "\n- [ ] task", now: now))
    }
}
