// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import android.view.KeyEvent
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.ByteArrayInputStream
import java.io.IOException
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertIs
import kotlin.test.assertNull
import kotlin.test.assertTrue

/** CTRL-CONTRACT 4: the control stream's lines, the replies, the report field and the message body. */
class ControlLinesTest {
    private fun p(s: String) = ControlLines.parse(s)

    @Test fun everyLineOfTheContract() {
        assertEquals(ControlLines.Hello(1), p("""{"t":"hello","v":1}"""))
        assertEquals(ControlLines.Pointer(0.42f, 0.17f, 0), p("""{"t":"p","x":0.42,"y":0.17,"b":0}"""))
        assertEquals(ControlLines.Pointer(1f, 0f, 5), p("""{"t":"p","x":1.2,"y":-0.1,"b":5}""")) // clamped
        assertEquals(ControlLines.Pointer(0.5f, 0.5f, 7), p("""{"t":"p","x":0.5,"y":0.5,"b":255}""")) // only left, right, middle
        assertEquals(ControlLines.Hide, p("""{"t":"h"}"""))
        assertEquals(ControlLines.PointerSize(5), p("""{"t":"ps","n":5}"""))
        assertEquals(ControlLines.PointerSize(0), p("""{"t":"ps","n":0}"""))
        for (n in listOf("16", "-1", "1.5", "\"x\"")) assertTrue(p("""{"t":"ps","n":$n}""") is ControlLines.Bad, n)
        assertEquals(ControlLines.Wheel(0f, -1f), p("""{"t":"w","dx":0,"dy":-1}"""))
        assertEquals(ControlLines.Wheel(0f, 2f), p("""{"t":"w","dy":2}"""))
        assertEquals(ControlLines.Key(29, false), p("""{"t":"k","c":29,"up":false}"""))
        assertEquals(ControlLines.Key(29, true), p("""{"t":"k","c":29,"up":true}"""))
        assertEquals(ControlLines.Text("héllo 😀"), p("""{"t":"text","s":"héllo 😀"}"""))
        assertEquals(ControlLines.Touch(MirrorCommands.TouchAction.DOWN, 0.5f, 0.5f), p("""{"t":"touch","a":"down","x":0.5,"y":0.5}"""))
        assertEquals(ControlLines.Touch(MirrorCommands.TouchAction.UP, 0.25f, 0.75f), p("""{"t":"touch","a":"up","x":0.25,"y":0.75}"""))
        assertEquals(ControlLines.NamedKey("back"), p("""{"t":"key","k":"back"}"""))
        assertEquals(ControlLines.NamedKey("power"), p("""{"t":"key","k":"power"}"""))
        assertEquals(ControlLines.Clip("abc"), p("""{"t":"clip","s":"abc"}"""))
        assertEquals(ControlLines.ClipGet, p("""{"t":"clipget"}"""))
        assertEquals(ControlLines.Ping(17), p("""{"t":"ping","n":17}"""))
        assertEquals(ControlLines.ScreenStop, p("""{"t":"screenstop"}"""))
    }

    @Test fun unknownIsIgnoredAndGarbageRefused() {
        assertEquals(ControlLines.Unknown("later"), p("""{"t":"later","x":1}"""))
        assertEquals(ControlLines.Blank, p("   "))
        assertIs<ControlLines.Bad>(p("not json"))
        assertIs<ControlLines.Bad>(p("""["t","p"]"""))
        assertIs<ControlLines.Bad>(p("""{"x":1}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"p","x":"a","y":0}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"p","x":7,"y":0}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"k","c":0}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"k","c":1.5}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"k","c":5000}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"touch","a":"tap","x":0,"y":0}"""))
        // silent unless the PC should hear why
        assertFalse((p("not json") as ControlLines.Bad).reply)
    }

