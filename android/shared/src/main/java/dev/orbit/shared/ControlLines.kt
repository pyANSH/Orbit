// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import android.view.KeyEvent
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.put
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream

// Controlling this phone from a PC through the Orbit app itself, without adb (CTRL-CONTRACT, PROTOCOL 52): the PC wakes
// the phone with an inbox message `control`, the phone opens `GET /api/control/stream` to that PC and does what each
// line says through its Accessibility service ("Control from your PC"), answering with `POST /api/control/reply`.
// Everything here is pure (the KeyEvent values are compile-time constants), so it runs in JVM unit tests; the service,
// the stream and the capture live in `dev.orbit.app.control`.

/** Inbox message `control` (PC → phone): [open] = shared mouse or Phone screen control wanted; [screen] = Phone screen wanted. */
@Serializable
data class ControlBody(val open: Boolean? = null, val screen: ControlScreenAsk? = null)

/** Phone screen through the app: the upload's [session], the picture's longest side at most [max] px, about [kbps]. */
@Serializable
data class ControlScreenAsk(val session: String = "", val max: Int = Control.SCREEN_MAX, val kbps: Int = Control.SCREEN_KBPS)

/**
 * `Report.control`: what this phone can do. [on] = "Control from your PC" is turned on and connected and Orbit isn't
 * turned off here; [keys] = [Control.KEYS_FULL] (Android 13+: real key presses) or [Control.KEYS_TEXT] (older).
 */
@Serializable
data class ControlCaps(val v: Int = Control.V, val on: Boolean = false, val keys: String = Control.KEYS_TEXT)

object Control {
    const val V = 1
    const val KEYS_FULL = "full"
    const val KEYS_TEXT = "text"

    /** A stream with no line for this long is dead: dropped, any finger lifted. */
    const val DEAD_MS = 5_000
    /** After the person's Stop, that PC's `open` and `screen` are refused for this long. */
    const val REFUSE_AFTER_STOP_MS = 60_000L
    /** "Your PC wants to control this phone" (the service is off) at most this often. */
    const val OFF_NOTICE_EVERY_MS = 10 * 60_000L

    const val MAX_TEXT = 4096
    const val MAX_CLIP = 16384
    /** Room for `clip` with [MAX_CLIP] characters each written as a `\uXXXX` escape. */
    const val MAX_LINE = 128 * 1024

    const val SCREEN_MAX = 1920
    const val SCREEN_KBPS = 8000

    /** The PROTOCOL 24 key names a `key` line may carry; any other is refused with an error reply. */
    val NAMED_KEYS = setOf("back", "home", "recents", "notifications", "power", "volume_up", "volume_down")

    /** Android 13+ gives an Accessibility service its own input connection (real key events); older ones get text. */
    fun keysFor(sdk: Int): String = if (sdk >= 33) KEYS_FULL else KEYS_TEXT

    private val SESSION = Regex("[A-Za-z0-9_.-]{1,128}")

    /** [a] with its numbers brought into range; null when the session id is missing or unsafe in a URL. */
    fun screenAsk(a: ControlScreenAsk?): ControlScreenAsk? {
        if (a == null || !SESSION.matches(a.session)) return null
        return a.copy(max = a.max.takeIf { it > 0 }?.coerceIn(320, 4096) ?: SCREEN_MAX, kbps = a.kbps.takeIf { it > 0 }?.coerceIn(100, 100_000) ?: SCREEN_KBPS)
    }
}

/** The lines of `GET /api/control/stream` (NDJSON) and the replies of `POST /api/control/reply`. */
object ControlLines {
    sealed interface Line
    data class Hello(val v: Int) : Line
    /** The mouse at ([x], [y]), 0..1 of the screen as it is turned now, with [buttons] held (1 left, 2 right, 4 middle). */
    data class Pointer(val x: Float, val y: Float, val buttons: Int) : Line
    data object Hide : Line
    /** The pointer's size while this stream lasts, 1..[PointerLines.MAX_SIZE]; 0 = the phone's own. */
    data class PointerSize(val n: Int) : Line
    /** Wheel notches at the pointer: +[dy] = wheel up (content moves down), +[dx] = right. */
    data class Wheel(val dx: Float, val dy: Float) : Line
    /** Android key [code] went down, or up when [up]. */
    data class Key(val code: Int, val up: Boolean) : Line
    data class Text(val text: String) : Line
    /** One finger of Phone screen's viewer (no pointer drawn). */
    data class Touch(val action: MirrorCommands.TouchAction, val x: Float, val y: Float) : Line
    /** A PROTOCOL 24 key name from [Control.NAMED_KEYS]. */
    data class NamedKey(val name: String) : Line
    data class Clip(val text: String) : Line
    data object ClipGet : Line
    data class Ping(val n: Long) : Line
    data object ScreenStop : Line
    data object Blank : Line
    /** A `t` this phone doesn't know: ignored. */
    data class Unknown(val type: String) : Line
    /** Malformed; [reply] true when the PC should hear why (a refused key name, too long a text). */
    data class Bad(val message: String, val reply: Boolean = false) : Line

