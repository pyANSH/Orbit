// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

/** UI metadata of one action (PROTOCOL 4.1). Destructive actions must be confirmed before sending. */
data class ActionInfo(
    val id: String,
    val label: String,
    /** R.drawable.ic_* of the :shared module (white strokes, tint them). */
    val iconRes: Int,
    val destructive: Boolean = false,
)

object Actions {
    const val SHUTDOWN = "shutdown"
    const val RESTART = "restart"
    const val SLEEP = "sleep"
    const val HIBERNATE = "hibernate"
    const val LOCK = "lock"
    const val LOGOFF = "logoff"
    const val SCREEN_OFF = "screen_off"
    const val CANCEL = "cancel"
    const val MUTE = "mute"
    const val VOLUME_DOWN = "volume_down"
    const val VOLUME_UP = "volume_up"
    const val PLAY_PAUSE = "play_pause"
    const val NEXT = "next"
    const val PREVIOUS = "previous"
    const val WAKE = "wake"
    /** v1.1 (PROTOCOL 9): agents, phones and their watch/earbuds/headphones accessories. */
    const val RING = "ring"
    const val RING_STOP = "ring_stop"
    /** v1.1: media Stop key on agents (sent on incoming calls). */
    const val PAUSE_MEDIA = "pause_media"
    const val CUSTOM_PREFIX = "custom:"
    /** v1.3 (PROTOCOL 15): agents with screen control on. Client-side: open the viewer. */
    const val SCREEN = "screen"
    /** Client-side only: the viewer in touchpad mode (offered with [SCREEN]). */
    const val TOUCHPAD = "touchpad"
    /** v1.4 (PROTOCOL 16): device-sheet controls, not grid tiles. volume_set carries `value` 0..100. */
    const val KEEP_AWAKE_ON = "keep_awake_on"
    const val KEEP_AWAKE_OFF = "keep_awake_off"
    const val VOLUME_SET = "volume_set"
    const val MUTE_ON = "mute_on"
    const val MUTE_OFF = "mute_off"
    /**
     * v1.5 (PROTOCOL 18): the old ids. Agents from 6.x take them as Orbit power saver; older agents switch the system's
     * power plan with them. Sent only to a PC that doesn't offer [ORBIT_SAVER_ON].
     */
    const val POWER_SAVER_ON = "power_saver_on"
    const val POWER_SAVER_OFF = "power_saver_off"
    /** PROTOCOL 18: Orbit power saver, Orbit's own low-resource mode on that PC; not grid tiles. */
    const val ORBIT_SAVER_ON = "orbit_saver_on"
    const val ORBIT_SAVER_OFF = "orbit_saver_off"
    /** v2 UX, client-side only: Orbit power saver toggle (on/off from the device's known state, see [Quick.saverAction]). */
    const val POWER_SAVER = "power_saver"
    /** PROTOCOL 18.1: gaming mode on (for 3 hours) / off; not grid tiles. */
    const val GAMING_ON = "gaming_on"
    const val GAMING_OFF = "gaming_off"
    /** Client-side only: gaming mode toggle (on/off from the PC's known state, see [Quick.gamingAction]). */
    const val GAMING = "gaming"
    /** PROTOCOL 53: Coding mode on (optional `value` minutes; none = until turned off) / off; not grid tiles. */
    const val CODING_ON = "coding_on"
    const val CODING_OFF = "coding_off"
    /** Client-side only: Coding mode toggle (on/off from the PC's known state, see [Quick.codingAction]). */
    const val CODING = "coding"

    /**
     * v2 UX "Undo instead of confirm": [isUndoable] actions are sent with this delay (PROTOCOL 4.1 `delaySec`) and an
     * Undo shown for [UNDO_WINDOW_MS] sends `cancel` (PROTOCOL 16: the agent aborts the pending action).
     */
    const val UNDO_DELAY_SEC = 10
    const val UNDO_WINDOW_MS = 5_000L
    /** Hold-to-confirm duration for destructive actions that can't be undone. */
    const val HOLD_MS = 600L