    @Test fun refusedKeysAndTooLongTextAreAnswered() {
        val k = p("""{"t":"key","k":"enter"}""")
        assertIs<ControlLines.Bad>(k)
        assertTrue(k.reply)
        val long = "x".repeat(Control.MAX_TEXT + 1)
        assertTrue((p("""{"t":"text","s":"$long"}""") as ControlLines.Bad).reply)
        assertEquals(ControlLines.Text("x".repeat(Control.MAX_TEXT)), p("""{"t":"text","s":"${"x".repeat(Control.MAX_TEXT)}"}"""))
        // 4096 characters, counted as characters (an emoji is one)
        assertIs<ControlLines.Text>(p("""{"t":"text","s":"${"😀".repeat(Control.MAX_TEXT)}"}"""))
        assertIs<ControlLines.Bad>(p("""{"t":"clip","s":"${"y".repeat(Control.MAX_CLIP + 1)}"}"""))
    }

    @Test fun replies() {
        assertEquals("""{"t":"pong","n":17}""", ControlLines.pong(17))
        assertEquals("""{"t":"clip","s":"a\"b"}""", ControlLines.clip("a\"b"))
        assertEquals("""{"t":"clip","none":true}""", ControlLines.clip(null))
        val e = OrbitJson.parseToJsonElement(ControlLines.error("nothing\nfocused")).jsonObject
        assertEquals("error", e["t"]!!.jsonPrimitive.content)
        assertEquals("nothing focused", e["why"]!!.jsonPrimitive.content)
        assertEquals("busy", OrbitJson.parseToJsonElement(ControlLines.busy("locked")).jsonObject["t"]!!.jsonPrimitive.content)
    }

    @Test fun linesAreReadAsTheyCome() {
        val got = mutableListOf<String>()
        ControlLines.readLines(ByteArrayInputStream("{\"t\":\"hello\",\"v\":1}\r\n{\"t\":\"text\",\"s\":\"é\"}\n\n{\"t\":\"h\"}".toByteArray()), got::add)
        assertEquals(listOf("""{"t":"hello","v":1}""", """{"t":"text","s":"é"}""", "", """{"t":"h"}"""), got)
        assertFailsWith<IOException> {
            ControlLines.readLines(ByteArrayInputStream(ByteArray(Control.MAX_LINE + 10) { 'a'.code.toByte() })) {}
        }
    }

    @Test fun reportAndMessage() {
        val r = OrbitJson.parseToJsonElement(encodeJson(Report(id = "a", name = "b", control = ControlCaps(on = true, keys = Control.KEYS_FULL)))).jsonObject
        assertEquals("""{"v":1,"on":true,"keys":"full"}""", r["control"].toString())
        assertFalse("control" in OrbitJson.parseToJsonElement(encodeJson(Report(id = "a", name = "b"))).jsonObject)
        assertEquals(Control.KEYS_FULL, Control.keysFor(33))
        assertEquals(Control.KEYS_TEXT, Control.keysFor(32))

        val m = Msg(id = "1", type = Msgs.CONTROL, from = "pc",
            body = OrbitJson.parseToJsonElement("""{"screen":{"session":"s-1","max":99999,"kbps":8000}}""").jsonObject)
        val b = m.bodyAs<ControlBody>()!!
        assertNull(b.open)
        assertEquals(ControlScreenAsk("s-1", 4096, 8000), Control.screenAsk(b.screen))
        assertNull(Control.screenAsk(ControlScreenAsk("../x y")))
        assertNull(Control.screenAsk(null))
        assertEquals(true, Msg(id = "2", type = Msgs.CONTROL, from = "pc", body = OrbitJson.parseToJsonElement("""{"open":true}""").jsonObject).bodyAs<ControlBody>()!!.open)
    }

    @Test fun buttons() {
        assertEquals(ButtonChange(leftDown = true, leftUp = false, back = false, home = false), ButtonChange.of(0, 1))
        assertEquals(ButtonChange(leftDown = false, leftUp = true, back = false, home = false), ButtonChange.of(1, 0))
        assertEquals(ButtonChange(leftDown = false, leftUp = false, back = true, home = false), ButtonChange.of(0, 2))
        assertEquals(ButtonChange(leftDown = false, leftUp = false, back = false, home = true), ButtonChange.of(2, 6))
        assertEquals(ButtonChange(false, false, false, false), ButtonChange.of(1, 1)) // held: a drag, nothing new
    }