    fun parse(line: String, maxKeyCode: Int = MirrorCommands.KEY_CODE_CEILING): Line {
        if (line.length > Control.MAX_LINE) return Bad("line too long")
        val t = line.trim()
        if (t.isEmpty()) return Blank
        val o = runCatching { OrbitJson.parseToJsonElement(t) as? JsonObject }.getOrNull() ?: return Bad("not a JSON object")
        val type = o.str("t") ?: return Bad("no type")
        return when (type) {
            "hello" -> Hello(o.num("v")?.toInt() ?: 0)
            "p" -> {
                val x = o.unit("x") ?: return Bad("bad coordinate")
                val y = o.unit("y") ?: return Bad("bad coordinate")
                Pointer(x, y, (o.num("b")?.toInt() ?: 0) and MirrorCommands.BUTTONS_MASK)
            }
            "h" -> Hide
            "ps" -> {
                val n = o.num("n")?.takeIf { it == Math.floor(it) && it >= 0 && it <= PointerLines.MAX_SIZE } ?: return Bad("bad pointer size")
                PointerSize(n.toInt())
            }
            "w" -> {
                val dx = o.num("dx") ?: 0.0
                val dy = o.num("dy") ?: 0.0
                if (!dx.isFinite() || !dy.isFinite()) return Bad("bad scroll amount")
                Wheel(dx.toFloat().coerceIn(-MAX_NOTCHES, MAX_NOTCHES), dy.toFloat().coerceIn(-MAX_NOTCHES, MAX_NOTCHES))
            }
            "k" -> {
                val c = o.num("c")?.takeIf { it == Math.floor(it) }?.toInt() ?: return Bad("bad key code")
                if (c < 1 || c > maxKeyCode) return Bad("bad key code")
                Key(c, o.bool("up") ?: false)
            }
            "text" -> {
                val s = o.str("s") ?: return Bad("bad text")
                if (s.codePointCount(0, s.length) > Control.MAX_TEXT) Bad("text too long", reply = true) else Text(s)
            }
            "touch" -> {
                val a = when (o.str("a")) {
                    "down" -> MirrorCommands.TouchAction.DOWN
                    "move" -> MirrorCommands.TouchAction.MOVE
                    "up" -> MirrorCommands.TouchAction.UP
                    else -> return Bad("bad touch")
                }
                val x = o.unit("x") ?: return Bad("bad coordinate")
                val y = o.unit("y") ?: return Bad("bad coordinate")
                Touch(a, x, y)
            }
            "key" -> {
                val k = o.str("k")?.lowercase() ?: return Bad("bad key")
                if (k in Control.NAMED_KEYS) NamedKey(k) else Bad("The phone can't press the key ${k.take(40)} this way", reply = true)
            }
            "clip" -> {
                val s = o.str("s") ?: return Bad("bad clip")
                if (s.codePointCount(0, s.length) > Control.MAX_CLIP) Bad("clipboard text too long", reply = true) else Clip(s)
            }
            "clipget" -> ClipGet
            "ping" -> Ping(o.num("n")?.toLong() ?: 0L)
            "screenstop" -> ScreenStop
            else -> Unknown(type.take(40))
        }
    }

    // ---- replies (one small JSON object per POST /api/control/reply) ----

    fun pong(n: Long): String = buildJsonObject { put("t", "pong"); put("n", n) }.toString()

    /** The clipboard text, or "none" when there's nothing to give. */
    fun clip(text: String?): String = buildJsonObject {
        put("t", "clip")
        if (text == null) put("none", true) else put("s", text.take(Control.MAX_CLIP * 2).let(::capCodePoints))
    }.toString()

    fun error(why: String): String = buildJsonObject { put("t", "error"); put("why", sentence(why)) }.toString()

    fun busy(why: String): String = buildJsonObject { put("t", "busy"); put("why", sentence(why)) }.toString()

    private fun sentence(s: String) = s.replace(Regex("[\\r\\n]+"), " ").trim().take(300).ifEmpty { "Unknown" }

    private fun capCodePoints(s: String): String =
        if (s.codePointCount(0, s.length) <= Control.MAX_CLIP) s else s.substring(0, s.offsetByCodePoints(0, Control.MAX_CLIP))

