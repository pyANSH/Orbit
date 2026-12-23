// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.io.File
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneOffset
import kotlin.test.AfterTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** Meetings on the phone (Meetings.kt, MEET): the list from a made-up vault, its days, search and when Home offers it. */
class MeetingsTest {
    @AfterTest fun reset() { Features.off = emptySet() }

    private val day = 24 * 60 * 60 * 1000L
    private val now = LocalDateTime.of(2026, 12, 9, 18, 0).toInstant(ZoneOffset.UTC).toEpochMilli()
    private fun note(p: String, title: String? = null, mtime: Long = now - 2 * day) = VaultEntry(p, "note", 100, mtime, title)
    private fun file(p: String, mtime: Long = now - 2 * day) = VaultEntry(p, "file", 100, mtime)
    private fun folder(p: String, mtime: Long = now - 2 * day) = VaultEntry(p, "folder", 0, mtime)

    // A vault as PROTOCOL 49.9 lays it out, plus what isn't a meeting.
    private val tree = listOf(
        folder("Meetings"),
        file("Meetings/_database.json"),
        // A row with its folder: notes beside it, transcript, pictures, the sound still kept.
        note("Meetings/2026-12-09 — Pricing review.md", "Pricing review", now - 3 * day),
        folder("Meetings/2026-12-09 — Pricing review"),
        note("Meetings/2026-12-09 — Pricing review/transcript.md", "transcript"),
        folder("Meetings/2026-12-09 — Pricing review/shots"),
        file("Meetings/2026-12-09 — Pricing review/shots/0002.jpg"),
        file("Meetings/2026-12-09 — Pricing review/shots/0001.jpg"),
        file("Meetings/2026-12-09 — Pricing review/shots/notes.txt"),
        file("Meetings/2026-12-09 — Pricing review/audio-me.wav"),
        // A meeting without notes, long ago: its first name, a transcript.
        folder("Meetings/2026-12-01 09-30 Zoom call"),
        note("Meetings/2026-12-01 09-30 Zoom call/transcript.md", "transcript", now - 8 * day),
        // One just ended: notes still being written (the files changed a moment ago).
        folder("Meetings/2026-12-09 17-10 Teams call", now - 10 * 60 * 1000),
        note("Meetings/2026-12-09 17-10 Teams call/transcript.md", "transcript", now - 10 * 60 * 1000),
        // An early build's layout: notes.md inside the folder, Orbit's own "no title" title.
        folder("Meetings/2026-11-20 11-17 Meeting"),
        note("Meetings/2026-11-20 11-17 Meeting/notes.md", "Meeting, 20 November 2026 11:17"),
        // Orbit's name without Claude's title, and a row the owner wrote by hand (no folder, no date in its name).
        note("Meetings/2026-12-08 — Zoom call 16-45.md", "2026-12-08 — Zoom call 16-45"),
        note("Meetings/Kick-off with Dana.md", "Kick-off with Dana", now - 30 * day),
        // Not meetings.
        note("Inbox/2026-12-09.md"),
        folder("Meetings/.trash"),
    )
    private val props = mapOf(
        "Meetings/2026-12-09 — Pricing review.md" to Meetings.props(listOf("date" to "2026-12-09T14:05", "with" to "Alex, Sam", "summary" to "We agreed on the new prices.\nMore.")),
        "Meetings/Kick-off with Dana.md" to Meetings.props(listOf("date" to "2026-11-02", "with" to "Dana")),
    )
    private fun list() = Meetings.list(tree, props, now, ZoneOffset.UTC)

    @Test fun everyMeetingNewestFirst() {
        assertEquals(
            listOf("Teams call", "Pricing review", "Zoom call", "Zoom call", "Meeting", "Kick-off with Dana"),
            list().map { it.title },
        )
        assertEquals(LocalDateTime.of(2026, 12, 8, 16, 45), list()[2].start)
        assertEquals(LocalDateTime.of(2026, 12, 1, 9, 30), list()[3].start)
    }

    @Test fun aRowWithItsFolder() {
        val m = list().single { it.title == "Pricing review" }
        assertEquals("Meetings/2026-12-09 — Pricing review", m.id)
        assertEquals("Meetings/2026-12-09 — Pricing review.md", m.notes)
        assertEquals("Meetings/2026-12-09 — Pricing review/transcript.md", m.transcript)
        assertEquals(listOf("Meetings/2026-12-09 — Pricing review/shots/0001.jpg", "Meetings/2026-12-09 — Pricing review/shots/0002.jpg"), m.pictures)
        assertEquals(listOf("Meetings/2026-12-09 — Pricing review/audio-me.wav"), m.sounds)
        assertEquals(listOf("Alex", "Sam"), m.with)
        assertEquals(LocalDateTime.of(2026, 12, 9, 14, 5), m.start)
        assertEquals(Meetings.State.NOTES, m.state)
        assertEquals("We agreed on the new prices.", Meetings.firstLine(m.summary))
    }

