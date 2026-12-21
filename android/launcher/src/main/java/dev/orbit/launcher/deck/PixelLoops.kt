// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlin.math.sqrt

/** A small picture of [w] × [h] ARGB pixels that the loops draw into, frame after frame, without allocating. */
class PixelGrid(val w: Int, val h: Int) {
    val px = IntArray(w * h)

    fun fill(color: Int) = px.fill(color)

    /** A filled rectangle, cut to the grid. */
    fun rect(x: Int, y: Int, width: Int, height: Int, color: Int) {
        for (yy in maxOf(0, y) until minOf(h, y + height)) for (xx in maxOf(0, x) until minOf(w, x + width)) px[yy * w + xx] = color
    }
}

/**
 * The deck's pixel pictures: each draws frame `t` from nothing but `t`, so any frame can stand still (reduced motion)
 * and no state is kept between frames.
 */
object PixelLoops {
    /** The time between two frames: about eleven a second, the pace of old games. */
    const val FRAME_MS = 90L
    /** The frame shown when nothing may move. */
    const val STILL = 14

    /** A loop that can be picked for a key; [id] is what is stored. */
    enum class Loop(val id: String, val label: String) {
        Warp("warp", "Warp"), Fire("fire", "Fire"), Rain("rain", "Rain"), Code("code", "Code");

        companion object { fun of(id: String?): Loop? = entries.firstOrNull { it.id == id } }
    }

    fun draw(loop: Loop, g: PixelGrid, t: Int) = when (loop) {
        Loop.Warp -> warp(g, t)
        Loop.Fire -> fire(g, t)
        Loop.Rain -> rain(g, t)
        Loop.Code -> code(g, t)
    }

    /** The same "random" number 0..1 for the same [n], every frame. */
    private fun r(n: Double): Double = (sin(n * 127.1) * 43758.5).let { it - floor(it) }
    private fun r(n: Int): Double = r(n.toDouble())

    private fun rgb(v: Int): Int = 0xFF000000.toInt() or v

    private val stars = intArrayOf(rgb(0xFFFFFF), rgb(0xA78BFA), rgb(0x60A5FA))

    private fun warp(g: PixelGrid, t: Int) {
        g.fill(rgb(0x0B0820))
        for (i in 0 until 34) {
            val a = r(i) * 6.28
            val far = (r(i + 50) + t * 0.045) % 1.0
            val d = far * far * g.w * 0.8
            g.rect(floor(g.w / 2 + cos(a) * d).toInt(), floor(g.h / 2 + sin(a) * d).toInt(), if (d > 7) 2 else 1, 1, stars[i % 3])
        }
    }

    private fun fire(g: PixelGrid, t: Int) {
        g.fill(rgb(0x160504))
        for (x in 0 until g.w) {
            val e = g.h * (0.35 + 0.3 * sin(x * 0.5 + t * 0.5) * sin(x * 0.23 - t * 0.33) + 0.28 * r(x + t * 31))
            val top = e * sin(x.toDouble() / g.w * PI) + 3
            var y = 0
            while (y < top) {
                val f = y / top
                g.rect(x, g.h - 1 - y, 1, 1, rgb(when { f < 0.3 -> 0xFDE68A; f < 0.6 -> 0xFB923C; f < 0.85 -> 0xDC2626; else -> 0x7F1D1D }))
                y++
            }
        }
    }

    private fun rain(g: PixelGrid, t: Int) {
        g.fill(rgb(0x0A1626))
        for (i in 0..g.w / 4) {
            val bh = 6 + (r(i) * 10).toInt()
            g.rect(i * 4, g.h - bh, 4, bh, rgb(0x14283F))
            for (y in g.h - bh + 1 until g.h step 2) if (r(i * 9 + y) > 0.5) g.rect(i * 4 + 1, y, 1, 1, rgb(0xFBBF24))
        }
        for (i in 0 until 16) g.rect((r(i + 3) * g.w).toInt(), ((r(i) * g.h + t * (1.5 + r(i + 7))) % g.h).toInt(), 1, 2, rgb(0x7DD3FC))
    }

    private fun code(g: PixelGrid, t: Int) {
        g.fill(rgb(0x03120B))
        for (x in 0 until g.w step 2) {
            val p = (r(x) * g.h * 2 + t * (0.5 + r(x + 1))) % (g.h * 1.6)
            for (y in 0 until 9) {
                val row = floor(p - y).toInt()
                if (r(x * 7 + row) > 0.2) g.rect(x, row, 1, 1, if (y == 0) rgb(0xEAFFF5) else mix(0x03120B, 0x34D399, 1 - y / 9f))
            }
        }
    }