    /**
     * Reads [input] line by line (UTF-8, `\n`, an optional `\r` dropped) and hands each to [onLine] as it arrives, until
     * the end of the stream. A line over [Control.MAX_LINE] bytes ends it with an IOException.
     */
    fun readLines(input: InputStream, onLine: (String) -> Unit) {
        val buf = ByteArray(8 * 1024)
        val line = ByteArrayOutputStream(256)
        while (true) {
            val n = input.read(buf)
            if (n < 0) break
            var from = 0
            for (i in 0 until n) {
                if (buf[i] != '\n'.code.toByte()) continue
                line.write(buf, from, i - from)
                from = i + 1
                emit(line, onLine)
            }
            line.write(buf, from, n - from)
            if (line.size() > Control.MAX_LINE) throw IOException("line too long")
        }
        if (line.size() > 0) emit(line, onLine)
    }

    private fun emit(line: ByteArrayOutputStream, onLine: (String) -> Unit) {
        if (line.size() > Control.MAX_LINE) throw IOException("line too long")
        val s = line.toByteArray().decodeToString().removeSuffix("\r")
        line.reset()
        onLine(s)
    }

    private const val MAX_NOTCHES = 50f

    private fun JsonObject.prim(k: String): JsonPrimitive? = this[k] as? JsonPrimitive
    private fun JsonObject.str(k: String): String? = prim(k)?.takeIf { it.isString }?.content
    private fun JsonObject.num(k: String): Double? = prim(k)?.takeIf { !it.isString }?.let { it.longOrNull?.toDouble() ?: it.doubleOrNull }
    private fun JsonObject.bool(k: String): Boolean? = prim(k)?.takeIf { !it.isString }?.content?.toBooleanStrictOrNull()

    /** A 0..1 coordinate; slightly out of range is clamped (a drag past the edge), garbage refused. */
    private fun JsonObject.unit(k: String): Float? {
        val v = num(k)?.takeIf { it.isFinite() } ?: return null
        if (v < -0.5 || v > 1.5) return null
        return v.toFloat().coerceIn(0f, 1f)
    }
}

/**
 * The mouse buttons of two `p` lines in a row: what changed. Left newly held = a finger goes down; left let go = the
 * finger lifts; right newly held = Back; middle newly held = Home.
 */
data class ButtonChange(val leftDown: Boolean, val leftUp: Boolean, val back: Boolean, val home: Boolean) {
    companion object {
        fun of(prev: Int, now: Int): ButtonChange = ButtonChange(
            leftDown = prev and 1 == 0 && now and 1 != 0,
            leftUp = prev and 1 != 0 && now and 1 == 0,
            back = prev and 2 == 0 && now and 2 != 0,
            home = prev and 4 == 0 && now and 4 != 0,
        )
    }
}

/** The PC's keys on the phone through the app: shortcuts done the phone's way, and the edits of the text way. */
object ControlKeys {
    enum class Shortcut { BACK, RECENTS, COPY, CUT, PASTE, SELECT_ALL }

    /**
     * A key going down with [meta] held that the phone does its own way: Esc = Back, Alt+Tab = Recents, Ctrl+C / X / V /
     * A = copy, cut, paste, select all. Null = an ordinary key.
     */
    fun shortcut(code: Int, meta: Int): Shortcut? {
        val ctrl = meta and KeyEvent.META_CTRL_ON != 0
        val alt = meta and KeyEvent.META_ALT_ON != 0
        val others = meta and (KeyEvent.META_ALT_ON or KeyEvent.META_META_ON) != 0
        return when {
            code == KeyEvent.KEYCODE_ESCAPE -> Shortcut.BACK
            code == KeyEvent.KEYCODE_TAB && alt -> Shortcut.RECENTS
            ctrl && !others && code == KeyEvent.KEYCODE_C -> Shortcut.COPY
            ctrl && !others && code == KeyEvent.KEYCODE_X -> Shortcut.CUT
            ctrl && !others && code == KeyEvent.KEYCODE_V -> Shortcut.PASTE
            ctrl && !others && code == KeyEvent.KEYCODE_A -> Shortcut.SELECT_ALL
            else -> null
        }
    }

    /** Shortcuts whose key events never reach the app (the phone does them instead). */
    fun swallowed(s: Shortcut): Boolean = s == Shortcut.BACK || s == Shortcut.RECENTS

    /** An edit of the text way (Android 12 and older): what a non-printing key does to the focused field. */
    enum class Edit { BACKSPACE, DELETE, LEFT, RIGHT, UP, DOWN, HOME, END, ENTER, TAB }