    @Test fun withoutNotesTheFilesSayWhy() {
        val old = list().single { it.id == "Meetings/2026-12-01 09-30 Zoom call" }
        assertNull(old.notes)
        assertEquals(Meetings.State.NO_NOTES, old.state)
        assertEquals("No notes yet", Meetings.stateText(old.state))
        val fresh = list().single { it.id == "Meetings/2026-12-09 17-10 Teams call" }
        assertEquals(Meetings.State.WRITING, fresh.state)
        assertEquals("Notes are being written", Meetings.stateText(fresh.state))
        assertNull(Meetings.stateText(Meetings.State.NOTES))
    }

    @Test fun earlyNotesAndHandWrittenRows() {
        val early = list().single { it.id == "Meetings/2026-11-20 11-17 Meeting" }
        assertEquals("Meetings/2026-11-20 11-17 Meeting/notes.md", early.notes)
        assertEquals("Meeting", early.title, "Orbithread's old “no title” title isn't shown")
        val dana = list().single { it.title == "Kick-off with Dana" }
        assertEquals("Meetings/Kick-off with Dana.md", dana.id)
        assertNull(dana.folder)
        assertEquals(LocalDate.of(2026, 11, 2), dana.day)
    }

    @Test fun noMeetingsFolderNoMeetings() {
        assertEquals(emptyList(), Meetings.list(listOf(note("Inbox/a.md"), note("Notes about Meetings.md")), emptyMap(), now))
        assertFalse(Meetings.any(listOf(note("Inbox/a.md"), folder("Meetings/.trash"), file("Meetings/_database.json"))))
        assertTrue(Meetings.any(tree))
    }

    @Test fun byDayAndSearch() {
        val days = Meetings.byDay(list(), LocalDate.of(2026, 12, 9)).map { it.first }
        assertEquals(listOf("Today", "Yesterday", "Tuesday, 1 December", "Friday, 20 November", "Monday, 2 November"), days)
        assertEquals("3 December 2025", Meetings.dayLabel(LocalDate.of(2025, 12, 3), LocalDate.of(2026, 12, 9)))
        assertEquals(listOf("Pricing review"), Meetings.search(list(), "sam PRICES").map { it.title })
        assertEquals(listOf("Kick-off with Dana"), Meetings.search(list(), "dana").map { it.title })
        assertEquals(list(), Meetings.search(list(), "  "))
    }

    @Test fun datesAndNames() {
        assertEquals(LocalDateTime.of(2026, 12, 9, 10, 30), Meetings.parseDate("2026-12-09T10:30"))
        assertEquals(LocalDateTime.of(2026, 12, 9, 0, 0), Meetings.parseDate("\"2026-12-09\""))
        assertNull(Meetings.parseDate("soon"))
        assertEquals(LocalDateTime.of(2026, 12, 9, 14, 5) to "Zoom call 2", Meetings.parseName("2026-12-09 14-05 Zoom call 2"))
        assertEquals(LocalDateTime.of(2026, 12, 9, 16, 45) to "Meeting", Meetings.parseName("2026-12-09 — Meeting 16-45"))
        assertEquals(null to "Weekly sync", Meetings.parseName("Weekly sync"))
    }

    // Hidden means gone: the switch off (or Notes off) offers nothing and opens nothing, whatever the vault holds.
    @Test fun offeredOnlyWithTheSwitchAndSomethingToShow() {
        assertTrue(Meetings.offered(meetingsOn = true, notesOn = true, hasMeetings = true, pcRecords = false))
        assertTrue(Meetings.offered(meetingsOn = true, notesOn = true, hasMeetings = false, pcRecords = true))
        assertFalse(Meetings.offered(meetingsOn = true, notesOn = true, hasMeetings = false, pcRecords = false))
        assertFalse(Meetings.offered(meetingsOn = false, notesOn = true, hasMeetings = true, pcRecords = true))
        assertFalse(Meetings.offered(meetingsOn = true, notesOn = false, hasMeetings = true, pcRecords = true))
        assertFalse(Meetings.canOpen(meetingsOn = false, notesOn = true))
        assertFalse(Meetings.canOpen(meetingsOn = true, notesOn = false))
        assertTrue(Meetings.canOpen(meetingsOn = true, notesOn = true))
        Features.off = setOf(Features.MEETINGS)
        assertFalse(Features.isOn(Features.MEETINGS))
        assertTrue(Features.MEETINGS in Features.NEW_ON_ANDROID)
    }

    @Test fun aPcThatRecords() {
        assertTrue(Meetings.records(listOf(Device("pc", agent = true, os = "windows"))))
        assertTrue(Meetings.records(listOf(Device("mac", agent = true, os = "darwin"))))
        assertFalse(Meetings.records(listOf(Device("nas", agent = true, os = "linux"), Device("pixel", kind = "phone", os = "android"))))
    }

    // The phones' row for Meetings: both list it, with the phone's own words.
    @Test fun bothPhonesHaveTheSwitch() {
        val json = File("../../agent/web/ui/src/lib/shared/features.json").readText()
        listOf(Features.ANDROID, Features.IOS).forEach { p ->
            val f = Features.parse(json, p).single { it.id == Features.MEETINGS }
            assertEquals("Meetings", f.name)
            assertTrue(f.line.startsWith("Read your meeting notes"), f.line)
        }
    }
}
