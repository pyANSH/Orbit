// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.notes

import dev.orbit.shared.OrbitJson
import dev.orbit.shared.VaultBaseColumn
import dev.orbit.shared.VaultBaseResult
import dev.orbit.shared.VaultBases
import kotlinx.serialization.json.JsonPrimitive
import java.time.LocalDate
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

class VaultBasesTest {
    // As docs/NOTES.md 9 shows it, with the nulls a Go server sends for empty lists and maps.
    private val json = """
        {"view":{"name":"Board","type":"board","index":1,"date":"due"},
         "views":[{"name":"Open","type":"table"},{"name":"Board","type":"board"}],
         "columns":[{"id":"file.name","name":"Name","type":"text","editable":false},
                    {"id":"status","name":"Status","type":"select","options":["todo","doing","done"],"editable":true},
                    {"id":"due","name":"Due","type":"date","editable":true},
                    {"id":"done","name":"Done","type":"checkbox","editable":true},
                    {"id":"formula.overdue","name":"overdue","type":"checkbox","editable":false}],
         "groupBy":"status",
         "groups":[{"key":"todo","rows":[0,2]},{"key":"doing","rows":null},{"key":"","rows":[1,9]}],
         "rows":[{"path":"T/A.md","title":"A","props":{"status":"todo","due":"2026-12-03"},"values":{"file.name":"A.md","status":"todo","due":"2026-12-03"},"mtime":1,"hash":"h"},
                 {"path":"T/B.md","title":"","props":null,"values":{"due":null},"mtime":2,"hash":"h"},
                 {"path":"T/C.md","title":"C","props":{"due":"2026-11-30T09:30"},"values":{"status":"todo","due":"2026-11-30T09:30","done":true}}],
         "total":3,"errors":null}
    """

    private val r = OrbitJson.decodeFromString(VaultBaseResult.serializer(), json)

    @Test fun decodesTheResult() {
        assertEquals("board", r.view.type)
        assertEquals("due", r.view.date)
        assertNull(r.view.image)
        assertEquals(2, r.views.size)
        assertEquals(3, r.rows.size)
        assertTrue(r.errors.isEmpty())
        assertTrue(r.rows[1].props.isEmpty())
    }

    @Test fun groupsSkipRowsOutOfRange() {
        val g = VaultBases.groups(r)
        assertEquals(listOf("todo", "doing", ""), g.map { it.first })
        assertEquals(listOf("T/A.md", "T/C.md"), g[0].second.map { it.path })
        assertTrue(g[1].second.isEmpty())
        assertEquals(listOf("T/B.md"), g[2].second.map { it.path })
        assertEquals("No value", VaultBases.groupLabel("", null))
    }

    @Test fun shownLeavesOutTitleAndGroup() {
        assertEquals(listOf("due", "done", "formula.overdue"), VaultBases.shown(r).map { it.id })
    }

    @Test fun valuesFallBackToFrontMatter() {
        val a = r.rows[0].copy(values = kotlinx.serialization.json.JsonObject(emptyMap()))
        assertEquals("todo", (VaultBases.value(a, "note.status") as JsonPrimitive).content)
        assertNull(VaultBases.value(a, "formula.overdue"))
        assertEquals("B", VaultBases.title(r.rows[1]))
    }

    @Test fun formatsValues() {
        val today = LocalDate.of(2026, 12, 19)
        val date = VaultBaseColumn("due", type = "date")
        assertEquals("3 Dec", VaultBases.text(date, JsonPrimitive("2026-12-03"), today))
        assertEquals("30 Nov 2025, 09:30", VaultBases.text(date, JsonPrimitive("2025-11-30T09:30"), today))
        assertEquals("Yes", VaultBases.text(VaultBaseColumn("done", type = "checkbox"), JsonPrimitive(true), today))
        assertEquals("example.com/a", VaultBases.text(VaultBaseColumn("u", type = "url"), JsonPrimitive("https://www.example.com/a"), today))
        assertEquals("3", VaultBases.text(VaultBaseColumn("n", type = "number"), JsonPrimitive(3.0), today))
        assertEquals("", VaultBases.text(null, null, today))
    }

    @Test fun agendaByDayThenUndated() {
        val a = VaultBases.agenda(r.rows, "due")
        assertEquals(listOf(LocalDate.of(2026, 11, 30), LocalDate.of(2026, 12, 3)), a.days.map { it.first })
        assertEquals(listOf("T/B.md"), a.undated.map { it.path })
        assertEquals(3, VaultBases.agenda(r.rows, null).undated.size)
    }

    @Test fun recognisesBaseFiles() {
        assertTrue(VaultBases.isBase("Tasks/Open.base"))
        assertTrue(!VaultBases.isBase("Tasks/Open.md"))
    }
}
