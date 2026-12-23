// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import dev.orbit.shared.Actions
import dev.orbit.shared.DeckResult
import dev.orbit.shared.RunCommands

/** Where a deck tile is between a touch and its result. Times are any monotonic milliseconds. */
sealed interface TileState {
    data object Idle : TileState
    /** A finger is down on a tile that needs a long hold; it runs once held for [Actions.HOLD_MS]. */
    data class Holding(val since: Long) : TileState
    /** Let go too early: the tile says how it works for a moment. */
    data class Hint(val until: Long) : TileState
    /** Sent to Orbit, no answer yet. */
    data object Running : TileState
    data class Done(val message: String, val until: Long) : TileState
    data class Failed(val message: String, val until: Long) : TileState
    /** A delayed shutdown or restart went out: Undo is offered from [since] to [until] with these handles. */
    data class Undo(val ids: List<String>, val message: String, val since: Long, val until: Long) : TileState
    /** A saved command's run ended while its key was on screen: how it went, and until [until] a tap opens it in Orbit. */
    data class Ended(val ok: Boolean, val message: String, val until: Long) : TileState
}

/** What the tile must do after a transition. */
sealed interface TileEffect {
    /** Send the tile's action to Orbit. */
    data object Run : TileEffect
    data class Cancel(val ids: List<String>) : TileEffect
    /** Orbit finishes it in its own window. */
    data object OpenOrbit : TileEffect
}

/**
 * The deck tile's rules, without a screen or a clock of its own: a plain tile runs on the tap; a tile whose action
 * can't be taken back runs only after a hold of [Actions.HOLD_MS] (letting go earlier does nothing but explain); one
 * that can be taken back runs at once and offers Undo for as long as Orbit says. A tile that is busy ignores touches.
 */
object TileMachine {
    const val DONE_MS = 1_600L
    const val FAILED_MS = 4_500L
    const val HINT_MS = 1_800L
    /** How long a command's result stays on its key, with a tap leading to what it printed. */
    const val ENDED_MS = 8_000L

    data class Step(val state: TileState, val effect: TileEffect? = null)

    private fun busy(s: TileState) = s is TileState.Running || s is TileState.Holding

    /** A finger went down. */
    fun down(s: TileState, hold: Boolean, now: Long, run: String = ""): Step = when {
        busy(s) || s is TileState.Undo -> Step(s)
        watching(s, run) -> Step(s) // no hold: the tap opens it
        hold -> Step(TileState.Holding(now))
        else -> Step(s) // a plain tile acts on the tap, not on the touch
    }

    /** The finger came up on the tile ([tap]) or left it. */
    fun up(s: TileState, hold: Boolean, tap: Boolean, now: Long, run: String = ""): Step = when {
        watching(s, run) -> if (tap) Step(TileState.Idle, TileEffect.OpenOrbit) else Step(s)
        s is TileState.Holding -> if (now - s.since >= Actions.HOLD_MS) Step(TileState.Running, TileEffect.Run) else Step(TileState.Hint(now + HINT_MS))
        busy(s) || s is TileState.Undo -> Step(s)
        !hold && tap -> Step(TileState.Running, TileEffect.Run)
        else -> Step(s)
    }

    /** Time went by: a hold that is long enough runs without waiting for the finger; messages end. */
    fun tick(s: TileState, now: Long): Step = when (s) {
        is TileState.Holding -> if (now - s.since >= Actions.HOLD_MS) Step(TileState.Running, TileEffect.Run) else Step(s)
        is TileState.Hint -> if (now >= s.until) Step(TileState.Idle) else Step(s)
        is TileState.Done -> if (now >= s.until) Step(TileState.Idle) else Step(s)
        is TileState.Failed -> if (now >= s.until) Step(TileState.Idle) else Step(s)
        is TileState.Undo -> if (now >= s.until) Step(TileState.Idle) else Step(s)
        is TileState.Ended -> if (now >= s.until) Step(TileState.Idle) else Step(s)
        else -> Step(s)
    }

    // ---- saved commands (PROTOCOL 57): the key follows the run the snapshot reports ----

    /**
     * A tap on this key opens the command in Orbit instead of starting it: while it runs (to watch or stop it), and
     * for a moment after it ended (to read what it printed).
     */
    fun watching(s: TileState, run: String): Boolean = s is TileState.Ended || (run == RunCommands.RUNNING && (s is TileState.Idle || s is TileState.Done))

    /** The snapshot's run for this key went from [was] to [run]: a run that ended shows its result on the key. */
    fun ran(s: TileState, was: String, run: String, exit: Int?, now: Long): Step = when {
        was != RunCommands.RUNNING || run == RunCommands.RUNNING || run.isEmpty() -> Step(s)
        busy(s) || s is TileState.Undo -> Step(s)
        else -> Step(TileState.Ended(run == RunCommands.DONE, "${runLine(run, exit)} · tap for output", now + ENDED_MS))
    }

    /** A command's last run on its key: "Running", "Worked", "Failed, exit 3", "Ran out of time", "Stopped". */
    fun runLine(run: String, exit: Int?): String = RunCommands.word(run, exit ?: 0)

    /** 0..1 of the hold. */
    fun holdProgress(s: TileState, now: Long): Float =
        if (s is TileState.Holding) ((now - s.since).toFloat() / Actions.HOLD_MS).coerceIn(0f, 1f) else 0f

    /** 1..0 of the time Undo is still offered. */
    fun undoLeft(s: TileState, now: Long): Float =
        if (s is TileState.Undo && s.until > s.since) ((s.until - now).toFloat() / (s.until - s.since)).coerceIn(0f, 1f) else 0f

    /** Orbit answered (null: it couldn't be asked). Only a tile that is waiting takes an answer. */
    fun result(s: TileState, r: DeckResult?, now: Long): Step = when {
        s !is TileState.Running -> Step(s)
        r == null -> Step(TileState.Failed("Orbithread didn't answer.", now + FAILED_MS))
        r.needsOrbit -> Step(TileState.Idle, TileEffect.OpenOrbit)
        !r.ok -> Step(TileState.Failed(r.message.ifBlank { "It didn't work." }, now + FAILED_MS))
        r.undo.isNotEmpty() && r.undoMs > 0 -> Step(TileState.Undo(r.undo, r.message, now, now + r.undoMs))
        else -> Step(TileState.Done(r.message, now + DONE_MS))
    }

    /** Undo was pressed. */
    fun undo(s: TileState): Step = if (s is TileState.Undo) Step(TileState.Running, TileEffect.Cancel(s.ids)) else Step(s)
}
