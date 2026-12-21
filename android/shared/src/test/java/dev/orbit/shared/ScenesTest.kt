// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue
import kotlin.test.Test

class ScenesTest {
    @Test fun deviceV14FieldsOptional() {
        val old = decodeJsonOrNull<Device>("""{"id":"a","name":"Desk"}""")!!
        assertNull(old.pending); assertNull(old.keepAwake); assertNull(old.volume)
        val d = decodeJsonOrNull<Device>(
            """{"id":"a","pending":{"action":"shutdown","at":"2026-11-01T01:30:00Z"},"keepAwake":true,"volume":{"level":40,"muted":true}}""",
        )!!
        assertEquals("shutdown", d.pending?.action)
        assertTrue(d.pending?.atInstant != null)
        assertEquals(true, d.keepAwake)
        assertEquals(Volume(40, true), d.volume)
    }

    @Test fun asBuiltFieldsDecode() {
        assertEquals(true, decodeJsonOrNull<Device>("""{"id":"a","powerSaver":true}""")?.powerSaver)
        assertEquals("2026-11-01T00:00:00Z", decodeJsonOrNull<Scene>("""{"id":"s","updatedAt":"2026-11-01T00:00:00Z"}""")?.updatedAt)
        val r = decodeJsonOrNull<SceneRunResult>(
            """{"ok":true,"name":"Goodnight","message":"done","results":[{"deviceId":"pc","ok":true,"action":"power_saver_on"}]}""",
        )!!
        assertEquals("Goodnight", r.name); assertEquals("power_saver_on", r.results[0].action)
        assertFalse(Actions.isDestructive(Actions.POWER_SAVER_ON))
    }

    @Test fun actionRequestValueOmittedWhenNull() {
        assertEquals("""{"action":"sleep","delaySec":0}""", encodeJson(ActionRequest("sleep")))
        assertEquals("""{"action":"volume_set","delaySec":0,"value":30}""", encodeJson(ActionRequest(Actions.VOLUME_SET, value = 30)))
    }

    @Test fun scenesDecodeAndDestructive() {
        val r = decodeJsonOrNull<ScenesResponse>(
            """{"scenes":[{"id":"s:1","name":"Goodnight","icon":"moon","steps":[{"deviceId":"pc","action":"lock"},{"deviceId":"pc","action":"shutdown","delaySec":60}]},{"id":"s:2","name":"Music","steps":[{"deviceId":"pc","action":"play_pause"}]}]}""",
        )!!
        assertTrue(r.scenes[0].destructive)
        assertFalse(r.scenes[1].destructive)
    }

    @Test fun duplicateIdsDropped() {
        val a = Scene(id = "s:1", name = "Goodnight")
        val dup = Scene(id = "s:1", name = "Other")
        val b = Scene(id = "s:2", name = "Music")
        assertEquals(listOf(a, b), Scenes.unique(listOf(a, dup, b)))
    }

    @Test fun summary() {
        val names = { id: String -> if (id == "pc") "Desk PC" else id }
        assertEquals("Goodnight: done", Scenes.summary("Goodnight", SceneRunResult(true, listOf(SceneStepResult("pc", true))), names))
        assertEquals(
            "Goodnight: 1 of 2 failed · Desk PC offline",
            Scenes.summary("Goodnight", SceneRunResult(false, listOf(SceneStepResult("tv", true), SceneStepResult("pc", false, "offline"))), names),
        )
        assertEquals("Goodnight: failed", Scenes.summary("Goodnight", SceneRunResult(false), names))
    }

    @Test fun controlsNotInGrid() {
        val d = Device("a", online = true, agent = true, actions = listOf("sleep", Actions.VOLUME_SET, Actions.KEEP_AWAKE_ON))
        assertEquals(listOf("sleep"), Actions.forDevice(d).map { it.id })
        assertEquals("Shutting down", Actions.pendingVerb(Actions.SHUTDOWN))
    }

    @Test fun everyIconThePcOffersLooksDifferent() {
        val names = listOf("moon", "sun", "power", "film", "gamepad", "briefcase", "home", "coffee") // agent/internal/model SceneIcons
        assertEquals(names.size, names.map(Scenes::iconRes).toSet().size)
        assertFalse(R.drawable.ic_play in names.map(Scenes::iconRes)) // what an unknown one gets
        assertFalse(R.drawable.ic_sleep in names.map(Scenes::iconRes)) // the Sleep action's
    }
}
