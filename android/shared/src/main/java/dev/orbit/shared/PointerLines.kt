// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

/**
 * The pointer picture's socket (PROTOCOL 24, shared mouse): the Orbit app listens on the abstract local socket
 * [SOCKET]; the PC reaches it through `adb forward tcp:0 localabstract:dev.orbit.pointer`. Pure parsing and
 * placement, unit-tested; the socket and the window live in `dev.orbit.app.pointer`.
 */
object PointerLines {
    const val SOCKET = "dev.orbit.pointer"

    /** Written by the app when a connection is taken. */
    const val GREETING = "orbit-pointer 1"

    /** Written once, after the first `m`, when the pointer could be drawn. */
    const val OK = "ok"

    /** A line longer than this ends the connection (the PC's lines are a few dozen bytes). */
    const val MAX_LINE = 256

    /** The largest pointer size (Windows' own scale: 1 is the normal pointer, each step half of it more). */
    const val MAX_SIZE = 15

    /** How many times its normal size the pointer is drawn for size [n]. */
    fun scaleOf(n: Int): Float = 1f + (n.coerceIn(1, MAX_SIZE) - 1) * 0.5f

    /** Only adb's shell user (2000) and root (0) may connect. */
    fun allowedPeer(uid: Int): Boolean = uid == 0 || uid == 2000

    sealed interface Line
    /** Show the pointer with its tip at ([x], [y]), 0..1 of the screen as it is turned now. */
    data class Move(val x: Float, val y: Float) : Line
    data object Hide : Line
    /** The pointer's size from here on, 1..[MAX_SIZE] as Windows counts them; 0 = the phone's own. */
    data class Size(val n: Int) : Line
    data object Blank : Line
    data class Bad(val message: String) : Line

    fun parse(line: String): Line {
        val t = line.trim()
        if (t.isEmpty()) return Blank
        val parts = t.split(WS)
        return when (parts[0]) {
            "h" -> if (parts.size == 1) Hide else Bad("usage: h")
            "m" -> {
                if (parts.size != 3) return Bad("usage: m X Y")
                val x = unit(parts[1]) ?: return Bad("bad coordinate")
                val y = unit(parts[2]) ?: return Bad("bad coordinate")
                Move(x, y)
            }
            "s" -> parts.getOrNull(1)?.takeIf { parts.size == 2 }?.toIntOrNull()?.takeIf { it in 0..MAX_SIZE }?.let(::Size) ?: Bad("usage: s N")
            else -> Bad("unknown line")
        }
    }

    /** `error <why>` on one line. */
    fun error(why: String): String = MirrorCommands.error(why)

    /**
     * Where the pointer's window goes for a tip at pixel ([tipX], [tipY]): one pixel right of and below the tip, so
     * the tip's own pixel is outside the window. A touch or click there then never passes through Orbit's window
     * (Android 12+ blocks touches through another app's window; `filterTouchesWhenObscured` views ignore them).
     */
    fun windowAt(tipX: Int, tipY: Int): Pair<Int, Int> = Pair(tipX + 1, tipY + 1)

    /** [v] (0..1) of a [size] px edge → the pixel, as the injector computes it for `pointer`. */
    fun pixel(v: Float, size: Int): Int = MirrorCommands.scale(v, size).toInt()

    /** A 0..1 coordinate; slightly out of range is clamped, garbage refused (as the injector's). */
    private fun unit(s: String): Float? {
        val v = s.toFloatOrNull()?.takeIf { it.isFinite() } ?: return null
        if (v < -0.5f || v > 1.5f) return null
        return v.coerceIn(0f, 1f)
    }

    private val WS = Regex("\\s+")
}
