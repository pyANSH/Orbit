// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.time.Instant
import java.time.LocalDateTime
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class VaultSyncTest {
    private fun local(path: String, hash: String = "h", mtime: Long = 10, size: Long = 5) = VaultLocalNote(path, hash, mtime, size, mtime, path)
    private fun remote(path: String, mtime: Long = 10, size: Long = 5, kind: String = "note") = VaultEntry(path, kind, size, mtime)

    @Test fun planFetchesWhatChangedAndDropsWhatIsGone() {
        val have = listOf(local("Same.md"), local("Newer.md"), local("Resized.md"), local("Gone.md"), local("Mine.md", hash = ""), local("Editing.md"))
        val tree = listOf(
            remote("Same.md"), remote("Newer.md", mtime = 11), remote("Resized.md", size = 6), remote("New.md"),
            remote("Editing.md", mtime = 99), remote("Files", kind = "folder"), remote("Files/a.pdf", kind = "file"),
        )
        val plan = VaultSync.plan(have, tree, pending = setOf("Mine.md", "Editing.md"))
        // Files and folders are never fetched; a note with an edit waiting is left to the send; an unchanged one is skipped.
        assertEquals(listOf("Newer.md", "Resized.md", "New.md"), plan.fetch.map { it.path })
        // "Mine.md" was made on the phone and isn't on the PC yet: it stays.
        assertEquals(listOf("Gone.md"), plan.drop)
    }

    @Test fun planFirstSyncAndNothingToDo() {
        val tree = listOf(remote("A.md"), remote("B/C.md"))
        assertEquals(listOf("A.md", "B/C.md"), VaultSync.plan(emptyList(), tree, emptySet()).fetch.map { it.path })
        val same = VaultSync.plan(listOf(local("A.md"), local("B/C.md")), tree, emptySet())
        assertTrue(same.fetch.isEmpty() && same.drop.isEmpty())
        // A copy that never got a PC hash (a download cut short) is fetched again even when mtime and size agree.
        assertEquals(listOf("A.md"), VaultSync.plan(listOf(local("A.md", hash = "")), listOf(remote("A.md")), emptySet()).fetch.map { it.path })
    }

    @Test fun queueKeepsOrderAndTheHashAnEditStartedFrom() {
        var q = emptyList<VaultEdit>()
        q = VaultSync.enqueue(q, "A.md", VaultEdit.WRITE, "a1", "hashA", 1)
        q = VaultSync.enqueue(q, "B.md", VaultEdit.WRITE, "b1", Vault.IF_NEW, 2)
        q = VaultSync.enqueue(q, "A.md", VaultEdit.WRITE, "a2", "ignored: the first base counts", 3)
        q = VaultSync.enqueue(q, "C.md", VaultEdit.APPEND, "- 09:41 one", "", 4)
        assertEquals(listOf("A.md", "B.md", "C.md"), VaultSync.sendOrder(q).map { it.path })
        val a = q.first { it.path == "A.md" }
        assertEquals("a2", a.text)
        assertEquals("hashA", a.baseHash)
        assertEquals(1, a.rev)
        assertEquals(Vault.IF_NEW, q.first { it.path == "B.md" }.baseHash)
        // Ids only grow, also after the head of the queue left.
        q = VaultSync.settled(q, a, "hashA2")
        q = VaultSync.enqueue(q, "D.md", VaultEdit.WRITE, "d", "x", 5)
        assertEquals(listOf("B.md", "C.md", "D.md"), VaultSync.sendOrder(q).map { it.path })
        assertEquals(q.map { it.id }.sorted(), q.map { it.id })
        assertEquals(q.map { it.id }.distinct(), q.map { it.id })
    }

    @Test fun queueFoldsAppendsAndWrites() {
        var q = VaultSync.enqueue(emptyList(), "Inbox/d.md", VaultEdit.APPEND, "- 09:41 one", "", 1)
        q = VaultSync.enqueue(q, "Inbox/d.md", VaultEdit.APPEND, "- 09:42 two", "", 2)
        assertEquals("- 09:41 one\n- 09:42 two", q.single().text)
        assertEquals(VaultEdit.APPEND, q.single().kind)
        // Editing the whole note afterwards: one write that already holds the appended lines.
        q = VaultSync.enqueue(q, "Inbox/d.md", VaultEdit.WRITE, "- 09:41 one\n- 09:42 two\nmore\n", "h1", 3)
        assertEquals(VaultEdit.WRITE, q.single().kind)
        assertEquals("h1", q.single().baseHash)
        // A capture while a write waits goes into that write.
        q = VaultSync.enqueue(q, "Inbox/d.md", VaultEdit.APPEND, "- 09:50 three", "", 4)
        assertEquals("- 09:41 one\n- 09:42 two\nmore\n- 09:50 three\n", q.single().text)
        assertEquals("h1", q.single().baseHash)
    }

    @Test fun queueSkipsRefusedEditsAndKeepsNewerText() {
        var q = VaultSync.enqueue(emptyList(), "A.md", VaultEdit.WRITE, "a1", "h0", 1)
        q = VaultSync.enqueue(q, "B.md", VaultEdit.WRITE, "b1", "h0", 2)
        val refused = q.map { if (it.path == "A.md") it.copy(error = "bad name") else it }
        assertEquals(listOf("B.md"), VaultSync.sendOrder(refused).map { it.path })
        // Editing a refused note again gives it another go.
        assertNull(VaultSync.enqueue(refused, "A.md", VaultEdit.WRITE, "a2", "h0", 3).first { it.path == "A.md" }.error)

        // Sent "a1"; the user typed "a2" while it travelled: "a2" stays, now based on what the PC has.
        val sent = q.first { it.path == "A.md" }
        val later = VaultSync.enqueue(q, "A.md", VaultEdit.WRITE, "a2", "h0", 3)
        val after = VaultSync.settled(later, sent, "h1")
        assertEquals("a2", after.first { it.path == "A.md" }.text)
        assertEquals("h1", after.first { it.path == "A.md" }.baseHash)
        // Nothing typed meanwhile: it leaves the queue.
        assertEquals(listOf("B.md"), VaultSync.settled(q, sent, "h1").map { it.path })
    }

    @Test fun appendedMatchesThePc() {
        assertEquals("- a\n", VaultSync.appended("", "- a"))
        assertEquals("x\n- a\n", VaultSync.appended("x", "- a"))
        assertEquals("x\n\n# H\n", VaultSync.appended("x\n", "# H"))
    }

    @Test fun conflictNames() {
        val at = LocalDateTime.of(2026, 11, 14, 15, 30)
        assertEquals("Trip/Plan (conflict 2026-11-14 1530 Pixel 9).md", VaultSync.conflictPath("Trip/Plan.md", at, "Pixel 9"))
        assertEquals("Plan (conflict 2026-11-14 1530 Pixel 9 2).md", VaultSync.conflictPath("Plan.md", at, "Pixel 9", 2))
        // Names a vault can't store are cleaned; nothing left → "phone".
        assertEquals("a.b (conflict 2026-11-14 1530 Ann s phone).md", VaultSync.conflictPath("a.b.md", at, "Ann's/phone".replace("'", ":")))
        assertEquals("N (conflict 2026-11-14 1530 phone).md", VaultSync.conflictPath("N.md", at, " ?? "))
        // Long names stay within the PC's 120-byte limit and keep the mark and the extension.
        val long = VaultSync.conflictPath("x/" + "é".repeat(100) + ".md", at, "A".repeat(50))
        val name = long.substringAfterLast('/')
        assertTrue(name.toByteArray().size <= 120, name)
        assertTrue(name.endsWith(" (conflict 2026-11-14 1530 " + "A".repeat(30) + ").md"))
        assertTrue(long.startsWith("x/é"))
        // A conflict copy of a conflict copy is still a legal, different name.
        val twice = VaultSync.conflictPath(VaultSync.conflictPath("Plan.md", at, "P"), at, "P")
        assertEquals("Plan (conflict 2026-11-14 1530 P) (conflict 2026-11-14 1530 P).md", twice)
    }

    @Test fun newNotePaths() {
        assertEquals("Inbox/Shopping list.md", VaultSync.newNotePath("Inbox", " Shopping list.md "))
        assertEquals("a b.md", VaultSync.newNotePath("", "a/b"))
        assertNull(VaultSync.newNotePath("", " .. "))
    }

    @Test fun hashIsThePcs() {
        assertEquals("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", VaultSync.sha256(""))
        assertEquals("2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae", VaultSync.sha256("foo"))
    }

    @Test fun statusWords() {
        val now = Instant.ofEpochMilli(1_000_000_000)
        val twoMin = now.toEpochMilli() - 125_000
        assertEquals("Synced · 2 min ago via Desktop", VaultSync.statusText(VaultStatus(syncedAt = twoMin, viaName = "Desktop", online = true), now))
        assertEquals("Offline — 3 edits waiting", VaultSync.statusText(VaultStatus(syncedAt = twoMin, online = false, pending = 3), now))
        assertEquals("Offline — 1 edit waiting", VaultSync.statusText(VaultStatus(online = false, pending = 1), now))
        assertEquals("Offline · synced 2 min ago", VaultSync.statusText(VaultStatus(syncedAt = twoMin, online = false), now))
        assertEquals("Syncing 12 of 80…", VaultSync.statusText(VaultStatus(syncing = true, done = 12, total = 80, pending = 2), now))
        assertEquals("Syncing…", VaultSync.statusText(VaultStatus(syncing = true), now))
        assertEquals("Desk says no", VaultSync.statusText(VaultStatus(error = "Desk says no", online = false, pending = 2), now))
        assertEquals("1 edit couldn't be sent", VaultSync.statusText(VaultStatus(online = true, failed = 1, syncedAt = twoMin), now))
        assertEquals("Not synced yet", VaultSync.statusText(VaultStatus(), now))
    }

    @Test fun pcOrderPrefersTheOneAskedForThenOnlineThenLastGood() {
        val paired = listOf("a", "b", "c", "d")
        assertEquals(listOf("c", "b", "a", "d"), VaultSync.pcOrder(paired, lastGood = "c", online = setOf("b", "c")))
        assertEquals(listOf("d", "c", "b", "a"), VaultSync.pcOrder(paired, lastGood = "c", online = setOf("b", "c"), preferred = "d"))
        // The last good one is first among the ones that aren't known to be online, too.
        assertEquals(listOf("c", "a", "b", "d"), VaultSync.pcOrder(paired, lastGood = "c", online = emptySet()))
    }

    @Test fun readsTitleTagsPropsAndLinks() {
        val note = "---\ntitle: \"My trip\"\ntags: [travel, 2026/italy]\nstatus: doing\npeople:\n  - Ann\n  - Bo\n---\n# Heading\nSee [[Plan|the plan]], ![[map.png]] and [old](Old%20note.md). #todo not#this `#code`\n```\n#nope\n```\n"
        assertEquals("My trip", VaultLocal.title("x/File.md", note))
        assertEquals(listOf("travel", "2026/italy", "todo"), VaultLocal.tags(note))
        assertEquals(listOf("title" to "My trip", "tags" to "travel, 2026/italy", "status" to "doing", "people" to "Ann, Bo"), VaultLocal.props(note))
        assertEquals(listOf("Plan", "map.png", "Old note.md"), VaultLocal.linkTargets(note))
        assertEquals("Heading", VaultLocal.title("x/File.md", "intro\n# Heading\n"))
        assertEquals("File", VaultLocal.title("x/File.md", "no heading"))
        assertTrue(VaultLocal.props("---\nnever closed\n").isEmpty())
    }

    @Test fun resolvesLinksAndBacklinks() {
        val links = VaultLinks(listOf("Plan.md", "Trip/Plan.md", "Trip/Day 1.md", "Files/map.png", "Deep/er/Note.md"))
        assertEquals("Trip/Plan.md", links.resolve("Plan", from = "Trip/Day 1.md")) // the neighbour first
        assertEquals("Plan.md", links.resolve("Plan", from = "Other.md"))
        assertEquals("Trip/Day 1.md", links.resolve("trip/day 1"))
        assertEquals("Files/map.png", links.resolve("map.png", from = "Trip/Day 1.md"))
        assertEquals("Deep/er/Note.md", links.resolve("Note"))
        assertEquals("Plan.md", links.resolve("../Plan.md", from = "Trip/Day 1.md"))
        assertNull(links.resolve("Nope"))
        val docs = mapOf("Trip/Day 1.md" to "see [[Plan]]", "Other.md" to "see [[Plan]] and [x](Trip/Plan.md)", "Plan.md" to "[[Plan]]")
        assertEquals(listOf("Other.md"), links.backlinks("Plan.md", docs))
        assertEquals(listOf("Other.md", "Trip/Day 1.md"), links.backlinks("Trip/Plan.md", docs))
    }

    @Test fun linksInPropertiesComeFirst() {
        val note = "---\ncompany: \"[[Acme|the shop]]\"\nabout:\n  - '[[Ann]]'\n  - see [[Plan#Later]]\n---\n[[Body]] and [[Acme]]\n"
        assertEquals(listOf("Acme", "Ann", "Plan", "Body"), VaultLocal.linkTargets(note))
        val links = VaultLinks(listOf("CRM/Acme.md", "Ada.md"))
        assertEquals(listOf("Ada.md"), links.backlinks("CRM/Acme.md", mapOf("Ada.md" to note, "CRM/Acme.md" to "")))
    }

    /** As the PC resolves them (docs/NOTES.md): the folders of a partial path count, and ./ and ../ never leave the note's side. */
    @Test fun partialPathsAndRelativeTargets() {
        val links = VaultLinks(listOf("Longer folder/Note.md", "a/b/Note.md", "x/y/Note.md", "Cal.com.md"))
        assertEquals("a/b/Note.md", links.resolve("Note")) // the shortest path, not the fewest folders
        assertEquals("x/y/Note.md", links.resolve("y/Note"))
        assertNull(links.resolve("nowhere/Note"))
        assertNull(links.resolve("./Note", from = "a/Other.md"))
        assertNull(links.resolve("../../Note", from = "a/Other.md"))
        assertEquals("Cal.com.md", links.resolve("Cal.com", from = "a/b/Note.md"))
    }

    private val docs = listOf(
        VaultSearch.Doc("Trip/Italy.md", "note", "Italy plan", listOf("travel/italy"), 30, "---\nx: 1\n---\nFly to Rome on Monday. The romantic part: Trastevere at night.\n\nBook the train to Florence."),
        VaultSearch.Doc("Work/Roadmap.md", "note", "Roadmap", listOf("work"), 20, "Q1: ship sync. Q2: rome office move."),
        VaultSearch.Doc("Inbox/2026-11-14.md", "note", "2026-11-14", emptyList(), 40, "- 09:41 call the plumber\n- 10:02 Rome flights are cheap"),
        VaultSearch.Doc("Files/rome-map.pdf", "file", "rome-map.pdf", emptyList(), 10, ""),
    )

    @Test fun searchMatchesWordsPhrasesTagsFoldersAndExclusions() {
        fun find(q: String) = VaultSearch.search(docs, VaultSearch.parse(q)).map { it.path }
        // Every word must match, at a word start (prefix), in any case; files match by name.
        assertEquals(setOf("Trip/Italy.md", "Work/Roadmap.md", "Inbox/2026-11-14.md", "Files/rome-map.pdf"), find("rome").toSet())
        assertEquals(listOf("Trip/Italy.md"), find("rom train"))
        assertTrue(find("ome").isEmpty()) // not inside a word
        assertEquals(listOf("Inbox/2026-11-14.md"), find("\"rome flights\""))
        assertEquals(listOf("Work/Roadmap.md", "Inbox/2026-11-14.md", "Files/rome-map.pdf").toSet(), find("rome -monday").toSet())
        assertEquals(listOf("Trip/Italy.md"), find("tag:travel"))
        assertEquals(listOf("Trip/Italy.md"), find("#travel/italy rome"))
        assertEquals(listOf("Work/Roadmap.md"), find("rome in:work"))
        assertEquals(listOf("Work/Roadmap.md"), find("path:Work"))
        assertTrue(find("   ").isEmpty())
        // A title match ranks above text matches.
        assertEquals("Trip/Italy.md", find("italy").first())
        assertEquals("Work/Roadmap.md", find("roadmap").first())
    }

    @Test fun searchSnippetsAndHighlights() {
        val hit = VaultSearch.search(docs, VaultSearch.parse("florence")).single()
        assertTrue("Florence" in hit.snippet)
        assertFalse("x: 1" in hit.snippet) // front matter is not shown
        assertFalse('\n' in hit.snippet)
        assertEquals(listOf("Florence"), hit.snippetMatches.map { hit.snippet.substring(it.first, it.last + 1) })
        assertEquals(listOf("Italy"), VaultSearch.search(docs, VaultSearch.parse("italy")).first().let { h -> h.titleMatches.map { h.title.substring(it.first, it.last + 1) } })

        val text = "Rome, rome and ROMANTIC chrome; the Rome flights"
        assertEquals(listOf("Rome", "rome", "ROM", "Rome flights"), VaultSearch.matches(text, listOf("rom", "rome", "rome flights")).map { text.substring(it.first, it.last + 1) })
        assertTrue(VaultSearch.matches("abc", listOf("")).isEmpty())
        assertEquals(listOf("rom", "rome train"), VaultSearch.parse("Rom \"Rome train\" -x tag:t in:f").let { it.phrases + it.words }.sorted())
        // No match in the text (a title or tag hit): the snippet is the note's beginning.
        assertTrue(VaultSearch.snippet("# Title\nFirst line of the note", listOf("zzz")).first.startsWith("Title"))
    }

    // ---- bulk import ----

    private class Node(val name: String, val children: List<Node>? = null)

    @Test fun folderWalkKeepsRelativePaths() {
        val root = Node("My Vault", listOf(
            Node("b.md"),
            Node("A", listOf(Node("deep", listOf(Node("x.png"), Node(".hidden.md"))), Node("a.md"), Node("empty", emptyList()))),
            Node(".obsidian", listOf(Node("app.json"))),
            Node(".DS_Store"),
            Node("__MACOSX", listOf(Node("junk"))),
            Node("we/ird\\name.md"),
        ))
        val found = VaultImport.walk(root, root.name, isDir = { it.children != null }, name = { it.name }, children = { it.children.orEmpty() })
        assertEquals(
            listOf("My Vault/A/a.md", "My Vault/A/deep/x.png", "My Vault/b.md", "My Vault/we ird name.md"),
            found.map { it.path },
        )
        assertEquals("x.png", found[1].node.name)
        // A cap, so a wrongly picked storage root can't queue the whole phone.
        assertEquals(2, VaultImport.walk(root, root.name, { it.children != null }, { it.name }, { it.children.orEmpty() }, max = 2).size)
        // A folder whose own name can't be used still imports its files.
        assertEquals(listOf("b.md"), VaultImport.walk(Node(".x", listOf(Node("b.md"))), ".x", { it.children != null }, { it.name }, { it.children.orEmpty() }).map { it.path })
    }

    @Test fun folderWalkSurvivesLoops() {
        lateinit var loop: Node
        val kids = mutableListOf<Node>()
        loop = Node("loop", kids)
        kids += loop
        kids += Node("f.md")
        val found = VaultImport.walk(loop, "loop", { it.children != null }, { it.name }, { it.children.orEmpty() }, max = 100)
        assertTrue(found.isNotEmpty() && found.size <= 100)
    }

    @Test fun zipDetection() {
        val pk = byteArrayOf('P'.code.toByte(), 'K'.code.toByte(), 3, 4, 20, 0)
        val emptyZip = byteArrayOf('P'.code.toByte(), 'K'.code.toByte(), 5, 6)
        assertTrue(VaultImport.isZip("Export-1234.zip"))
        assertTrue(VaultImport.isZip("EXPORT.ZIP", "application/octet-stream", pk))
        assertTrue(VaultImport.isZip("vault.zip", null, emptyZip))
        assertTrue(VaultImport.isZip("download", "application/zip", pk))
        // Named .zip but not one inside.
        assertFalse(VaultImport.isZip("notes.zip", "application/zip", "<html>".toByteArray()))
        assertFalse(VaultImport.isZip("notes.zip", null, byteArrayOf()))
        // Zip inside, but their own kind of file: they stay files.
        assertFalse(VaultImport.isZip("report.docx", "application/zip", pk))
        assertFalse(VaultImport.isZip("book.epub", null, pk))
        assertFalse(VaultImport.isZip("app.apk", "application/vnd.android.package-archive", pk))
        assertFalse(VaultImport.isZip("notes.md", "text/markdown"))
        assertFalse(VaultImport.isZip("archive.zip.md"))
    }

    @Test fun importResultWords() {
        val r = decodeJsonOrNull<VaultImportResult>("""{"folder":"Imported/2026-11-14 1530","imported":12,"skipped":[{"path":".obsidian/app.json","reason":"hidden"}]}""")!!
        assertEquals("Imported 12 files into Imported/2026-11-14 1530 · 1 skipped", VaultImport.resultText(r))
        assertEquals("Imported 1 file into X", VaultImport.resultText(VaultImportResult("X", 1)))
        assertEquals(".obsidian/app.json", r.skipped.single().path)
    }
}