    fun edit(code: Int): Edit? = when (code) {
        KeyEvent.KEYCODE_DEL -> Edit.BACKSPACE
        KeyEvent.KEYCODE_FORWARD_DEL -> Edit.DELETE
        KeyEvent.KEYCODE_DPAD_LEFT -> Edit.LEFT
        KeyEvent.KEYCODE_DPAD_RIGHT -> Edit.RIGHT
        KeyEvent.KEYCODE_DPAD_UP -> Edit.UP
        KeyEvent.KEYCODE_DPAD_DOWN -> Edit.DOWN
        KeyEvent.KEYCODE_MOVE_HOME -> Edit.HOME
        KeyEvent.KEYCODE_MOVE_END -> Edit.END
        KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> Edit.ENTER
        KeyEvent.KEYCODE_TAB -> Edit.TAB
        else -> null
    }

    /** A modifier key (Shift, Ctrl, Alt, Meta, Fn, Sym, Caps / Num / Scroll Lock): nothing to type. */
    fun isModifier(code: Int): Boolean = SharedInput.Keys.modifier(code) != 0 ||
        code == KeyEvent.KEYCODE_CAPS_LOCK || code == KeyEvent.KEYCODE_NUM_LOCK || code == KeyEvent.KEYCODE_SCROLL_LOCK

    /** Ctrl, Alt or Meta held: a printable key is a shortcut, not text. */
    fun commandHeld(meta: Int): Boolean = meta and (KeyEvent.META_CTRL_ON or KeyEvent.META_ALT_ON or KeyEvent.META_META_ON) != 0
}

/**
 * The focused field as the text way sees it ([text], selection [start]..[end], [start] being the anchor) and the field
 * each edit makes. Indices are UTF-16 units; edits never split a surrogate pair.
 */
data class FieldText(val text: String, val start: Int, val end: Int) {
    val lo: Int get() = minOf(start, end)
    val hi: Int get() = maxOf(start, end)
    val selected: String? get() = if (lo == hi) null else text.substring(lo, hi)

    /** [s] in place of the selection; the cursor after it. */
    fun insert(s: String): FieldText {
        val t = text.substring(0, lo) + s + text.substring(hi)
        val at = lo + s.length
        return FieldText(t, at, at)
    }

    fun backspace(): FieldText = when {
        lo != hi -> insert("")
        lo == 0 -> this
        else -> { val from = text.offsetByCodePoints(lo, -1); FieldText(text.substring(0, from) + text.substring(lo), from, from) }
    }

    fun delete(): FieldText = when {
        lo != hi -> insert("")
        hi >= text.length -> this
        else -> { val to = text.offsetByCodePoints(hi, 1); FieldText(text.substring(0, lo) + text.substring(to), lo, lo) }
    }

    /** One character left; with [extend] the selection grows from its anchor, else a selection collapses to its start. */
    fun left(extend: Boolean): FieldText = when {
        extend -> FieldText(text, start, if (end > 0) text.offsetByCodePoints(end, -1) else 0)
        lo != hi -> FieldText(text, lo, lo)
        lo == 0 -> this
        else -> text.offsetByCodePoints(lo, -1).let { FieldText(text, it, it) }
    }

    fun right(extend: Boolean): FieldText = when {
        extend -> FieldText(text, start, if (end < text.length) text.offsetByCodePoints(end, 1) else text.length)
        lo != hi -> FieldText(text, hi, hi)
        hi >= text.length -> this
        else -> text.offsetByCodePoints(hi, 1).let { FieldText(text, it, it) }
    }

    /** To the start of the line (Home), or of the text when [whole]. */
    fun home(extend: Boolean, whole: Boolean = false): FieldText {
        val at = if (whole) 0 else text.lastIndexOf('\n', (end - 1).coerceAtLeast(0)).let { if (it < 0 || end == 0) 0 else it + 1 }
        return if (extend) FieldText(text, start, at) else FieldText(text, at, at)
    }

    fun end(extend: Boolean, whole: Boolean = false): FieldText {
        val at = if (whole) text.length else text.indexOf('\n', end).let { if (it < 0) text.length else it }
        return if (extend) FieldText(text, start, at) else FieldText(text, at, at)
    }

    fun all(): FieldText = FieldText(text, 0, text.length)

    companion object {
        /** A field as Android reports it: a missing or odd selection means the cursor at the end. */
        fun of(text: String, selStart: Int, selEnd: Int): FieldText {
            val n = text.length
            if (selStart < 0 || selEnd < 0 || selStart > n || selEnd > n) return FieldText(text, n, n)
            return FieldText(text, selStart, selEnd)
        }
    }
}
