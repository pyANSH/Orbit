// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue

class CommandsTest {
    private val desk = Device("a1", "Desk PC", "pc", source = "agent", agent = true, online = true,
        actions = listOf("shutdown", "restart", "sleep", "lock", "screen_off", "ring", "power_saver_on", "power_saver_off"))
    private val laptop = Device("a2", "Laptop", "laptop", source = "agent", agent = true, online = true,
        actions = listOf("shutdown", "sleep", "lock", "hibernate", "logoff"))
    private val nas = Device("x:1", "NAS", "server", source = "manual", online = true)
    private val phone = Device("android-1", "Pixel 8", "phone", source = "self", online = true)
    private val goodnight = Scene("s:1", "Goodnight", "moon", listOf(SceneStep("a1", "shutdown", 60)))
    private val mom = Contact("1", "Mom", starred = true, numbers = listOf(ContactNumber("+1 555 0100", "Mobile")))
    private val momo = Contact("2", "Momo Sushi", numbers = listOf(ContactNumber("030 1234")))
    private val ctx = Commands.Context(
        devices = listOf(phone, desk, laptop, nas), scenes = listOf(goodnight), contacts = listOf(momo, mom),
        settings = listOf(SettingEntry("clipboard", "Clipboard sync", listOf("copy", "paste")), SettingEntry("security", "Lock Orbithread", listOf("biometric", "pin"))),
        now = 1_000_000L, selfId = "android-1",
    )

    private fun top(q: String) = Commands.suggest(q, ctx).first().command

    @Test fun fuzzyScores() {
        assertEquals(100, Fuzzy.score("desk pc", "Desk PC"))
        assertEquals(90, Fuzzy.score("des", "Desk PC"))
        assertEquals(82, Fuzzy.score("pc", "Desk PC"))
        assertEquals(78, Fuzzy.score("pc des", "Desk PC"))
        assertEquals(62, Fuzzy.score("dp", "Desk PC"))
        assertTrue(Fuzzy.score("lptop", "Laptop") > 0, "typo")
        assertTrue(Fuzzy.score("lpt", "Laptop") in 20..45, "subsequence")
        assertEquals(0, Fuzzy.score("xyz", "Laptop"))
        assertEquals(100, Fuzzy.score("cafe", "Café"))
        assertEquals("desk pc 2", Fuzzy.normalize("  Desk-PC (2) "))
    }

    @Test fun damerau() {
        assertEquals(1, Fuzzy.distance("shutdwon", "shutdown"))
        assertEquals(1, Fuzzy.distance("rebot", "reboot"))
        assertEquals(3, Fuzzy.distance("abc", ""))
        assertTrue(Fuzzy.close("shutd", "shutdown"))
    }

    @Test fun delays() {
        assertEquals(listOf("shutdown", "pc") to 1800, Commands.parseDelay(listOf("shutdown", "pc", "in", "30")))
        assertEquals(listOf("sleep") to 900, Commands.parseDelay(listOf("sleep", "in", "15", "min")))
        assertEquals(listOf("restart") to 3600, Commands.parseDelay(listOf("restart", "1h")))
        assertEquals(listOf("lock") to 90, Commands.parseDelay(listOf("lock", "90", "s")))
        assertEquals(listOf("shutdown") to 3600, Commands.parseDelay(listOf("shutdown", "in", "300")), "clamped to 1 h")
        // A lone number is part of a name, not a delay.
        assertEquals(listOf("lock", "pc", "2") to null, Commands.parseDelay(listOf("lock", "pc", "2")))
        assertEquals(emptyList<String>() to null, Commands.parseDelay(emptyList()))
    }

    @Test fun lockLaptop() {
        assertEquals(Command.Run(QuickAction.OnDevice("a2", Actions.LOCK)), top("lock laptop"))
        assertEquals(Command.Run(QuickAction.OnDevice("a2", Actions.LOCK)), top("Laptop lock"))
        assertEquals(Command.Run(QuickAction.OnDevice("a1", Actions.LOCK)), top("lock desk"))
    }