    /** Every built-in action in display order (primary first, then "more"). */
    val all: List<ActionInfo> = listOf(
        ActionInfo(SHUTDOWN, "Shut down", R.drawable.ic_power, destructive = true),
        ActionInfo(RESTART, "Restart", R.drawable.ic_restart, destructive = true),
        ActionInfo(SLEEP, "Sleep", R.drawable.ic_sleep),
        ActionInfo(LOCK, "Lock", R.drawable.ic_lock),
        ActionInfo(WAKE, "Wake", R.drawable.ic_wake),
        ActionInfo(HIBERNATE, "Hibernate", R.drawable.ic_hibernate, destructive = true),
        ActionInfo(LOGOFF, "Sign out", R.drawable.ic_logout, destructive = true),
        ActionInfo(SCREEN_OFF, "Screen off", R.drawable.ic_screen_off),
        ActionInfo(CANCEL, "Cancel shutdown", R.drawable.ic_close),
        ActionInfo(MUTE, "Mute", R.drawable.ic_mute),
        ActionInfo(VOLUME_DOWN, "Vol −", R.drawable.ic_volume_down),
        ActionInfo(VOLUME_UP, "Vol +", R.drawable.ic_volume_up),
        ActionInfo(PLAY_PAUSE, "Play/Pause", R.drawable.ic_play),
        ActionInfo(PREVIOUS, "Previous", R.drawable.ic_previous),
        ActionInfo(NEXT, "Next", R.drawable.ic_next),
        ActionInfo(RING, "Ring", R.drawable.ic_ring),
        ActionInfo(RING_STOP, "Stop ringing", R.drawable.ic_ring_off),
        ActionInfo(SCREEN, "Screen", R.drawable.ic_pc),
        ActionInfo(TOUCHPAD, "Trackpad", R.drawable.ic_mouse),
    )
    /** v1.4 controls (sliders / toggles in the device sheet); known for labels, never in [forDevice]. */
    private val controls: List<ActionInfo> = listOf(
        ActionInfo(KEEP_AWAKE_ON, "Keep awake", R.drawable.ic_wake),
        ActionInfo(KEEP_AWAKE_OFF, "Allow sleep", R.drawable.ic_sleep),
        ActionInfo(VOLUME_SET, "Volume", R.drawable.ic_volume_up),
        ActionInfo(MUTE_ON, "Mute", R.drawable.ic_mute),
        ActionInfo(MUTE_OFF, "Unmute", R.drawable.ic_volume_up),
        ActionInfo(POWER_SAVER_ON, "Orbithread power saver on", R.drawable.ic_battery_low),
        ActionInfo(POWER_SAVER_OFF, "Orbithread power saver off", R.drawable.ic_battery_full),
        ActionInfo(ORBIT_SAVER_ON, "Orbithread power saver on", R.drawable.ic_battery_low),
        ActionInfo(ORBIT_SAVER_OFF, "Orbithread power saver off", R.drawable.ic_battery_full),
        ActionInfo(POWER_SAVER, "Orbithread power saver", R.drawable.ic_battery_low),
        ActionInfo(GAMING_ON, "Gaming mode on", R.drawable.ic_gamepad),
        ActionInfo(GAMING_OFF, "Gaming mode off", R.drawable.ic_gamepad),
        ActionInfo(GAMING, "Gaming mode", R.drawable.ic_gamepad),
        ActionInfo(CODING_ON, "Coding mode on", R.drawable.ic_leaf),
        ActionInfo(CODING_OFF, "Coding mode off", R.drawable.ic_leaf),
        ActionInfo(CODING, "Coding mode", R.drawable.ic_leaf),
    )
    private val byId = (all + controls).associateBy { it.id }

    val PRIMARY_IDS: List<String> = listOf(SHUTDOWN, RESTART, SLEEP, LOCK, WAKE)
    /** The fixed 5 buttons of the control widget, in order. */
    val PRIMARY: List<ActionInfo> = PRIMARY_IDS.map { byId.getValue(it) }

    fun isDestructive(id: String): Boolean = byId[id]?.destructive == true
    /** Delayed by [UNDO_DELAY_SEC] and cancellable: shutdown and restart (`shutdown.exe /t` + `/a`). */
    fun isUndoable(id: String): Boolean = id == SHUTDOWN || id == RESTART
    /** Destructive and not undoable (sign out, hibernate): hold to confirm. */
    fun needsHold(id: String): Boolean = isDestructive(id) && !isUndoable(id)
    fun isCustom(id: String): Boolean = id.startsWith(CUSTOM_PREFIX)
    fun isScreen(id: String): Boolean = id == SCREEN || id == TOUCHPAD
    /** Client-side toggles: sent as their on or off action by [Quick.targets] (power saver, gaming mode, coding mode). */
    fun isToggle(id: String): Boolean = id == POWER_SAVER || id == GAMING || id == CODING
    /** "Lock Orbit → also for power actions & screen control" covers these. */
    fun needsAuth(id: String): Boolean = isDestructive(id) || isScreen(id)

    /** Metadata for any id; custom actions take their label from [custom] and use ic_terminal. */
    fun info(id: String, custom: List<CustomAction> = emptyList()): ActionInfo = byId[id] ?: run {
        val cid = id.removePrefix(CUSTOM_PREFIX)
        val label = custom.firstOrNull { it.id == cid }?.label?.takeIf { it.isNotBlank() } ?: cid
        ActionInfo(id, label, R.drawable.ic_terminal)
    }

    /**
     * What a client may offer for [d] right now: online → its advertised actions (built-ins in table order,
     * then custom); offline → only Wake when it has wake info. Accessories/phones get nothing.
     */
    fun forDevice(d: Device): List<ActionInfo> {
        if (!d.online) return if (d.canWake) listOf(byId.getValue(WAKE)) else emptyList()
        val ids = d.actions.toSet() - WAKE - TOUCHPAD + (if (SCREEN in d.actions) setOf(TOUCHPAD) else emptySet())
        val builtIn = all.filter { it.id in ids }
        val custom = d.actions.filter { isCustom(it) }.map { info(it, d.customActions) }
        return builtIn + custom
    }

    fun primary(d: Device): List<ActionInfo> = forDevice(d).filter { it.id in PRIMARY_IDS }
    fun more(d: Device): List<ActionInfo> = forDevice(d).filterNot { it.id in PRIMARY_IDS }

    /** Whether the control widget may send [id] to [d] now. */
    fun canRun(d: Device, id: String): Boolean =
        if (id == WAKE) d.canWake else d.online && id in d.actions

    /** Sleep-timer progressive verb for `Status.pending` ("Shutting down at 01:30"). */
    fun pendingVerb(id: String): String = when (id) {
        SHUTDOWN -> "Shutting down"
        RESTART -> "Restarting"
        SLEEP -> "Sleeping"
        HIBERNATE -> "Hibernating"
        LOGOFF -> "Signing out"
        else -> info(id).label
    }

    /** "Shut down Desk PC?" — confirmation prompt for destructive actions. */
    fun confirmText(id: String, deviceName: String, custom: List<CustomAction> = emptyList()): String =
        "${info(id, custom).label} $deviceName?"
}