    @Test fun shortcuts() {
        val ctrl = KeyEvent.META_CTRL_ON or KeyEvent.META_CTRL_LEFT_ON
        val alt = KeyEvent.META_ALT_ON or KeyEvent.META_ALT_LEFT_ON
        assertEquals(ControlKeys.Shortcut.BACK, ControlKeys.shortcut(KeyEvent.KEYCODE_ESCAPE, 0))
        assertEquals(ControlKeys.Shortcut.RECENTS, ControlKeys.shortcut(KeyEvent.KEYCODE_TAB, alt))
        assertNull(ControlKeys.shortcut(KeyEvent.KEYCODE_TAB, 0))
        assertEquals(ControlKeys.Shortcut.COPY, ControlKeys.shortcut(KeyEvent.KEYCODE_C, ctrl))
        assertEquals(ControlKeys.Shortcut.CUT, ControlKeys.shortcut(KeyEvent.KEYCODE_X, ctrl or KeyEvent.META_SHIFT_ON))
        assertEquals(ControlKeys.Shortcut.PASTE, ControlKeys.shortcut(KeyEvent.KEYCODE_V, ctrl))
        assertEquals(ControlKeys.Shortcut.SELECT_ALL, ControlKeys.shortcut(KeyEvent.KEYCODE_A, ctrl))
        assertNull(ControlKeys.shortcut(KeyEvent.KEYCODE_C, 0))
        assertNull(ControlKeys.shortcut(KeyEvent.KEYCODE_C, ctrl or alt)) // Ctrl+Alt+C is the app's
        assertTrue(ControlKeys.swallowed(ControlKeys.Shortcut.BACK))
        assertFalse(ControlKeys.swallowed(ControlKeys.Shortcut.COPY))
        assertTrue(ControlKeys.isModifier(KeyEvent.KEYCODE_SHIFT_LEFT))
        assertTrue(ControlKeys.isModifier(KeyEvent.KEYCODE_CAPS_LOCK))
        assertFalse(ControlKeys.isModifier(KeyEvent.KEYCODE_A))
        assertEquals(ControlKeys.Edit.BACKSPACE, ControlKeys.edit(KeyEvent.KEYCODE_DEL))
        assertEquals(ControlKeys.Edit.ENTER, ControlKeys.edit(KeyEvent.KEYCODE_NUMPAD_ENTER))
        assertNull(ControlKeys.edit(KeyEvent.KEYCODE_A))
    }

    @Test fun textWayEdits() {
        val f = FieldText.of("hello", 5, 5)
        assertEquals(FieldText("hello!", 6, 6), f.insert("!"))
        assertEquals(FieldText("hell", 4, 4), f.backspace())
        assertEquals(f, f.delete())
        assertEquals(FieldText("hello", 4, 4), f.left(false))
        assertEquals(FieldText("hello", 5, 3), f.left(true).left(true))
        assertEquals("lo", f.left(true).left(true).selected)
        assertEquals(FieldText("helX", 4, 4), f.left(true).left(true).insert("X"))
        assertEquals(FieldText("hel", 3, 3), f.left(true).left(true).backspace())
        assertEquals(FieldText("hello", 0, 0), f.home(false))
        assertEquals(FieldText("hello", 0, 5), FieldText.of("hello", 2, 2).all())
        // a surrogate pair is one character
        val e = FieldText.of("a😀", 3, 3)
        assertEquals(FieldText("a", 1, 1), e.backspace())
        assertEquals(FieldText("a😀", 1, 1), e.left(false))
        assertEquals(FieldText("a", 1, 1), FieldText.of("a😀", 1, 1).delete())
        // lines
        val m = FieldText.of("one\ntwo", 6, 6)
        assertEquals(FieldText("one\ntwo", 4, 4), m.home(false))
        assertEquals(FieldText("one\ntwo", 7, 7), m.end(false))
        assertEquals(FieldText("one\ntwo", 0, 0), m.home(false, whole = true))
        // what Android reports without a selection: the cursor at the end
        assertEquals(FieldText("abc", 3, 3), FieldText.of("abc", -1, -1))
        assertEquals(FieldText("", 0, 0).backspace(), FieldText("", 0, 0))
    }
}
