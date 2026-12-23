// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.control

import android.accessibilityservice.AccessibilityService
import android.accessibilityservice.GestureDescription
import android.app.KeyguardManager
import android.content.ClipData
import android.content.ClipDescription
import android.content.BroadcastReceiver
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.graphics.Path
import android.graphics.Point
import android.hardware.display.DisplayManager
import android.media.AudioManager
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.os.PersistableBundle
import android.os.SystemClock
import android.util.Log
import android.view.Display
import android.view.InputDevice
import android.view.KeyCharacterMap
import android.view.KeyEvent
import android.view.ViewConfiguration
import android.view.accessibility.AccessibilityEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.annotation.RequiresApi
import androidx.core.content.ContextCompat
import dev.orbit.app.pointer.PointerOverlay
import dev.orbit.app.share.ClipSync
import dev.orbit.shared.ButtonChange
import dev.orbit.shared.ControlGestures
import dev.orbit.shared.ControlKeys
import dev.orbit.shared.ControlLines
import dev.orbit.shared.ControlRules
import dev.orbit.shared.FieldText
import dev.orbit.shared.MirrorCommands
import dev.orbit.shared.OrbitOff
import dev.orbit.shared.SharedInput

/**
 * "Control from your PC" (CTRL-CONTRACT 4, 6): Orbit's Accessibility service, the only way an app can act on other apps
 * without adb. It does nothing by itself: only the lines of a control stream Orbit opened to a paired PC ([ControlLink])
 * reach it, and nothing at all while Orbit is turned off. It draws the PC's pointer (an accessibility overlay, the same
 * arrow as the adb way's), puts a finger on the screen for clicks, drags and the wheel ([ControlGestures]), does Back,
 * Home and Recents, and types: on Android 13+ through its own input connection (real key events with their meta state),
 * on older ones by editing the focused field's text. It reads nothing from the screen except, when asked to type, paste
 * or copy, the focused editable field and its selection, and logs no key, text or clipboard.
 *
 * Every input runs on its own thread, one at a time, in the order the PC sent it.
 */
class ControlService : AccessibilityService() {
    private val thread = HandlerThread("orbit-control").apply { start() }
    private val h = Handler(thread.looper)
    private var overlay: PointerOverlay? = null

