// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.JsonPrimitive
import java.time.LocalDate
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

class VaultTest {
    @Test fun decodesNoteAndTree() {
        val n = decodeJsonOrNull<VaultNote>(
            """{"path":"Inbox/Idea.md","title":"Idea","content":"---\nstatus: doing\n---\n# Idea","props":{"status":"doing","n":3,"tags":["a","b"],"done":true},
               "propOrder":["status"],"tags":["idea"],"links":[{"target":"Welcome","path":"Welcome.md"},{"target":"Nope"}],
               "backlinks":[{"path":"Home.md","title":"Home"}],"hash":"abc","size":10,"mtime":1700000000000,"extra":1}""",
        )!!
        assertEquals("Idea", n.title)
        assertEquals("doing", Vault.propText(n.props["status"]))
        assertEquals("3", Vault.propText(n.props["n"]))
        assertEquals("a, b", Vault.propText(n.props["tags"]))
        assertEquals("yes", Vault.propText(n.props["done"]))
        assertEquals("Welcome.md", Markdown.resolve("Welcome", n.links))
        assertNull(Markdown.resolve("Nope", n.links))
        val t = decodeJsonOrNull<VaultTree>("""{"entries":[{"path":"Files","kind":"folder"},{"path":"Files/a.pdf","kind":"file","size":5},
            {"path":"B.md","kind":"note","title":"Bee"},{"path":"a","kind":"folder"}]}""")!!
        assertEquals(listOf("a", "Files", "Bee"), Vault.children(t.entries, "").map { it.label })
        assertEquals(listOf("a.pdf"), Vault.children(t.entries, "Files").map { it.label })
        assertEquals("2.5", Vault.propText(JsonPrimitive(2.5)))
    }

    @Test fun captureAndPaths() {
        assertEquals("Inbox/2026-11-14.md", Vault.inboxPath(LocalDate.of(2026, 11, 14)))
        assertEquals("- 09:41 buy milk\n  and eggs", Vault.captureLine("buy milk\nand eggs\n", "09:41"))
        assertTrue("allow Files" in Vault.errorText(403, "this device may not use files", "Desk"))
        assertTrue("changed" in Vault.errorText(409, "x", "Desk"))
        assertTrue(Vault.isImage("Files/a.PNG"))
    }

    @Test fun blocks() {
        val b = Markdown.parse(
            "---\ntitle: x\n---\n# Title\n\nSome *text* here\ncontinues.\n\n- one\n  - nested\n- [x] done\n1. first\n> quoted\n\n```\ncode <b>\n```\n---\n| a | b |\n|---|---|\n| 1 | 2 |\n",
        )
        assertEquals(MdBlock.Heading(1, listOf(MdSpan("Title"))), b[0])
        val p = b[1] as MdBlock.Paragraph
        assertEquals(listOf(MdSpan("Some "), MdSpan("text", italic = true), MdSpan(" here continues.")), p.spans)
        assertEquals(MdBlock.Item(0, "•", null, listOf(MdSpan("one"))), b[2])
        assertEquals(1, (b[3] as MdBlock.Item).depth)
        assertEquals(true, (b[4] as MdBlock.Item).checked)
        assertEquals("1.", (b[5] as MdBlock.Item).marker)
        assertEquals(MdBlock.Quote(listOf(MdSpan("quoted"))), b[6])
        assertEquals(MdBlock.Code("code <b>"), b[7])
        assertEquals(MdBlock.Rule, b[8])
        val table = b[9] as MdBlock.Table
        assertEquals(2, table.rows.size)
        assertEquals("2", table.rows[1][1][0].text)
    }

    @Test fun longerFencesKeepInnerFences() {
        val b = Markdown.parse("````md\n```kotlin\nval x = 1\n```\n````\nafter\n")
        assertEquals(MdBlock.Code("```kotlin\nval x = 1\n```"), b[0])
        assertEquals(MdBlock.Paragraph(listOf(MdSpan("after"))), b[1])
        // A line that only starts with a fence (``` x) does not close the block; ~~~ does not close ```.
        val c = Markdown.parse("```\n``` not a close\n~~~\n```\n")
        assertEquals(listOf<MdBlock>(MdBlock.Code("``` not a close\n~~~")), c)
        assertEquals(null, Markdown.fenceOf("``a"))
        assertEquals(null, Markdown.fenceOf("``` has ` tick"))
        assertEquals("~~~~", Markdown.fenceOf("~~~~ info"))
        assertEquals("- [x] b", Markdown.toggleTask("````\n```\n- [ ] a\n````\n- [ ] b", 0)!!.lines().last())
    }

    @Test fun inlineLinksAreSafe() {
        val s = Markdown.inline("See [[Ideas|my ideas]], ![[pic.png]], [x](javascript:alert(1)) [web](https://a.b/c) [n](Specs/Spec%20One.md) #tag/sub https://x.y/z. and `**not bold**` and **bold** a*b")
        val links = s.mapNotNull { it.link }
        assertEquals(
            listOf(MdTarget.Note("Ideas"), MdTarget.Picture("pic.png", "", wiki = true), MdTarget.Url("https://a.b/c"), MdTarget.Note("Specs/Spec One.md"),
                MdTarget.Tag("tag/sub"), MdTarget.Url("https://x.y/z")),
            links,
        )
        assertEquals("my ideas", s.first { it.link == MdTarget.Note("Ideas") }.text)
        assertTrue(s.none { (it.link as? MdTarget.Url)?.href?.contains("javascript") == true }) // javascript: is never a link
        assertTrue(s.any { it.code && it.text == "**not bold**" })
        assertTrue(s.any { it.bold && it.text == "bold" })
        assertTrue(s.last().text.endsWith("a*b")) // a lone * stays text
        assertNull(Markdown.target("data:text/html,x"))
        assertNull(Markdown.target("intent://x"))
        assertTrue(Markdown.inline("snake_case_name").single().text == "snake_case_name")
        assertTrue(Markdown.inline("issue #12").none { it.link != null })
    }

    /** A link to another scheme shows as its plain text, with no stray ")" (end to end test, 5.1.1). */
    @Test fun anUnsafeLinkIsItsTextOnly() {
        val s = Markdown.inline("[link](javascript:alert(3)) after")
        assertEquals("link after", s.joinToString("") { it.text })
        assertTrue(s.none { it.link != null })
        val wiki = Markdown.inline("[Foo](https://en.wikipedia.org/wiki/Foo_(bar)).")
        assertEquals(MdTarget.Url("https://en.wikipedia.org/wiki/Foo_(bar)"), wiki.first().link)
        assertEquals("Foo.", wiki.joinToString("") { it.text })
    }

    @Test fun htmlStaysText() {
        val b = Markdown.parse("<script>alert(1)</script>\n<img src=x onerror=alert(1)>")
        val text = (b.single() as MdBlock.Paragraph).spans.joinToString("") { it.text }
        assertEquals("<script>alert(1)</script> <img src=x onerror=alert(1)>", text)
    }
}

class VaultApkTest {
    @org.junit.Test
    fun apkByExtension() {
        kotlin.test.assertTrue(Vault.isApk("Orbithread-phone.apk"))
        kotlin.test.assertTrue(Vault.isApk("Orbithread-phone (1).APK"))
        kotlin.test.assertFalse(Vault.isApk("Orbit.exe"))
        kotlin.test.assertFalse(Vault.isApk("apk"))
        kotlin.test.assertFalse(Vault.isApk("notes.apk.md"))
    }
}