    @Test fun shutdownWithDelay() {
        val s = Commands.suggest("shutdown pc in 30", ctx).first()
        assertEquals(Command.Run(QuickAction.OnDevice("a1", Actions.SHUTDOWN), 1800), s.command)
        assertEquals("Shut down Desk PC in 30 min", s.title)
        assertTrue(s.undoable)
        // Delay ignored for actions that don't take one.
        assertEquals(Command.Run(QuickAction.OnDevice("a1", Actions.SCREEN_OFF), 0), top("screen off desk in 5"))
    }

    @Test fun partialAndTypoVerbs() {
        assertEquals(Command.Run(QuickAction.OnDevice("a2", Actions.SHUTDOWN)), top("laptop shutd"))
        assertEquals(Command.Run(QuickAction.OnDevice("a1", Actions.RESTART)), top("rebot desk"))
    }

    @Test fun holdFlags() {
        val s = Commands.suggest("sign out laptop", ctx).first()
        assertEquals(Command.Run(QuickAction.OnDevice("a2", Actions.LOGOFF)), s.command)
        assertTrue(s.hold)
    }

    @Test fun lockAll() {
        assertEquals(Command.Run(QuickAction.AllPcs(Actions.LOCK)), top("lock all"))
        assertEquals(Command.Run(QuickAction.AllPcs(Actions.LOCK)), top("lock everything"))
        // Bare verb with several PCs: "all" is offered next to each PC.
        val bare = Commands.suggest("lock", ctx).map { it.command }
        assertTrue(Command.Run(QuickAction.AllPcs(Actions.LOCK)) in bare)
        assertTrue(Command.Run(QuickAction.OnDevice("a1", Actions.LOCK)) in bare)
    }

    @Test fun unsupportedActionOpensDevice() {
        val s = Commands.suggest("hibernate desk", ctx).first()
        assertEquals(Command.Open("a1"), s.command)
    }

    @Test fun contacts() {
        assertEquals(Command.Call("Mom", "+1 555 0100"), top("call mom"))
        assertEquals(Command.Text("Mom", "+1 555 0100"), top("text mom"))
        assertEquals(Command.Call("+15550199", "+15550199"), top("call +1 555 0199"))
        assertEquals(Command.Call("Momo Sushi", "030 1234"), top("call sushi"))
        // Without a verb, contacts still match by name.
        assertTrue(Commands.suggest("mom", ctx).any { it.command == Command.Call("Mom", "+1 555 0100") })
    }

    @Test fun scenesDevicesSettings() {
        assertEquals(Command.Run(QuickAction.RunScene("s:1")), top("goodn"))
        assertTrue(Commands.suggest("goodnight", ctx).first().hold, "destructive scene needs a hold")
        assertEquals(Command.Open("a2"), top("laptop"))
        assertEquals(Command.Open("x:1"), top("nas"))
        assertEquals(Command.Setting("clipboard"), Commands.suggest("clipboard sync", ctx).first().command)
        assertEquals(Command.Setting("security"), top("biometric"))
        assertEquals(Command.Run(QuickAction.SendClipboard), top("send clipboard"))
    }

    @Test fun deviceNameAlsoOffersItsActions() {
        val cmds = Commands.suggest("desk", ctx).map { it.command }
        assertEquals(Command.Open("a1"), cmds.first())
        assertTrue(Command.Run(QuickAction.OnDevice("a1", Actions.LOCK)) in cmds)
    }

    @Test fun emptyAndNoise() {
        assertTrue(Commands.suggest("   ", ctx).isEmpty())
        assertTrue(Commands.suggest("zzzzqqq", ctx).isEmpty())
        assertNull(Commands.suggest("lock", ctx.copy(devices = emptyList())).firstOrNull { it.command is Command.Run && (it.command as Command.Run).action is QuickAction.OnDevice })
    }
}
