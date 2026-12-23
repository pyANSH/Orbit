// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/** Routines (PROTOCOL 26 + 54): rules round-trip without loss, edits touch only their fields, labels read well. */
class RoutinesTest {
    private val pc = """{"rules":[
      {"id":"r1","name":"Away","enabled":true,"trigger":{"type":"leave_home","device":"phone1"},
       "conditions":[{"type":"nobody_home"}],
       "actions":[{"type":"camera_arm","on":true},{"type":"home_device","deviceId":"l1","set":{"on":true}},{"type":"wait","delaySec":90},
                  {"type":"notify_phone","text":"Motion at {device}","deviceId":"c1"}],
       "futureField":{"a":[1,2]}},
      {"id":"r2","name":"Later","enabled":false,"trigger":{"type":"time","at":"07:30","days":[1,2,3],"windowMin":10,"newKnob":true},
       "conditions":[{"type":"between","from":"07:00","to":"09:00"},{"type":"moon_phase","full":true}],
       "actions":[{"type":"teleport","where":"mars"}]}
    ]}"""

    private val names = Routines.Names { mapOf("l1" to "Lamp", "c1" to "Front", "s1" to "Door").get(it) }

    @Test fun roundTripsUnknownKindsAndFields() {
        val rules = Routines.parse(pc)
        assertEquals(2, rules.size)
        val back = Routines.parse(Routines.encode(rules))
        assertEquals(rules, back)
        // Switching a rule off changes that one field only.
        val off = Routines.withEnabled(rules[0], false)
        assertFalse(Routines.enabled(off))
        assertEquals(rules[0] - "enabled", off - "enabled")
        val saved = Routines.parse(Routines.encode(Routines.put(rules, "r1", off)))
        assertEquals(off, saved[0])
        assertEquals(rules[1], saved[1]) // the other rule, with kinds this phone doesn't know, is untouched
        assertTrue(saved[1].toString().contains("newKnob") && saved[1].toString().contains("moon_phase"))
    }

    @Test fun putAppendsNewAndRemoveDrops() {
        val rules = Routines.parse(pc)
        val fresh = Routines.newRule("Night", Routines.trigger(Routines.CAMERA_MOTION, "c1"), listOf(Routines.condition(Routines.AFTER_DARK)),
            listOf(Routines.notifyPhone("  Someone at the door  ", "c1")))
        val list = Routines.put(rules, Routines.id(fresh), fresh)
        assertEquals(3, list.size)
        assertEquals("", Routines.id(list[2])) // the PC gives it its id
        assertTrue(Routines.enabled(list[2]))
        assertEquals("Someone at the door", (Routines.actions(list[2])[0]["text"] as JsonPrimitive).content)
        assertEquals(listOf("r2"), Routines.remove(rules, "r1").map(Routines::id))
        assertEquals(2, Routines.remove(rules, "").size) // an unsaved rule's empty id removes nothing
    }

    @Test fun buildsTheHomeKinds() {
        assertEquals("""{"type":"sensor","device":"s1","kind":"open"}""", Routines.trigger(Routines.SENSOR, "s1", "open").toString())
        assertEquals("""{"type":"device_state"}""", Routines.trigger(Routines.DEVICE_STATE).toString())
        assertEquals("""{"type":"camera_arm","deviceId":"","on":false}""", Routines.cameraArm("", false).toString())
        assertEquals("""{"type":"home_device","deviceId":"l1","set":{"on":true}}""", Routines.homeDevice("l1", true).toString())
        assertEquals("""{"type":"wait","delaySec":3600}""", Routines.wait(99999).toString())
        assertEquals("""{"type":"notify_phone","text":"Hi"}""", Routines.notifyPhone("Hi").toString())
        assertEquals("""{"type":"coding_on"}""", Routines.condition(Routines.CODING_ON).toString())
        // Changing the trigger keeps the rule's other fields.
        val r = Routines.parse(pc)[0]
        val t = Routines.withTrigger(r, Routines.trigger(Routines.ARRIVE_HOME))
        assertEquals(r["futureField"], t["futureField"])
        assertEquals(Routines.ARRIVE_HOME, Routines.type(Routines.trigger(t)))
    }

    @Test fun labelsReadAsSentences() {
        val rules = Routines.parse(pc)
        assertEquals(
            "When I leave home, if nobody is home: Arm every camera, then turn on Lamp, then wait 1 min 30 s, " +
                "then notify phones: “Motion at {device}” (opens Front)",
            Routines.summary(rules[0], names),
        )
        assertEquals("When it is 07:30, if between (07:00–09:00) and moon phase: Teleport", Routines.summary(rules[1], names))
        assertEquals("Front sees motion", Routines.triggerLabel(Routines.trigger(Routines.CAMERA_MOTION, "c1"), names))
        assertEquals("Any camera sees motion", Routines.triggerLabel(Routines.trigger(Routines.CAMERA_MOTION), names))
        assertEquals("Door is open", Routines.triggerLabel(Routines.trigger(Routines.SENSOR, "s1", "open"), names))
        assertEquals("Any sensor changes", Routines.triggerLabel(Routines.trigger(Routines.SENSOR), names))
        assertEquals("Lamp turns off", Routines.triggerLabel(Routines.trigger(Routines.DEVICE_STATE, "l1", "off"), names))
        assertEquals("A device is switched", Routines.triggerLabel(Routines.trigger(Routines.DEVICE_STATE, "gone"), names))
        assertEquals("after dark", Routines.conditionLabel(Routines.condition(Routines.AFTER_DARK)))
        assertEquals("coding mode is on", Routines.conditionLabel(Routines.condition(Routines.CODING_ON)))
        assertEquals("Disarm Front", Routines.actionLabel(Routines.cameraArm("c1", false), names))
        assertEquals("Turn off Lamp", Routines.actionLabel(Routines.homeDevice("l1", false), names))
    }