    // the input thread only
    private val gestures = ControlGestures(ControlGestures.Geometry(1, 1, 1f, 8f))
    private var stroke: GestureDescription.StrokeDescription? = null
    private var buttons = 0
    private var pointerShown = false
    private var lockRefused = false
    private var at = ControlGestures.Pt(-1f, -1f)
    private val keys = SharedInput.Keys()
    private val swallowed = HashSet<Int>()
    private var lastErrorAt = 0L
    private val size = Point()
    private var display: Display? = null
    private val kcm: KeyCharacterMap by lazy { KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD) }

    /** The last text copied through Ctrl+C / Ctrl+X ([clipText] when the clipboard itself can't be read). */
    @Volatile private var lastCopied: String? = null

    /** The screen turned off (it locks soon after): the finger lifts, keys go up, the pointer hides. */
    private val screenOff = object : BroadcastReceiver() {
        override fun onReceive(c: Context?, i: Intent?) { h.post { onHide() } }
    }
    private var screenOffRegistered = false

    override fun onServiceConnected() {
        super.onServiceConnected()
        overlay = PointerOverlay(applicationContext, this)
        if (!screenOffRegistered) screenOffRegistered = runCatching {
            ContextCompat.registerReceiver(this, screenOff, IntentFilter(Intent.ACTION_SCREEN_OFF), ContextCompat.RECEIVER_EXPORTED) // protected system broadcast
        }.isSuccess
        val old = synchronized(Companion) { instance.also { instance = this } }
        ControlLog.w("service connected${if (old != null && old !== this) " (replacing an older instance)" else ""}")
        ControlState.connected(this)
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) = Unit // reads nothing from events

    override fun onInterrupt() = Unit

    override fun onUnbind(intent: Intent?): Boolean {
        gone()
        return super.onUnbind(intent)
    }

    override fun onDestroy() {
        gone()
        if (screenOffRegistered) runCatching { unregisterReceiver(screenOff) }
        screenOffRegistered = false
        thread.quitSafely()
        super.onDestroy()
    }

    /**
     * From both onUnbind and onDestroy. Only the current instance clears the state and tells the stream: an older one
     * going away after a newer one connected (a rebind) changes nothing.
     */
    private fun gone() {
        overlay?.hide()
        val wasCurrent = synchronized(Companion) { (instance === this).also { if (it) instance = null } }
        if (!wasCurrent) return
        ControlLog.w("service disconnected")
        ControlState.disconnected(this)
        ControlLink.serviceGone(this)
    }

    // ---- what ControlLink hands over (any thread) ----

    fun pointer(x: Float, y: Float, b: Int, reply: (String) -> Unit) = h.post { onPointer(x, y, b, reply) }
    fun hide() = h.post { onHide() }
    /** The PC changed the pointer's size ([ControlLink.pointerSize]). */
    fun pointerSizeChanged() = h.post { overlay?.size(ControlLink.pointerSize) }
    fun wheel(dx: Float, dy: Float, reply: (String) -> Unit) = h.post { onWheel(dx, dy, reply) }
    fun touch(a: MirrorCommands.TouchAction, x: Float, y: Float, reply: (String) -> Unit) = h.post { onTouch(a, x, y, reply) }
    fun key(code: Int, up: Boolean, reply: (String) -> Unit) = h.post { onKey(code, up, reply) }
    fun text(s: String, reply: (String) -> Unit) = h.post { onText(s, reply) }
    fun namedKey(name: String, reply: (String) -> Unit) = h.post {
        if (ControlRules.refusedWhenLocked(ControlLines.NamedKey(name)) && refusedLocked(reply)) return@post
        namedKeyNow(name)?.let { reply(ControlLines.error(it)) }
    }
    /** A line [ControlLink] refused because the phone is securely locked: let go of everything, tell the PC once. */
    fun refuseLocked(reply: (String) -> Unit) = h.post { refusedLocked(reply) }
    /** Everything let go: the finger lifts, keys go up, the pointer hides (the stream ended, Stop, Orbit off). */
    fun releaseAll() = h.post { onHide() }

    // ---- the mouse ----

    /**
     * Every line that acts on the screen asks this first: while the phone is securely locked nothing does, whatever
     * came before. The first such line lets go of the finger and keys and hides the pointer; the PC hears it once
     * until the phone is unlocked.
     */
    private fun refusedLocked(reply: (String) -> Unit): Boolean {
        if (!lockedSecurely()) { lockRefused = false; return false }
        if (!lockRefused) {
            onHide()
            lockRefused = true
            reply(ControlLines.busy(ControlRules.LOCKED))
        }
        return true
    }

    private fun onPointer(x: Float, y: Float, b: Int, reply: (String) -> Unit) {
        if (OrbitOff.off) return
        if (refusedLocked(reply)) return
        pointerShown = true // the mouse is on the phone
        val g = geometry()
        val p = ControlGestures.Pt(MirrorCommands.scale(x, g.w), MirrorCommands.scale(y, g.h))
        at = p
        overlay?.size(ControlLink.pointerSize)
        overlay?.move(x, y)
        val ch = ButtonChange.of(buttons, b)
        buttons = b
        if (ch.back) performGlobalAction(GLOBAL_ACTION_BACK)
        if (ch.home) performGlobalAction(GLOBAL_ACTION_HOME)
        val now = SystemClock.uptimeMillis()
        when {
            ch.leftDown -> dispatch(gestures.press(p, now))
            ch.leftUp -> dispatch(gestures.release(p, now))
            else -> dispatch(gestures.move(p, now))
        }
    }

    private fun onHide() {
        pointerShown = false
        lockRefused = false
        buttons = 0
        overlay?.hide()
        dispatch(gestures.releaseAll(SystemClock.uptimeMillis()))
        val ups = keys.releaseAll()
        if (Build.VERSION.SDK_INT >= 33) ups.filter { it.code !in swallowed }.forEach { sendKey(it) }
        swallowed.clear()
    }

    private fun onWheel(dx: Float, dy: Float, reply: (String) -> Unit) {
        if (OrbitOff.off || refusedLocked(reply)) return
        val g = geometry()
        // the viewer's wheel has no pointer of its own: where its finger was last, else the middle of the screen
        val p = if (at.x < 0) ControlGestures.Pt(g.w / 2f, g.h / 2f) else at
        dispatch(gestures.wheel(p, dx, dy, SystemClock.uptimeMillis()))
    }

    private fun onTouch(a: MirrorCommands.TouchAction, x: Float, y: Float, reply: (String) -> Unit) {
        if (OrbitOff.off || refusedLocked(reply)) return
        val g = geometry()
        val p = ControlGestures.Pt(MirrorCommands.scale(x, g.w), MirrorCommands.scale(y, g.h))
        at = p
        val now = SystemClock.uptimeMillis()
        dispatch(when (a) {
            MirrorCommands.TouchAction.DOWN -> gestures.press(p, now)
            MirrorCommands.TouchAction.MOVE -> gestures.move(p, now)
            MirrorCommands.TouchAction.UP -> gestures.release(p, now)
        })
    }

    private val result = object : GestureResultCallback() {
        override fun onCompleted(gestureDescription: GestureDescription?) = dispatch(gestures.done(SystemClock.uptimeMillis()))
        override fun onCancelled(gestureDescription: GestureDescription?) {
            stroke = null
            dispatch(gestures.cancelled(SystemClock.uptimeMillis()))
        }
    }

    /** One segment of the finger as one gesture; Android calls back on this thread when it ends. */
    private fun dispatch(seg: ControlGestures.Segment?) {
        if (seg == null) return
        val path = Path()
        seg.points.forEachIndexed { i, p -> if (i == 0) path.moveTo(p.x, p.y) else path.lineTo(p.x, p.y) }
        val prev = stroke
        val sd = try {
            when {
                seg.start -> GestureDescription.StrokeDescription(path, 0, seg.durationMs, seg.willContinue)
                prev != null -> prev.continueStroke(path, 0, seg.durationMs, seg.willContinue)
                else -> null // nothing to continue (cancelled meanwhile): the finger is up already
            }
        } catch (t: Throwable) {
            Log.w(TAG, "gesture not built: ${t.javaClass.simpleName}")
            null
        }
        if (sd == null) {
            stroke = null
            h.post { dispatch(gestures.cancelled(SystemClock.uptimeMillis())) }
            return
        }
        stroke = if (seg.willContinue) sd else null
        val ok = runCatching { dispatchGesture(GestureDescription.Builder().addStroke(sd).build(), result, h) }.getOrDefault(false)
        if (!ok) {
            stroke = null
            h.post { dispatch(gestures.cancelled(SystemClock.uptimeMillis())) }
        }
    }

    /** The screen as it is turned now, and the finger's distances on it. */
    private fun geometry(): ControlGestures.Geometry {
        val d = display ?: getSystemService(DisplayManager::class.java)?.getDisplay(Display.DEFAULT_DISPLAY)?.also { display = it }
        @Suppress("DEPRECATION") d?.getRealSize(size)
        val g = ControlGestures.Geometry(size.x.coerceAtLeast(1), size.y.coerceAtLeast(1), resources.displayMetrics.density,
            ViewConfiguration.get(this).scaledTouchSlop.toFloat())
        gestures.geometry(g)
        return g
    }

    fun lockedSecurely(): Boolean {
        val km = getSystemService(KeyguardManager::class.java) ?: return false
        return km.isKeyguardLocked && km.isDeviceSecure
    }

    // ---- keys and text ----

    private val full: Boolean get() = Build.VERSION.SDK_INT >= 33

    private fun onKey(code: Int, up: Boolean, reply: (String) -> Unit) {
        if (OrbitOff.off || refusedLocked(reply)) return
        val now = SystemClock.uptimeMillis()
        if (up) {
            val step = keys.up(code) ?: return
            if (swallowed.remove(code)) return
            if (full) sendKey(step)
            return
        }
        val step = keys.down(code, now)
        if (step.repeat == 0) {
            ControlKeys.shortcut(code, step.meta)?.let { sc ->
                when (sc) {
                    ControlKeys.Shortcut.BACK -> performGlobalAction(GLOBAL_ACTION_BACK)
                    ControlKeys.Shortcut.RECENTS -> performGlobalAction(GLOBAL_ACTION_RECENTS)
                    ControlKeys.Shortcut.COPY, ControlKeys.Shortcut.CUT -> copy(sc == ControlKeys.Shortcut.CUT, reply)
                    ControlKeys.Shortcut.PASTE -> if (!full || noConnection()) focusedField()?.performAction(AccessibilityNodeInfo.ACTION_PASTE)
                    ControlKeys.Shortcut.SELECT_ALL -> if (!full || noConnection()) focusedField()?.let { n -> field(n)?.let { select(n, it.all()) } }
                }
                // the text way does them itself; the key way lets the app do copy, cut, paste and select all
                if (ControlKeys.swallowed(sc) || !full || noConnection()) { swallowed += code; return }
            }
        } else if (code in swallowed) return
        if (full && !noConnection()) sendKey(step) else textKey(code, step.meta, reply)
    }

    private fun noConnection(): Boolean = !full || connection() == null

    @RequiresApi(33)
    private fun connectionApi33() = inputMethod?.currentInputConnection

    private fun connection() = if (Build.VERSION.SDK_INT >= 33) connectionApi33() else null

    /** A real key event into the focused field (Android 13+), with the meta state the PC's held keys make. */
    private fun sendKey(step: SharedInput.KeyStep) {
        if (Build.VERSION.SDK_INT < 33) return
        val ic = connection() ?: return
        val e = KeyEvent(step.downTime, SystemClock.uptimeMillis(), if (step.down) KeyEvent.ACTION_DOWN else KeyEvent.ACTION_UP,
            step.code, step.repeat, step.meta, KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD)
        runCatching { ic.sendKeyEvent(e) }
    }

    /** The text way: a printable key becomes text in the focused field; Backspace, Delete, arrows, Home / End, Enter edit it. */
    private fun textKey(code: Int, meta: Int, reply: (String) -> Unit) {
        if (ControlKeys.isModifier(code)) return
        val edit = ControlKeys.edit(code)
        if (edit == null && ControlKeys.commandHeld(meta)) return // a shortcut the text way can't do
        val node = focusedField() ?: return noField(reply)
        if (edit == null) {
            val ch = kcm.get(code, meta)
            if (ch == 0 || ch and KeyCharacterMap.COMBINING_ACCENT != 0) return
            return insert(node, String(Character.toChars(ch)), reply)
        }
        if (node.isPassword && edit != ControlKeys.Edit.ENTER) return password(reply)
        val f = field(node) ?: return
        val shift = meta and KeyEvent.META_SHIFT_ON != 0
        val ctrl = meta and KeyEvent.META_CTRL_ON != 0
        when (edit) {
            ControlKeys.Edit.BACKSPACE -> setField(node, f.backspace())
            ControlKeys.Edit.DELETE -> setField(node, f.delete())
            ControlKeys.Edit.LEFT -> select(node, f.left(shift))
            ControlKeys.Edit.RIGHT -> select(node, f.right(shift))
            ControlKeys.Edit.HOME -> select(node, f.home(shift, whole = ctrl))
            ControlKeys.Edit.END -> select(node, f.end(shift, whole = ctrl))
            ControlKeys.Edit.UP, ControlKeys.Edit.DOWN -> node.performAction(
                if (edit == ControlKeys.Edit.UP) AccessibilityNodeInfo.ACTION_PREVIOUS_AT_MOVEMENT_GRANULARITY else AccessibilityNodeInfo.ACTION_NEXT_AT_MOVEMENT_GRANULARITY,
                Bundle().apply {
                    putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_MOVEMENT_GRANULARITY_INT, AccessibilityNodeInfo.MOVEMENT_GRANULARITY_LINE)
                    putBoolean(AccessibilityNodeInfo.ACTION_ARGUMENT_EXTEND_SELECTION_BOOLEAN, shift)
                })
            ControlKeys.Edit.ENTER -> when {
                node.isMultiLine -> setField(node, f.insert("\n"))
                Build.VERSION.SDK_INT >= 30 -> node.performAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_IME_ENTER.id)
                else -> Unit
            }
            ControlKeys.Edit.TAB -> if (node.isMultiLine) setField(node, f.insert("\t"))
        }
    }

    private fun onText(s: String, reply: (String) -> Unit) {
        if (OrbitOff.off || s.isEmpty() || refusedLocked(reply)) return
        if (Build.VERSION.SDK_INT >= 33) {
            val ic = connection()
            if (ic != null) { runCatching { ic.commitText(s, 1, null) }; return }
        }
        val node = focusedField() ?: return noField(reply)
        insert(node, s, reply)
    }

    private fun insert(node: AccessibilityNodeInfo, s: String, reply: (String) -> Unit) {
        if (node.isPassword) return password(reply)
        val f = field(node) ?: return
        setField(node, f.insert(s))
    }

    /** Ctrl+C / Ctrl+X: the focused field's selection goes to the PC (and, the text way, to the phone's clipboard). */
    private fun copy(cut: Boolean, reply: (String) -> Unit) {
        val node = focusedField() ?: return
        val sel = if (node.isPassword) null else field(node)?.selected
        if (sel != null) {
            lastCopied = sel
            reply(ControlLines.clip(sel))
        }
        if (!full || noConnection()) node.performAction(if (cut) AccessibilityNodeInfo.ACTION_CUT else AccessibilityNodeInfo.ACTION_COPY)
    }

    /** The focused editable field (the only thing this service ever reads from the screen), or null. */
    private fun focusedField(): AccessibilityNodeInfo? =
        runCatching { findFocus(AccessibilityNodeInfo.FOCUS_INPUT) }.getOrNull()?.takeIf { it.isEditable }

    private fun field(node: AccessibilityNodeInfo): FieldText? {
        val text = if (node.isShowingHintText) "" else node.text?.toString() ?: ""
        return FieldText.of(text, node.textSelectionStart, node.textSelectionEnd)
    }

    private fun setField(node: AccessibilityNodeInfo, f: FieldText) {
        node.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT,
            Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, f.text) })
        select(node, f)
    }

    private fun select(node: AccessibilityNodeInfo, f: FieldText) {
        node.performAction(AccessibilityNodeInfo.ACTION_SET_SELECTION, Bundle().apply {
            putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_START_INT, f.start)
            putInt(AccessibilityNodeInfo.ACTION_ARGUMENT_SELECTION_END_INT, f.end)
        })
    }

    private fun noField(reply: (String) -> Unit) = errorOnce(reply, "Nothing to type into on the phone: click a text field first.")

    private fun password(reply: (String) -> Unit) =
        errorOnce(reply, "On Android 12 and older, Orbithread can't type into a password field. Type it on the phone.")

    /** At most one such error every 3 s, so a held key doesn't flood the PC. */
    private fun errorOnce(reply: (String) -> Unit, why: String) {
        val now = SystemClock.uptimeMillis()
        if (now - lastErrorAt < 3000) return
        lastErrorAt = now
        reply(ControlLines.error(why))
    }

    // ---- named keys and the clipboard ----

    /** A PROTOCOL 24 key name as the phone's own action; the reason when it can't. */
    private fun namedKeyNow(name: String): String? {
        if (OrbitOff.off) return null
        val ok = when (name) {
            "back" -> performGlobalAction(GLOBAL_ACTION_BACK)
            "home" -> performGlobalAction(GLOBAL_ACTION_HOME)
            "recents" -> performGlobalAction(GLOBAL_ACTION_RECENTS)
            "notifications" -> performGlobalAction(GLOBAL_ACTION_NOTIFICATIONS)
            "power" -> if (Build.VERSION.SDK_INT >= 28) performGlobalAction(GLOBAL_ACTION_LOCK_SCREEN)
                else return "Locking the screen this way needs Android 9 or newer"
            "volume_up", "volume_down" -> runCatching {
                getSystemService(AudioManager::class.java)?.adjustStreamVolume(AudioManager.STREAM_MUSIC,
                    if (name == "volume_up") AudioManager.ADJUST_RAISE else AudioManager.ADJUST_LOWER, AudioManager.FLAG_SHOW_UI)
            }.isSuccess
            else -> return "The phone can't press $name this way"
        }
        return if (ok) null else "The phone didn't do $name"
    }

    /** `clipget`: the clipboard when Android lets Orbit read it (rarely in the background), else the last copied text. */
    fun clipText(): String? {
        val cm = getSystemService(ClipboardManager::class.java)
        val now = runCatching { cm?.primaryClip?.takeIf { it.itemCount > 0 }?.getItemAt(0)?.text?.toString() }.getOrNull()
        return now ?: lastCopied
    }

    companion object {
        private const val TAG = "OrbitControl"

        /** The connected service, or null while "Control from your PC" is off. */
        @Volatile var instance: ControlService? = null
            private set

        /** `clip`: puts [text] on the phone's clipboard (an app may write it in the background). */
        fun setClip(ctx: android.content.Context, text: String): Boolean {
            val cm = ctx.getSystemService(ClipboardManager::class.java) ?: return false
            ClipSync.remember(text) // not echoed back to the PCs
            ClipSync.markOwnWrite()
            val clip = ClipData.newPlainText("Orbithread", text)
            if (Build.VERSION.SDK_INT >= 34) runCatching {
                clip.description.extras = PersistableBundle().apply { putBoolean(ClipDescription.EXTRA_IS_REMOTE_DEVICE, true) }
            }
            return runCatching { cm.setPrimaryClip(clip) }.isSuccess
        }
    }
}
