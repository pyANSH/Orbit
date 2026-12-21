// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.File
import java.time.Instant
import java.time.ZoneOffset
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class ChecklistTest {
    private val note = """---
type: checklist
made: 2026-12-12T13:40:00Z
by: Claude Code
keep: 7
---
# Set up the new laptop

Do these in order.

- [ ] Sign in to Wi-Fi
  The password is on the router.
  Ask Sam if it changed.
- [x] Install Orbithread
Some text between steps.
- [ ] Pair the phone

```
- [ ] not a step, it is code
```
* [X] Done with a star
"""

    private val made = Instant.parse("2026-12-12T13:40:00Z")

    @Test fun readsAChecklist() {
        val c = Checklists.parse(note)!!
        assertEquals(made, c.made)
        assertEquals("Claude Code", c.by)
        assertEquals(7, c.keep)
        assertEquals("Do these in order.", c.intro) // the first "# heading" is the title, shown above
        assertEquals(listOf("Sign in to Wi-Fi", "Install Orbithread", "Pair the phone", "Done with a star"), c.steps.map { it.text })
        assertEquals(listOf(false, true, false, true), c.steps.map { it.done })
        assertEquals(listOf(0, 1, 2, 3), c.steps.map { it.index })
        assertEquals(listOf(10, 13, 15, 20), c.steps.map { it.line })
        assertEquals("The password is on the router.\nAsk Sam if it changed.", c.steps[0].note)
        assertEquals("", c.steps[1].note)
        assertEquals(2, c.done)
        assertEquals(4, c.total)
        assertFalse(c.allDone)
        // Text between the steps is kept, in its place (the code block too).
        val texts = c.parts.filterIsInstance<ChecklistPart.Text>().map { it.markdown }
        assertEquals(listOf("Some text between steps.", "```\n- [ ] not a step, it is code\n```"), texts)
        assertTrue(c.parts[0] is ChecklistPart.Step && c.parts[2] is ChecklistPart.Text)
    }

    @Test fun recognisesOnlyTypeChecklist() {
        assertTrue(Checklists.isChecklist(note))
        assertTrue(Checklists.isChecklist("---\ntype: \"Checklist\"\n---\n"))
        assertTrue(Checklists.isChecklist("---\r\ntype: checklist   # a comment\r\n---\r\n- [ ] a\r\n"))
        assertFalse(Checklists.isChecklist("# Shopping\n\n- [ ] milk\n"))
        assertFalse(Checklists.isChecklist("---\ntype: meeting\n---\n- [ ] a"))
        assertFalse(Checklists.isChecklist("---\ntype: checklist\n- [ ] never closed"))
        assertNull(Checklists.parse("# Shopping\n\n- [ ] milk\n"))
    }

    @Test fun onlyUnindentedTasksOutsideCodeAreSteps() {
        val n = """---
type: checklist
---
- [ ] Pack
  - [ ] socks
    - [x] warm ones

  Mind the weather.
1. [ ] numbered is text
 - [ ] one space in is text too
- [ ] Lock the door
~~~
- [ ] code
~~~
+ [x] Leave
"""
        val c = Checklists.parse(n)!!
        assertEquals(listOf("Pack", "Lock the door", "Leave"), c.steps.map { it.text })
        assertEquals("- [ ] socks\n  - [x] warm ones\n\nMind the weather.", c.steps[0].note)
        assertEquals(listOf(3, 10, 14), c.steps.map { it.line })
        val texts = c.parts.filterIsInstance<ChecklistPart.Text>().map { it.markdown }
        assertEquals(listOf("1. [ ] numbered is text\n - [ ] one space in is text too", "~~~\n- [ ] code\n~~~"), texts)
        // An empty step still counts; a tab indents a note.
        val e = Checklists.parse("---\ntype: checklist\n---\n- [ ]\n\tunder it\n")!!
        assertEquals(listOf("" to "under it"), e.steps.map { it.text to it.note })
    }

    @Test fun tickingFindsTheStepByItsLine() {
        // Toggling the reader's task n would hit "socks" (task 1); the step is found by its own line instead.
        val n = "---\ntype: checklist\n---\n- [ ] Pack\n  - [ ] socks\n- [ ] Lock the door\n"
        val lock = Checklists.parse(n)!!.steps[1]
        assertEquals(n.replace("- [ ] Lock", "- [x] Lock"), Checklists.setStep(n, lock.line, true, lock.text))
        // A note line, a text line or a line out of range is no step.
        assertNull(Checklists.setStep(n, 4, true))
        assertNull(Checklists.setStep(n, 0, true))
        assertNull(Checklists.setStep(n, 99, true))
        // The note changed meanwhile: another step on that line now is left alone.
        assertNull(Checklists.setStep(n.replace("Lock the door", "Feed the cat"), lock.line, true, lock.text))
    }

    @Test fun madeWithoutAZoneIsUtc() {
        assertEquals(Instant.parse("2026-12-10T00:00:00Z"), Checklists.parseMade("2026-12-10"))
        assertEquals(Instant.parse("2026-12-10T08:30:00Z"), Checklists.parseMade("2026-12-10T08:30:00"))
        assertEquals(Instant.parse("2026-12-10T08:30:00Z"), Checklists.parseMade("2026-12-10 08:30"))
        assertEquals(Instant.parse("2026-12-10T03:00:00Z"), Checklists.parseMade("2026-12-10T08:30:00+05:30"))
        assertNull(Checklists.parseMade("yesterday"))
        assertNull(Checklists.parseMade(""))
    }

    /** The cases every reader (Go, TypeScript, Kotlin) must agree on: agent/web/ui/src/lib/shared/checklist-cases.json. */
    @Test fun sharedCases() {
        val f = File("../../agent/web/ui/src/lib/shared/checklist-cases.json")
        assertTrue(f.exists(), "missing ${f.absolutePath}")
        val cases = Json.parseToJsonElement(f.readText()).jsonObject["cases"]!!.jsonArray
        assertTrue(cases.size >= 10)
        for (case in cases) {
            val o = case.jsonObject
            val name = o["name"]!!.jsonPrimitive.content
            val text = o["text"]!!.jsonPrimitive.content
            val now = Instant.parse(o["now"]!!.jsonPrimitive.content)
            val want = o["expect"]!!.jsonObject
            val c = Checklists.parse(text)
            if (!want["checklist"]!!.jsonPrimitive.boolean) {
                assertNull(c, name)
                continue
            }
            assertNotNull(c, name)
            want["by"]?.let { assertEquals(it.jsonPrimitive.content, c.by, name) }
            want["intro"]?.let { assertEquals(it.jsonPrimitive.content, c.intro, name) }
            want["expired"]?.let { assertEquals(it.jsonPrimitive.boolean, c.expired(now), name) }
            want["steps"]?.let { steps ->
                val expected = steps.jsonArray.map { s ->
                    val so = s.jsonObject
                    Triple(so["text"]!!.jsonPrimitive.content, so["done"]!!.jsonPrimitive.boolean, so["note"]!!.jsonPrimitive.content)
                }
                assertEquals(expected, c.steps.map { Triple(it.text, it.done, it.note) }, name)
            }
            // Ticking every step changes only its box, wherever it is.
            for (s in c.steps) {
                val ticked = Checklists.setStep(text, s.line, !s.done, s.text)!!
                assertEquals(text.length, ticked.length, name)
                assertEquals(1, text.indices.count { text[it] != ticked[it] }, name)
                assertEquals(c.steps.map { if (it == s) !it.done else it.done }, Checklists.parse(ticked)!!.steps.map { it.done }, name)
            }
        }
    }

    @Test fun expiry() {
        val c = Checklists.parse(note)!!
        assertEquals(made.plusSeconds(7 * 86_400), c.expires)
        assertFalse(c.expired(made))
        assertFalse(c.expired(made.plusSeconds(7 * 86_400 - 1)))
        assertTrue(c.expired(made.plusSeconds(7 * 86_400)))
        assertNull(Checklists.live(note, made.plusSeconds(8 * 86_400)))
        assertEquals(c, Checklists.live(note, made))
        // keep 0: until deleted.
        val forever = Checklists.parse(note.replace("keep: 7", "keep: 0"))!!
        assertNull(forever.expires)
        assertFalse(forever.expired(made.plusSeconds(10_000L * 86_400)))
    }

    @Test fun missingOrUnreadableMadeOrKeepIsKept() {
        val far = made.plusSeconds(1000L * 86_400)
        for (n in listOf(
            note.replace("keep: 7\n", ""), note.replace("made: 2026-12-12T13:40:00Z\n", ""),
            note.replace("keep: 7", "keep: soon"), note.replace("keep: 7", "keep: -3"), note.replace("keep: 7", "keep: 7.5"),
            note.replace("2026-12-12T13:40:00Z", "yesterday"),
        )) {
            val c = Checklists.parse(n)!!
            assertNull(c.expires, n)
            assertFalse(c.expired(far))
            assertEquals(4, c.total) // still shown as a checklist
            assertEquals("Kept until you delete it", Checklists.goes(c, far, ZoneOffset.UTC))
        }
        // An offset instead of Z is read too.
        assertEquals(made, Checklists.parse(note.replace("2026-12-12T13:40:00Z", "2026-12-12T19:10:00+05:30"))!!.made)
    }

    @Test fun words() {
        val c = Checklists.parse(note)!!
        val utc = ZoneOffset.UTC
        assertEquals("2 of 4 done", Checklists.progress(c))
        assertEquals("2 of 4", Checklists.shortProgress(c))
        assertEquals("From Claude Code", Checklists.madeBy(c))
        assertEquals("Made by you", Checklists.madeBy(c.copy(by = "You")))
        assertNull(Checklists.madeBy(c.copy(by = "")))
        assertEquals("Removed in 7 days", Checklists.goes(c, made, utc))
        assertEquals("Removed in 2 days", Checklists.goes(c, Instant.parse("2026-12-17T23:00:00Z"), utc))
        assertEquals("Removed tomorrow", Checklists.goes(c, Instant.parse("2026-12-18T09:00:00Z"), utc))
        assertEquals("Removed later today", Checklists.goes(c, Instant.parse("2026-12-19T09:00:00Z"), utc))
        assertEquals("From Claude Code · 2 of 4 done · Removed in 7 days", Checklists.summary(c, made, utc))
        val empty = Checklists.parse("---\ntype: checklist\n---\nJust an intro.\n")!!
        assertEquals("No steps yet", Checklists.progress(empty))
        assertFalse(empty.allDone)
        assertEquals("Just an intro.", empty.intro)
    }

    @Test fun tickingChangesOnlyTheBox() {
        val steps = Checklists.parse(note)!!.steps
        val ticked = Checklists.setStep(note, steps[0].line, true)!!
        assertEquals(note.replaceFirst("- [ ] Sign in", "- [x] Sign in"), ticked)
        assertEquals(note, Checklists.setStep(ticked, steps[0].line, false))
        // Already so: the same text, untouched.
        assertEquals(note, Checklists.setStep(note, steps[1].line, true))
        // The task in the code block is no step.
        assertNull(Checklists.setStep(note, 18, true))
        // Capital X counts as done; unticking writes a space and nothing else.
        assertEquals(note.replace("* [X] Done", "* [ ] Done"), Checklists.setStep(note, steps[3].line, false))
        // CRLF and a byte order mark survive.
        val crlf = "﻿" + note.replace("\n", "\r\n")
        assertEquals(crlf.replaceFirst("- [ ] Pair", "- [x] Pair"), Checklists.setStep(crlf, steps[2].line, true))
        assertEquals(steps.map { it.line }, Checklists.parse(crlf)!!.steps.map { it.line })
        val all = steps.fold(note) { t, s -> Checklists.setStep(t, s.line, true)!! }
        assertTrue(Checklists.parse(all)!!.allDone)
    }

    @Test fun addingAStepGoesAfterTheLastStep() {
        val added = Checklists.addStep(note, "  Back up\nthe old one  ")!!
        assertEquals(note.replace("* [X] Done with a star\n", "* [X] Done with a star\n* [ ] Back up the old one\n"), added)
        assertEquals("Back up the old one", Checklists.parse(added)!!.steps.last().text)
        assertNull(Checklists.addStep(note, "   "))
        // After the last step's note, not between the step and its note.
        val n2 = "---\ntype: checklist\n---\n- [ ] a\n  its note\n\nAfter.\n"
        assertEquals("---\ntype: checklist\n---\n- [ ] a\n  its note\n- [ ] b\n\nAfter.\n", Checklists.addStep(n2, "b"))
        // The last step's bullet; after an indented task line (note text) of the last step; no final newline stays so.
        assertEquals("---\ntype: checklist\n---\n+ [ ] a\n+ [ ] b", Checklists.addStep("---\ntype: checklist\n---\n+ [ ] a", "b"))
        assertEquals("---\ntype: checklist\n---\n- [ ] a\n  - [ ] sub\n- [ ] b\n", Checklists.addStep("---\ntype: checklist\n---\n- [ ] a\n  - [ ] sub\n", "b"))
        // A numbered or indented task is no step: the first step goes after it, a blank line between.
        assertEquals("---\ntype: checklist\n---\n1. [ ] a\n\n- [ ] b", Checklists.addStep("---\ntype: checklist\n---\n1. [ ] a", "b"))
        // CRLF stays CRLF.
        assertEquals("---\r\ntype: checklist\r\n---\r\n- [ ] a\r\n- [ ] b\r\n", Checklists.addStep("---\r\ntype: checklist\r\n---\r\n- [ ] a\r\n", "b"))
    }

    @Test fun addingTheFirstStep() {
        assertEquals("---\ntype: checklist\n---\nIntro.\n\n- [ ] a\n", Checklists.addStep("---\ntype: checklist\n---\nIntro.\n", "a"))
        assertEquals("---\ntype: checklist\n---\n- [ ] a\n", Checklists.addStep("---\ntype: checklist\n---\n", "a"))
        assertEquals("---\ntype: checklist\n---\n- [ ] a\n\n", Checklists.addStep("---\ntype: checklist\n---\n\n", "a"))
        // A task inside code is no step: the new one goes after the code.
        assertEquals("---\ntype: checklist\n---\n```\n- [ ] x\n```\n\n- [ ] a", Checklists.addStep("---\ntype: checklist\n---\n```\n- [ ] x\n```", "a"))
    }

    @Test fun changingKeepTouchesOnlyItsValue() {
        assertEquals(note.replace("keep: 7", "keep: 14"), Checklists.setKeep(note, 14))
        assertEquals(note.replace("keep: 7", "keep: 0"), Checklists.setKeep(note, 0))
        assertEquals(note.replace("keep: 7", "keep: 14"), Checklists.keepLonger(note))
        assertNull(Checklists.keepLonger(note.replace("keep: 7", "keep: 0")))
        assertNull(Checklists.keepLonger("# Not a checklist"))
        // A comment after the value, quotes, CRLF.
        assertEquals("---\ntype: checklist\nkeep: 3   # days\n---\n", Checklists.setKeep("---\ntype: checklist\nkeep: 7   # days\n---\n", 3))
        assertEquals("---\r\ntype: checklist\r\nkeep: 3\r\n---\r\nx", Checklists.setKeep("---\r\ntype: checklist\r\nkeep: \"7\"\r\n---\r\nx", 3))
        assertEquals("---\ntype: checklist\nkeep: 3\n---\n", Checklists.setKeep("---\ntype: checklist\nkeep:7\n---\n", 3))
        // No keep yet: added at the end of the front matter; nothing else moves.
        assertEquals("---\ntype: checklist\nby: You\nkeep: 0\n---\n- [ ] a\n", Checklists.setKeep("---\ntype: checklist\nby: You\n---\n- [ ] a\n", 0))
        // A `keep:` line in the body is not the front matter's.
        assertEquals("---\ntype: checklist\nkeep: 1\n---\nkeep: 7\n", Checklists.setKeep("---\ntype: checklist\n---\nkeep: 7\n", 1))
        assertNull(Checklists.setKeep("no front matter\nkeep: 7\n", 1))
        // The steps survive every edit unchanged.
        val longer = Checklists.keepLonger(note)!!
        assertEquals(Checklists.parse(note)!!.parts, Checklists.parse(longer)!!.parts)
        assertEquals(14, Checklists.parse(longer)!!.keep)
    }

    // "Keep" on the All done card: kept until deleted, everything else as it was.
    @Test fun keepWhenAllDone() {
        val all = Checklists.parse(note)!!.steps.fold(note) { t, s -> Checklists.setStep(t, s.line, true)!! }
        val kept = Checklists.setKeep(all, 0)!!
        assertEquals(all.replace("keep: 7", "keep: 0"), kept)
        val c = Checklists.parse(kept)!!
        assertTrue(c.allDone)
        assertEquals(0, c.keep)
        assertNull(c.expires)
    }
}