    @Test fun editorChecksBeforeSaving() {
        val t = Routines.trigger(Routines.LEAVE_HOME)
        val ok = Routines.newRule("Away", t, actions = listOf(Routines.cameraArm("", true)))
        assertEquals(null, Routines.problem(ok))
        assertEquals("Add at least one action", Routines.problem(Routines.newRule("Away", t)))
        assertEquals("The name must be 1–64 characters", Routines.problem(ok, "  "))
        assertEquals("The name must be 1–64 characters", Routines.problem(ok, "x".repeat(65)))
        assertEquals(null, Routines.problem(ok, "é".repeat(64))) // characters, not bytes
        assertEquals("Pick when it runs", Routines.problem(Routines.withTrigger(ok, JsonObject(emptyMap()))))
        val many = Routines.withActions(ok, List(21) { Routines.wait(5) })
        assertEquals("At most 20 actions", Routines.problem(many))
        val conds = Routines.withConditions(ok, List(9) { Routines.condition(Routines.AFTER_DARK) })
        assertEquals("At most 8 conditions", Routines.problem(conds))
        val badWait = Routines.withActions(ok, listOf(Routines.with(Routines.wait(5), "delaySec", JsonPrimitive(0))))
        assertEquals("A wait is 1 to 3600 seconds", Routines.problem(badWait))
        val badText = Routines.withActions(ok, listOf(Routines.with(Routines.notifyPhone("x"), "text", JsonPrimitive(" "))))
        assertEquals("The text must be 1–200 characters", Routines.problem(badText))
        val noDevice = Routines.withActions(ok, listOf(Routines.homeDevice("", true)))
        assertEquals("Pick a device", Routines.problem(noDevice))
        // Kinds from a newer PC aren't judged here: the PC checks them.
        assertEquals(null, Routines.problem(Routines.parse(pc)[1]))
    }

    @Test fun movesActionsAndBuildsSensorArm() {
        val r = Routines.parse(pc)[0]
        val moved = Routines.moveAction(r, 2, 0)
        assertEquals(listOf("wait", "camera_arm", "home_device", "notify_phone"), Routines.actions(moved).map(Routines::type))
        assertEquals(r["futureField"], moved["futureField"])
        assertEquals(r, Routines.moveAction(r, 0, 9))
        assertEquals(r, Routines.moveAction(r, -1, 0))
        assertEquals("""{"type":"sensor_arm","deviceId":"s1","on":true}""", Routines.sensorArm("s1", true).toString())
        assertEquals("Arm Door", Routines.actionLabel(Routines.sensorArm("s1", true), names))
        assertTrue(Routines.SENSOR_ARM in Routines.NEW_ACTIONS)
    }

    @Test fun saveErrorsSayWhatToDo() {
        val old = "This PC's Orbithread doesn't take routines from a phone yet: update it, or change them on the PC"
        assertEquals(old, Routines.saveError(403, "only available on this PC"))
        assertEquals(old, Routines.saveError(404, "not found"))
        assertEquals("Night: Pixel isn't allowed power controls on this PC", Routines.saveError(403, "Night: Pixel isn't allowed power controls on this PC"))
        assertEquals("This PC doesn't allow this phone to change routines", Routines.saveError(403, ""))
        assertEquals("Away: add at least one action", Routines.saveError(400, "Away: add at least one action"))
    }

    @Test fun inverterTriggers() {
        assertEquals("""{"type":"inverter","kind":"on_battery"}""", Routines.trigger(Routines.INVERTER).toString())
        assertEquals("""{"type":"inverter","device":"i1","kind":"battery_below","percent":30}""",
            Routines.trigger(Routines.INVERTER, "i1", "battery_below").toString())
        assertEquals("""{"type":"inverter","kind":"battery_below","percent":5}""", Routines.trigger(Routines.INVERTER, kind = "battery_below", percent = 1).toString())
        assertEquals("""{"type":"inverter","kind":"on_mains"}""", Routines.trigger(Routines.INVERTER, kind = "on_mains", percent = 40).toString())
        val inv = Routines.Names { if (it == "i1") "Microtek" else null }
        assertEquals("Microtek goes on battery", Routines.triggerLabel(Routines.trigger(Routines.INVERTER, "i1"), inv))
        assertEquals("The inverter is back on mains", Routines.triggerLabel(Routines.trigger(Routines.INVERTER, kind = "on_mains"), inv))
        assertEquals("Microtek's battery drops below 20%", Routines.triggerLabel(Routines.trigger(Routines.INVERTER, "i1", "battery_below", 20), inv))
        assertTrue(Routines.INVERTER in Routines.NEW_TRIGGERS)
    }

    @Test fun badInputIsEmpty() {
        assertEquals(emptyList(), Routines.parse(null))
        assertEquals(emptyList(), Routines.parse("not json"))
        assertEquals(emptyList(), Routines.parse("""{"rules":[1,"x",{"id":"ok"}]}""").drop(1))
        assertEquals("ok", Routines.id(Routines.parse("""{"rules":[1,{"id":"ok"}]}""").single()))
        assertEquals(JsonObject(emptyMap()), Routines.trigger(JsonObject(emptyMap())))
    }
}