    /** [over] on [under] at [a], opaque. */
    private fun mix(under: Int, over: Int, a: Float): Int {
        fun part(shift: Int): Int = ((under shr shift and 0xFF) * (1 - a) + (over shr shift and 0xFF) * a).roundToInt() shl shift
        return rgb(part(16) or part(8) or part(0))
    }

    /** A low sun over a grid road: the cover of whatever comes without one, and the deck's quiet state. */
    fun sun(g: PixelGrid, t: Int) {
        val hz = (g.h * 0.6).toInt()
        for (y in 0 until hz) g.rect(0, y, g.w, 1, rgb((30 + y * 8).coerceAtMost(255) shl 16 or ((12 + y * 2).coerceAtMost(255) shl 8) or (70 + y * 3).coerceAtMost(255)))
        val radius = g.h * 0.32
        for (y in -radius.toInt()..(radius * 0.8).toInt()) {
            if (y > 0 && y % 3 == 2) continue
            val q = sqrt(radius * radius - y * y).toInt()
            g.rect(g.w / 2 - q, hz - 3 + y, q * 2, 1, rgb(if (y < -2) 0xFDE047 else 0xFB7185))
        }
        g.rect(0, hz, g.w, g.h - hz, rgb(0x12061F))
        val line = rgb(0xE879F9)
        for (i in 0 until 5) {
            val z = ((i + t * 0.12) % 5) / 5
            g.rect(0, hz + (z * z * (g.h - hz)).toInt(), g.w, 1, line)
        }
        for (i in -5..5) for (y in hz until g.h) g.rect(floor(g.w / 2 + i * (3 + (y - hz) * 0.9)).toInt(), y, 1, 1, line)
    }

    private val invader = arrayOf("00100000100", "00010001000", "00111111100", "01101110110", "11111111111", "10111111101", "10100000101", "00011011000")
    const val INVADERS_W = 30
    const val INVADERS_H = 18

    /** Two invaders that hop in turn, on nothing: the agents at work. */
    fun invaders(g: PixelGrid, t: Int) {
        g.fill(0)
        for (n in 0..1) {
            val hop = ((t shr 2) + n) and 1
            for (y in invader.indices) for (x in invader[y].indices)
                if (invader[y][x] == '1') g.rect((if (n == 0) 1 else 17) + x, y + 4 + hop * 2, 1, 1, rgb(if (n == 0) 0x34D399 else 0xA78BFA))
        }
    }
}

/** The equalizer's levels: 16 bands of 0..1, each drawn as up to [SEGMENTS] blocks. */
object Equalizer {
    const val SEGMENTS = 11

    /** What band [i] does at frame [t] while something plays whose sound can't be measured (it is on the phone, or an older PC). */
    fun decorative(i: Int, t: Int): Float = decorative(i, t.toFloat())

    fun decorative(i: Int, t: Float): Float =
        ((0.25 + 0.75 * kotlin.math.abs(sin(t * 0.31 + i * 0.9) * sin(t * 0.17 + i * 0.4))) * (1 - i * 0.028)).toFloat()

    /** [ms] on: every level nears its goal, fast up and slower down, so it leaps with the beat and sinks after it. */
    fun ease(levels: FloatArray, ms: Float = PixelLoops.FRAME_MS.toFloat(), goal: (Int) -> Float) {
        for (i in levels.indices) {
            val way = goal(i) - levels[i]
            levels[i] += way * (1f - kotlin.math.exp(-ms / if (way > 0) RISE_MS else FALL_MS))
        }
    }

    /** The marks over the bands: pushed up by them, falling back faster and faster ([speed], levels per second). */
    fun caps(caps: FloatArray, speed: FloatArray, levels: FloatArray, ms: Float) {
        for (i in caps.indices) {
            speed[i] += ms / 1000f * 1.6f
            caps[i] = (caps[i] - speed[i] * ms / 1000f).coerceAtLeast(0f)
            if (caps[i] <= levels[i]) { caps[i] = levels[i]; speed[i] = 0f }
        }
    }

    private const val RISE_MS = 55f
    private const val FALL_MS = 170f

    /** Blocks lit for a level: always the lowest, so silence is a line and not a gap. */
    fun blocks(level: Float): Int = (level * SEGMENTS).roundToInt().coerceIn(1, SEGMENTS)
}
