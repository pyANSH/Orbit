// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.mirror

import android.annotation.SuppressLint
import android.content.ClipData
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.graphics.Bitmap
import android.graphics.Canvas
import android.net.Uri
import android.os.Build
import android.os.IBinder
import android.os.Looper
import android.os.PersistableBundle
import android.os.SystemClock
import android.util.Base64
import android.view.InputDevice
import android.view.InputEvent
import android.view.KeyCharacterMap
import android.view.KeyEvent
import android.view.MotionEvent
import dev.orbit.shared.MirrorCommands
import dev.orbit.shared.SharedInput
import java.io.BufferedReader
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileDescriptor
import java.io.FileOutputStream
import java.io.InputStreamReader
import java.io.PrintStream
import java.lang.reflect.InvocationTargetException
import java.lang.reflect.Method
import java.util.concurrent.TimeUnit

/**
 * The phone side of PROTOCOL 24: started by the PC's adb as the shell user with
 * `CLASSPATH=<this apk> app_process / dev.orbit.app.mirror.Injector [display=N]`. Reads one command per line on stdin,
 * injects touches, wheel scrolls, keys and text through the platform's InputManager and reports the display size on
 * stdout. With `display=N` it works on an app window's display ([AppWindow]) instead of the phone's screen: its events
 * carry that display's id, apps start there, and it exits when that display goes.
 *
 * Shared mouse and keyboard (`caps`, `pointer`, `keydown` / `keyup`, `clip get` / `clip set`): a PC's mouse as mouse
 * events, its keys as real key events, and the phone's clipboard read and written as the shell user. Whatever is still
 * held (buttons, keys, the hover) is let go when stdin closes or the process exits normally.
 *
 * Runs outside any app: no Context, no Application, no Looper. Uses only the Android framework (hidden APIs through
 * reflection, which app_process processes may call) and the Kotlin stdlib; never touch AndroidX or app code from here.
 * Kept by R8 (proguard-rules.pro).
 */
@SuppressLint("PrivateApi", "DiscouragedPrivateApi", "BlockedPrivateApi", "SoonBlockedPrivateApi")
object Injector {
    private const val INJECT_MODE_ASYNC = 0 // InputManager.INJECT_INPUT_EVENT_MODE_ASYNC
    private const val DISPLAY = 0 // Display.DEFAULT_DISPLAY
    private const val POLL_MS = 500L

    /** The display input goes to: the phone's screen, or an app window's (`display=N`). */
    @Volatile private var display = DISPLAY

    private val out = PrintStream(FileOutputStream(FileDescriptor.out), false, "UTF-8")

    private fun emit(line: String) = synchronized(out) {
        out.print(line)
        out.print('\n')
        out.flush()
    }

    @JvmStatic
    fun main(args: Array<String>) {
        display = MirrorCommands.displayArg(args) ?: run {
            emit(MirrorCommands.error("usage: Injector [display=N]"))
            System.exit(2)
            return
        }
        val code = try {
            run()
            0
        } catch (t: Throwable) {
            emit(MirrorCommands.error("injector stopped: " + describe(t)))
            1
        }
        System.exit(code)
    }

    private fun run() {
        emit(MirrorCommands.READY)

        val display = try { DisplaySource.open() } catch (t: Throwable) {
            emit(MirrorCommands.error("display size unavailable: " + describe(t))); null
        }
        val screen = Screen(display)
        if (display != null && screen.refresh() == null) emit(MirrorCommands.error("display size unavailable"))
        if (display != null) Thread({
            var missing = 0
            while (true) {
                try { Thread.sleep(POLL_MS) } catch (_: InterruptedException) { return@Thread }
                try { screen.refresh() } catch (_: Throwable) { /* keep the last size; try again */ }
                // an app window's display went (its capture ended): nothing is left to send input to
                missing = if (Injector.display != DISPLAY && !display.exists()) missing + 1 else 0
                if (missing >= 2) {
                    emit(MirrorCommands.error("the app window closed"))
                    System.exit(0)
                }
            }
        }, "orbit-size").apply { isDaemon = true }.start()

        var inputError: String? = null
        val input = try { InputSink.open() } catch (t: Throwable) {
            inputError = "input injection unavailable: " + describe(t)
            emit(MirrorCommands.error(inputError)); null
        }
        val session = Session(screen, input, inputError)
        // killed politely (System.exit elsewhere, the VM shutting down): nothing stays pressed on the phone
        runCatching { Runtime.getRuntime().addShutdownHook(Thread({ session.releaseAll() }, "orbit-release")) }

        val maxKeyCode = runCatching { KeyEvent.getMaxKeyCode() }.getOrDefault(MirrorCommands.KEY_CODE_CEILING)
        val reader = BufferedReader(InputStreamReader(System.`in`, Charsets.UTF_8))
        while (true) {
            val line = reader.readLine() ?: break // stdin closed: the PC ended the session
            try {
                session.handle(MirrorCommands.parse(line, maxKeyCode))
            } catch (t: Throwable) {
                emit(MirrorCommands.error(describe(t)))
            }
        }
        session.releaseAll()
    }

    /** One command at a time, on the stdin thread. */
    private class Session(private val screen: Screen, private val input: InputSink?, private val inputError: String?) {
        private val finger = arrayOf(MotionEvent.PointerProperties().apply { id = 0; toolType = MotionEvent.TOOL_TYPE_FINGER })
        private val mouse = arrayOf(MotionEvent.PointerProperties().apply { id = 0; toolType = MotionEvent.TOOL_TYPE_MOUSE })
        private val coords = arrayOf(MotionEvent.PointerCoords())
        private var downTime = 0L
        private var down = false
        private var lastX = 0f
        private var lastY = 0f
        private val keyMap: KeyCharacterMap? by lazy { runCatching { KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD) }.getOrNull() }

        // shared mouse and keyboard: what the phone was told is held
        private val sharedMouse = SharedInput.Mouse()
        private val sharedKeys = SharedInput.Keys()
        private var mouseDownTime = 0L
        private val lock = Any()

        fun handle(c: MirrorCommands.Command) = synchronized(lock) { handleLocked(c) }

        private fun handleLocked(c: MirrorCommands.Command) {
            when (c) {
                MirrorCommands.Blank -> Unit
                MirrorCommands.Ping -> emit(MirrorCommands.PONG)
                MirrorCommands.Size -> {
                    val s = screen.current ?: screen.refresh(force = true)
                    if (s == null) emit(MirrorCommands.error("display size unavailable")) else emit(MirrorCommands.size(s.w, s.h, s.rotation))
                }
                is MirrorCommands.Bad -> emit(MirrorCommands.error(c.message))
                is MirrorCommands.Touch -> withInput { touch(it, c) }
                is MirrorCommands.Scroll -> withInput { scroll(it, c) }
                is MirrorCommands.Key -> withInput { key(it, c.code) }
                is MirrorCommands.Text -> withInput { text(it, c.text) }
                MirrorCommands.Rotate -> if (display == DISPLAY) rotate() else emit(MirrorCommands.error("an app window turns with its app"))
                MirrorCommands.Apps -> Phone.apps(::emit)
                is MirrorCommands.Launch -> emit(Phone.launch(c.pkg, display))
                is MirrorCommands.Icon -> emit(MirrorCommands.icon(c.pkg, Phone.icon(c.pkg)))
                is MirrorCommands.Exists -> emit(MirrorCommands.exists(c.path, runCatching { File(c.path).exists() }.getOrDefault(true)))
                is MirrorCommands.Scan -> { Phone.scan(c.path); emit(MirrorCommands.scanned(c.path)) }
                is MirrorCommands.Capture -> CaptureLink.send(c.line)
                MirrorCommands.Caps -> emit(MirrorCommands.CAPS)
                is MirrorCommands.Pointer -> withInput { pointer(it, c) }
                is MirrorCommands.KeyChange -> withInput { keyChange(it, c) }
                MirrorCommands.ClipGet -> emit(PhoneClipboard.get())
                is MirrorCommands.ClipSet -> emit(PhoneClipboard.set(c.text))
            }
        }

        /** Lets go of every button, key and hover still held. Safe to call twice and from another thread. */
        fun releaseAll() = synchronized(lock) {
            val i = input ?: return@synchronized
            runCatching { mouse(i, sharedMouse.release()) }
            for (k in sharedKeys.releaseAll()) runCatching { i.inject(keyEvent(k, SystemClock.uptimeMillis())) }
        }

        /** `pointer X Y B`: hover, press, drag or release, worked out from the last line ([SharedInput.Mouse]). */
        private fun pointer(input: InputSink, c: MirrorCommands.Pointer) {
            // a press reads the size afresh (the phone may have just turned); moves use the size polled every 500 ms
            val pressing = c.buttons != 0 && sharedMouse.buttons == 0
            val size = (if (pressing) screen.refresh() else null) ?: screen.current ?: screen.refresh()
                ?: return emit(MirrorCommands.error("display size unavailable"))
            val steps = sharedMouse.next(MirrorCommands.scale(c.x, size.w), MirrorCommands.scale(c.y, size.h), c.buttons)
            mouse(input, steps)
        }

        /**
         * Mouse events as a mouse plugged into the phone makes them: SOURCE_MOUSE, TOOL_TYPE_MOUSE, the buttons held as
         * the button state, the button that changed as the action button of BUTTON_PRESS / BUTTON_RELEASE (what
         * right-click menus and Chrome look at), and the modifier keys held as the meta state (Shift+click, Ctrl+click).
         */
        private fun mouse(input: InputSink, steps: List<SharedInput.Step>) {
            var reported = false
            for (s in steps) {
                val now = SystemClock.uptimeMillis()
                if (s.kind == SharedInput.Kind.DOWN) mouseDownTime = now
                val gesture = s.touching || s.kind == SharedInput.Kind.UP
                coords[0].clear()
                coords[0].x = s.x
                coords[0].y = s.y
                coords[0].pressure = if (s.touching) 1f else 0f
                val e = MotionEvent.obtain(
                    if (gesture) mouseDownTime else now, now, s.kind.action, 1, mouse, coords,
                    sharedKeys.meta, s.buttonState, 1f, 1f, 0, 0, InputDevice.SOURCE_MOUSE, 0,
                )
                val why: String? = try {
                    if (s.actionButton != 0) setActionButton(e, s.actionButton)
                    if (input.inject(e)) null else ""
                } catch (t: Throwable) {
                    ": " + describe(if (t is InvocationTargetException) t.targetException ?: t else t)
                } finally { e.recycle() }
                if (why != null && !reported) { // one line per `pointer`, the first failure's
                    reported = true
                    emit(MirrorCommands.error("mouse ${s.kind.name.lowercase().replace('_', ' ')} was not injected$why"))
                }
            }
        }

        /** `keydown N` / `keyup N`: a real down or up, with the meta state of the modifiers held and a repeat count. */
        private fun keyChange(input: InputSink, c: MirrorCommands.KeyChange) {
            val now = SystemClock.uptimeMillis()
            val step = if (c.down) sharedKeys.down(c.code, now) else sharedKeys.up(c.code) ?: return
            if (!input.inject(keyEvent(step, now))) emit(MirrorCommands.error("key ${c.code} was not injected"))
        }

        private fun keyEvent(k: SharedInput.KeyStep, now: Long) = KeyEvent(
            k.downTime, now, if (k.down) KeyEvent.ACTION_DOWN else KeyEvent.ACTION_UP, k.code, k.repeat, k.meta,
            KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD,
        )

        private inline fun withInput(block: (InputSink) -> Unit) {
            val i = input ?: return emit(MirrorCommands.error(inputError ?: "input injection unavailable"))
            block(i)
        }

        private fun touch(input: InputSink, c: MirrorCommands.Touch) {
            val now = SystemClock.uptimeMillis()
            val size = (if (c.action == MirrorCommands.TouchAction.DOWN) screen.refresh() else null) ?: screen.current
                ?: return emit(MirrorCommands.error("display size unavailable"))
            val x = MirrorCommands.scale(c.x, size.w)
            val y = MirrorCommands.scale(c.y, size.h)
            val action = when (c.action) {
                MirrorCommands.TouchAction.DOWN -> {
                    if (down) send(input, finger, downTime, now, MotionEvent.ACTION_UP, lastX, lastY, 0f, InputDevice.SOURCE_TOUCHSCREEN)
                    downTime = now
                    down = true
                    MotionEvent.ACTION_DOWN
                }
                MirrorCommands.TouchAction.MOVE -> if (down) MotionEvent.ACTION_MOVE else return
                MirrorCommands.TouchAction.UP -> if (down) MotionEvent.ACTION_UP else return
            }
            if (action == MotionEvent.ACTION_UP) down = false
            lastX = x
            lastY = y
            val pressure = if (action == MotionEvent.ACTION_UP) 0f else 1f
            if (!send(input, finger, downTime, now, action, x, y, pressure, InputDevice.SOURCE_TOUCHSCREEN)) {
                if (action == MotionEvent.ACTION_DOWN) down = false
                emit(MirrorCommands.error("touch was not injected"))
            }
        }

        private fun scroll(input: InputSink, c: MirrorCommands.Scroll) {
            val size = screen.current ?: screen.refresh() ?: return emit(MirrorCommands.error("display size unavailable"))
            val now = SystemClock.uptimeMillis()
            coords[0].clear()
            coords[0].x = MirrorCommands.scale(c.x, size.w)
            coords[0].y = MirrorCommands.scale(c.y, size.h)
            coords[0].setAxisValue(MotionEvent.AXIS_VSCROLL, c.dy)
            coords[0].setAxisValue(MotionEvent.AXIS_HSCROLL, c.dx)
            // during a shared-mouse drag the wheel carries the buttons held, and Ctrl+wheel its Ctrl, as a real mouse's
            val e = MotionEvent.obtain(now, now, MotionEvent.ACTION_SCROLL, 1, mouse, coords, sharedKeys.meta, sharedMouse.buttons, 1f, 1f, 0, 0, InputDevice.SOURCE_MOUSE, 0)
            val ok = try { input.inject(e) } finally { e.recycle() }
            if (!ok) emit(MirrorCommands.error("scroll was not injected"))
        }

        private fun send(
            input: InputSink, props: Array<MotionEvent.PointerProperties>, downTime: Long, now: Long,
            action: Int, x: Float, y: Float, pressure: Float, source: Int,
        ): Boolean {
            coords[0].clear()
            coords[0].x = x
            coords[0].y = y
            coords[0].pressure = pressure
            coords[0].size = if (pressure > 0f) 1f else 0f
            val e = MotionEvent.obtain(downTime, now, action, 1, props, coords, 0, 0, 1f, 1f, 0, 0, source, 0)
            return try { input.inject(e) } finally { e.recycle() }
        }

        private fun key(input: InputSink, code: Int) {
            val now = SystemClock.uptimeMillis()
            val down = KeyEvent(now, now, KeyEvent.ACTION_DOWN, code, 0, 0, KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD)
            val up = KeyEvent(now, now, KeyEvent.ACTION_UP, code, 0, 0, KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD)
            if (!input.inject(down) or !input.inject(up)) emit(MirrorCommands.error("key was not injected"))
        }

        private fun text(input: InputSink, text: String) {
            val map = keyMap ?: return emit(MirrorCommands.error("cannot type: no virtual keyboard map"))
            val skipped = ArrayList<String>()
            var failed = false
            for (cp in MirrorCommands.codePoints(text)) {
                val events = runCatching { map.getEvents(cp.toCharArray()) }.getOrNull()
                if (events.isNullOrEmpty()) { skipped += cp; continue }
                for (e in events) if (!input.inject(e)) failed = true
            }
            MirrorCommands.cannotType(skipped)?.let(::emit)
            if (failed) emit(MirrorCommands.error("text was not fully injected"))
        }

        /** Portrait ↔ landscape, as a user rotation; auto-rotate is left as it was. */
        private fun rotate() {
            val wm = try { WindowService.open() } catch (t: Throwable) {
                return emit(MirrorCommands.error("rotate unsupported: " + describe(t)))
            }
            val rotation = (screen.refresh() ?: screen.current)?.rotation ?: 0
            val target = (rotation and 1) xor 1 // 0/2 → 1 (landscape), 1/3 → 0 (portrait)
            try {
                val auto = wm.isFrozen()?.not() ?: false
                wm.freeze(target)
                if (auto) wm.thaw()
            } catch (t: Throwable) {
                emit(MirrorCommands.error("rotate unsupported: " + describe(t)))
            }
        }
    }

    /** MotionEvent.setActionButton (hidden, Android 6+), looked up once; null when this Android has none. */
    private val actionButtonSetter: Method? by lazy {
        runCatching { MotionEvent::class.java.getMethod("setActionButton", Int::class.javaPrimitiveType) }.getOrNull()
    }

    /**
     * Sets the action button of a BUTTON_PRESS / BUTTON_RELEASE. Without it (an Android that lacks the method) the
     * press still goes, and a right click still opens menus through the button state of its down.
     */
    private fun setActionButton(e: MotionEvent, button: Int) {
        actionButtonSetter?.invoke(e, button)
    }

    /**
     * The phone's clipboard for `clip get` / `clip set`, through the platform's IClipboard as the shell user (which
     * Android lets read the clipboard in the background, unlike an app). The method's shape changed over the versions:
     * `(pkg)` up to 9, `(pkg, userId)` on 10, `(pkg, attributionTag, userId)` on 11–13, `(pkg, attributionTag, userId,
     * deviceId)` on 14+ (setPrimaryClip the same with the ClipData first); some makers add their own. Every method of
     * that name is tried with its parameters filled by type until one answers, and that one is kept.
     */
    internal object PhoneClipboard {
        private const val SHELL = "com.android.shell"
        private const val DEVICE_ID_DEFAULT = 0 // Context.DEVICE_ID_DEFAULT
        private const val EXTRA_IS_REMOTE_DEVICE = "android.content.extra.IS_REMOTE_DEVICE" // ClipDescription, 13+

        private var service: Any? = null
        private var getter: Method? = null
        private var setter: Method? = null

        private val userId: Int by lazy {
            runCatching { Class.forName("android.app.ActivityManager").getMethod("getCurrentUser").invoke(null) as Int }.getOrDefault(0)
        }

        fun get(): String = try {
            MirrorCommands.clipReply(text(call("getPrimaryClip", null, getter) { getter = it } as? ClipData))
        } catch (t: Throwable) {
            MirrorCommands.error("cannot read the phone's clipboard: " + describe(t))
        }

        fun set(text: String): String = try {
            val clip = ClipData.newPlainText("Orbithread", text)
            // Android 13+: the clipboard preview says it came from another device
            if (Build.VERSION.SDK_INT >= 33) runCatching { clip.description.extras = PersistableBundle().apply { putBoolean(EXTRA_IS_REMOTE_DEVICE, true) } }
            call("setPrimaryClip", clip, setter) { setter = it }
            MirrorCommands.CLIP_OK
        } catch (t: Throwable) {
            MirrorCommands.error("cannot set the phone's clipboard: " + describe(t))
        }

        /** The clip's text; null when there's none or it isn't text (an image, a link to a file). */
        private fun text(clip: ClipData?): String? {
            if (clip == null || clip.itemCount == 0) return null
            return clip.getItemAt(0)?.text?.toString()
        }

        private fun iface(): Any = service ?: serviceInterface("clipboard", "android.content.IClipboard").also { service = it }

        /** [name] with the remembered method, else each candidate until one works (and is remembered by [keep]). */
        private fun call(name: String, clip: ClipData?, known: Method?, keep: (Method) -> Unit): Any? {
            val target = iface()
            if (known != null) return invoke(known, target, *args(known, clip))
            val candidates = target.javaClass.methods.filter { it.name == name }.sortedByDescending { it.parameterTypes.size }
            if (candidates.isEmpty()) throw NoSuchMethodException("IClipboard.$name")
            var last: Throwable? = null
            for (m in candidates) {
                val a = try { args(m, clip) } catch (t: IllegalArgumentException) { last = t; continue }
                try {
                    return invoke(m, target, *a).also { keep(m) }
                } catch (t: SecurityException) { last = t
                } catch (t: IllegalArgumentException) { last = t }
            }
            throw last ?: NoSuchMethodException("IClipboard.$name")
        }

        /** Parameters by type: the ClipData, then the shell's package, null attribution tag, user id, default device. */
        private fun args(m: Method, clip: ClipData?): Array<Any?> {
            var strings = 0
            var ints = 0
            return m.parameterTypes.map { t ->
                when (t) {
                    ClipData::class.java -> clip ?: throw IllegalArgumentException("no clip")
                    String::class.java -> if (strings++ == 0) SHELL else null
                    Int::class.javaPrimitiveType -> if (ints++ == 0) userId else DEVICE_ID_DEFAULT
                    else -> throw IllegalArgumentException("unexpected parameter ${t.simpleName} in ${m.name}")
                }
            }.toTypedArray()
        }
    }

    /**
     * The PC's `capture …` lines, passed on to Orbit's screen capture over its control socket (one connection, made
     * again when it broke). Silent: the capture's own info packets tell the PC whether it is steered.
     */
    private object CaptureLink {
        private var out: java.io.OutputStream? = null
        private var sock: android.net.LocalSocket? = null

        fun send(line: String) {
            repeat(2) {
                val o = out ?: try {
                    android.net.LocalSocket().also {
                        it.connect(android.net.LocalSocketAddress(if (display == DISPLAY) CapturePlan.CONTROL else CapturePlan.control(display)))
                        sock = it
                    }.outputStream.also { out = it }
                } catch (_: Throwable) { return }
                try {
                    o.write((line + "\n").toByteArray())
                    o.flush()
                    return
                } catch (_: Throwable) {
                    runCatching { sock?.close() }
                    out = null; sock = null
                }
            }
        }
    }

    /** The current logical size of the default display; prints `size` whenever it changes and `screen on|off` too. */
    private class Screen(private val source: DisplaySource?) {
        data class Size(val w: Int, val h: Int, val rotation: Int, val on: Boolean? = null)

        @Volatile var current: Size? = null
            private set

        @Synchronized
        fun refresh(force: Boolean = false): Size? {
            val s = source?.read() ?: return current
            val old = current
            if (old == null || s.w != old.w || s.h != old.h || s.rotation != old.rotation || force) emit(MirrorCommands.size(s.w, s.h, s.rotation))
            if (s.on != null && (s.on != old?.on || force)) emit(MirrorCommands.screen(s.on))
            current = s
            return s
        }
    }

    /** `DisplayInfo` of the default display: DisplayManagerGlobal, else the "display" binder directly. */
    private class DisplaySource(private val target: Any, private val getInfo: Method) {
        private var fields: Triple<java.lang.reflect.Field, java.lang.reflect.Field, java.lang.reflect.Field>? = null

        fun read(): Screen.Size? {
            val info = invoke(getInfo, target, display) ?: return null
            val f = fields ?: info.javaClass.let { c ->
                Triple(c.getField("logicalWidth"), c.getField("logicalHeight"), c.getField("rotation"))
            }.also { fields = it }
            val w = f.first.getInt(info)
            val h = f.second.getInt(info)
            if (w <= 0 || h <= 0) return null
            // DisplayInfo.state: Display.STATE_OFF (1), STATE_DOZE (3) and STATE_DOZE_SUSPEND (4) leave nothing to see
            val on = try { info.javaClass.getField("state").getInt(info).let { it != 1 && it != 3 && it != 4 } } catch (_: Throwable) { null }
            return Screen.Size(w, h, f.third.getInt(info) and 3, on)
        }

        /** The display is still there (getDisplayInfo answers null for one that went). */
        fun exists(): Boolean = try { invoke(getInfo, target, display) != null } catch (_: Throwable) { true }

        companion object {
            fun open(): DisplaySource {
                val errors = ArrayList<String>()
                try {
                    val c = Class.forName("android.hardware.display.DisplayManagerGlobal")
                    val dmg = c.getDeclaredMethod("getInstance").apply { isAccessible = true }.invoke(null)
                    if (dmg != null) {
                        val m = c.getDeclaredMethod("getDisplayInfo", Int::class.javaPrimitiveType).apply { isAccessible = true }
                        return DisplaySource(dmg, m).also { it.read() }
                    }
                } catch (t: Throwable) { errors += "DisplayManagerGlobal: " + describe(t) }
                try {
                    val dm = serviceInterface("display", "android.hardware.display.IDisplayManager")
                    val m = dm.javaClass.getMethod("getDisplayInfo", Int::class.javaPrimitiveType)
                    return DisplaySource(dm, m).also { it.read() }
                } catch (t: Throwable) { errors += "IDisplayManager: " + describe(t) }
                throw IllegalStateException(errors.joinToString("; "))
            }
        }
    }

    /** `injectInputEvent(InputEvent, int)`: InputManagerGlobal (Android 14+), else InputManager (up to 13). */
    private class InputSink(private val target: Any, private val method: Method) {
        fun inject(e: InputEvent): Boolean {
            if (display != DISPLAY) onDisplay(e)
            return invoke(method, target, e, INJECT_MODE_ASYNC) as? Boolean ?: false
        }

        /** Aims the event at the app window's display (InputEvent.setDisplayId, hidden, Android 10+). */
        private fun onDisplay(e: InputEvent) {
            val m = setDisplayId ?: InputEvent::class.java.getMethod("setDisplayId", Int::class.javaPrimitiveType).also { setDisplayId = it }
            m.invoke(e, display)
        }

        private var setDisplayId: Method? = null

        companion object {
            fun open(): InputSink {
                val errors = ArrayList<String>()
                for (name in listOf("android.hardware.input.InputManagerGlobal", "android.hardware.input.InputManager")) {
                    try {
                        val c = Class.forName(name)
                        val instance = c.getDeclaredMethod("getInstance").apply { isAccessible = true }.invoke(null) ?: continue
                        val m = c.getMethod("injectInputEvent", InputEvent::class.java, Int::class.javaPrimitiveType)
                        m.isAccessible = true
                        return InputSink(instance, m)
                    } catch (_: ClassNotFoundException) {
                    } catch (t: Throwable) { errors += name.substringAfterLast('.') + ": " + describe(t) }
                }
                throw IllegalStateException(errors.joinToString("; ").ifEmpty { "no InputManager" })
            }
        }
    }

    /** IWindowManager rotation calls; the signatures changed in Android 14 (per display) and 15 (caller tag). */
    private class WindowService(private val wm: Any) {
        fun isFrozen(): Boolean? = call(listOf(
            "isDisplayRotationFrozen" to listOf<Any>(DISPLAY),
            "isRotationFrozen" to emptyList(),
        )) as? Boolean

        fun freeze(rotation: Int) {
            call(listOf(
                "freezeDisplayRotation" to listOf<Any>(DISPLAY, rotation, CALLER),
                "freezeDisplayRotation" to listOf<Any>(DISPLAY, rotation),
                "freezeRotation" to listOf<Any>(rotation, CALLER),
                "freezeRotation" to listOf<Any>(rotation),
            ))
        }

        fun thaw() {
            call(listOf(
                "thawDisplayRotation" to listOf<Any>(DISPLAY, CALLER),
                "thawDisplayRotation" to listOf<Any>(DISPLAY),
                "thawRotation" to listOf<Any>(CALLER),
                "thawRotation" to emptyList(),
            ))
        }

        /** Invokes the first candidate the platform has. */
        private fun call(candidates: List<Pair<String, List<Any>>>): Any? {
            for ((name, args) in candidates) {
                val types = args.map { if (it is Int) Int::class.javaPrimitiveType!! else it.javaClass }.toTypedArray()
                val m = try { wm.javaClass.getMethod(name, *types) } catch (_: NoSuchMethodException) { continue }
                return invoke(m, wm, *args.toTypedArray())
            }
            throw NoSuchMethodException(candidates.first().first)
        }

        companion object {
            private const val CALLER = "orbit-mirror"

            fun open(): WindowService {
                val wm = try {
                    Class.forName("android.view.WindowManagerGlobal").getDeclaredMethod("getWindowManagerService")
                        .apply { isAccessible = true }.invoke(null)
                } catch (_: Throwable) { null } ?: serviceInterface("window", "android.view.IWindowManager")
                return WindowService(wm)
            }
        }
    }

    /**
     * The phone's apps and media scanner, for the PC's app launcher and dropped files (PROTOCOL 24). PackageManager
     * comes from the system context of an ActivityThread made here (as scrcpy does); without it the app list falls
     * back to IPackageManager with package names as labels. Apps are started and files scanned with the platform's
     * own `am` (argument lists, never a shell string), as the shell user may.
     */
    internal object Phone {
        private const val ICON_PX = 48
        private const val AM = "/system/bin/am"
        private const val AM_TIMEOUT_MS = 10_000L
        private const val LAUNCH_FLAGS = "0x10200000" // FLAG_ACTIVITY_NEW_TASK | FLAG_ACTIVITY_RESET_TASK_IF_NEEDED

        private val context: Context? get() = ShellContext.system
        private val pm: PackageManager? get() = context?.let { c -> runCatching { c.packageManager }.getOrNull() }

        /** The app's name: the launcher label, else the application's; null when only a class name comes back. */
        private fun label(p: PackageManager, ri: ResolveInfo): String? {
            val cls = ri.activityInfo?.name
            val named = { s: CharSequence? -> s?.toString()?.trim()?.takeIf { it.isNotEmpty() && it != cls && it != ri.activityInfo?.packageName } }
            return runCatching { named(ri.loadLabel(p)) }.getOrNull()
                ?: runCatching { ri.activityInfo?.applicationInfo?.let { named(p.getApplicationLabel(it)) } }.getOrNull()
        }

        private fun launcherIntent() = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)

        /** `app …` lines of the launchable apps (each package once), then `apps end`. */
        fun apps(emit: (String) -> Unit) {
            val seen = HashSet<String>()
            try {
                val p = pm
                if (p != null) {
                    @Suppress("DEPRECATION")
                    val list = if (Build.VERSION.SDK_INT >= 33) p.queryIntentActivities(launcherIntent(), PackageManager.ResolveInfoFlags.of(0))
                    else p.queryIntentActivities(launcherIntent(), 0)
                    for (ri in list) {
                        val pkg = ri.activityInfo?.packageName ?: continue
                        if (!MirrorCommands.validPackage(pkg) || !seen.add(pkg)) continue
                        emit(MirrorCommands.app(pkg, label(p, ri)))
                    }
                } else {
                    for (pkg in launcherPackages()) if (MirrorCommands.validPackage(pkg) && seen.add(pkg)) emit(MirrorCommands.app(pkg, null))
                }
            } catch (t: Throwable) {
                emit(MirrorCommands.error("apps unavailable: " + describe(t)))
            }
            emit(MirrorCommands.APPS_END)
        }

        /** Without a Context: IPackageManager.queryIntentActivities(intent, type, flags (long on 13+), user 0). */
        private fun launcherPackages(): List<String> {
            val ipm = serviceInterface("package", "android.content.pm.IPackageManager")
            val m = ipm.javaClass.methods.first { it.name == "queryIntentActivities" && it.parameterTypes.size == 4 }
            val flags: Any = if (m.parameterTypes[2] == Long::class.javaPrimitiveType) 0L else 0
            val slice = invoke(m, ipm, launcherIntent(), null, flags, 0) ?: return emptyList()
            val list = slice.javaClass.getMethod("getList").invoke(slice) as? List<*> ?: return emptyList()
            return list.mapNotNull { (it as? ResolveInfo)?.activityInfo?.packageName }
        }

        /** `launched <pkg>` or `launch-failed <pkg> <why>`; on [display] (an app window's) when it isn't the phone's screen. */
        fun launch(pkg: String, display: Int = DISPLAY): String {
            val component = try {
                pm?.getLaunchIntentForPackage(pkg)?.component?.flattenToShortString()
            } catch (t: Throwable) { null }
            val args = mutableListOf(AM, "start")
            if (display != DISPLAY) args += listOf("--display", display.toString())
            args += listOf("-a", Intent.ACTION_MAIN, "-c", Intent.CATEGORY_LAUNCHER, "-f", LAUNCH_FLAGS)
            if (component != null) args += listOf("-n", component)
            else if (pm != null) return MirrorCommands.launchFailed(pkg, "it has nothing to open")
            else args += listOf("-p", pkg)
            val out = exec(args) ?: return MirrorCommands.launchFailed(pkg, "the phone didn't start it in time")
            val err = out.lineSequence().map { it.trim() }.firstOrNull { it.startsWith("Error") || it.startsWith("Exception") || it.startsWith("Security") }
            return if (err == null) MirrorCommands.launched(pkg) else MirrorCommands.launchFailed(pkg, err)
        }

        /** The app's icon as base64 PNG, ICON_PX square; null when there's none (or no PackageManager). */
        fun icon(pkg: String): String? = runCatching { iconOrThrow(pkg) }.onFailure { System.err.println("icon $pkg: " + describe(it)) }.getOrNull()

        private fun iconOrThrow(pkg: String): String? = run {
            val d = pm?.getApplicationIcon(pkg) ?: return null
            val bmp = Bitmap.createBitmap(ICON_PX, ICON_PX, Bitmap.Config.ARGB_8888)
            d.setBounds(0, 0, ICON_PX, ICON_PX)
            d.draw(Canvas(bmp))
            val png = ByteArrayOutputStream()
            bmp.compress(Bitmap.CompressFormat.PNG, 100, png)
            bmp.recycle()
            Base64.encodeToString(png.toByteArray(), Base64.NO_WRAP)
        }

        /** Media scanner: the scan-file broadcast (Android 10 and older; newer ones index pushed files by themselves). */
        fun scan(path: String) {
            exec(listOf(AM, "broadcast", "-a", "android.intent.action.MEDIA_SCANNER_SCAN_FILE", "-d", Uri.fromFile(File(path)).toString()))
        }

        /** Runs a platform tool by its argument list; its output, or null when it didn't finish in time. */
        private fun exec(args: List<String>): String? {
            val p = ProcessBuilder(args).redirectErrorStream(true).start()
            p.outputStream.close()
            val out = StringBuilder()
            val reader = Thread({
                runCatching {
                    p.inputStream.bufferedReader().use { r ->
                        val buf = CharArray(4096)
                        while (true) {
                            val n = r.read(buf)
                            if (n < 0) break
                            synchronized(out) { if (out.length < 16_384) out.append(buf, 0, n) }
                        }
                    }
                }
            }, "orbit-am").apply { isDaemon = true; start() }
            if (!p.waitFor(AM_TIMEOUT_MS, TimeUnit.MILLISECONDS)) {
                p.destroy()
                return null
            }
            reader.join(1000)
            return synchronized(out) { out.toString() }
        }
    }

    /** `IFoo.Stub.asInterface(ServiceManager.getService(name))`. */
    private fun serviceInterface(service: String, iface: String): Any {
        val binder = Class.forName("android.os.ServiceManager").getDeclaredMethod("getService", String::class.java)
            .invoke(null, service) as? IBinder ?: throw IllegalStateException("no $service service")
        return Class.forName("$iface\$Stub").getDeclaredMethod("asInterface", IBinder::class.java).invoke(null, binder)
            ?: throw IllegalStateException("no $iface")
    }

    /** Reflective call with the target's own exception unwrapped. */
    private fun invoke(m: Method, target: Any, vararg args: Any?): Any? = try {
        m.invoke(target, *args)
    } catch (e: InvocationTargetException) {
        throw e.targetException ?: e
    }

    private fun describe(t: Throwable): String {
        val base = t.message?.takeIf { it.isNotBlank() }?.let { "${t.javaClass.simpleName}: $it" } ?: t.javaClass.simpleName
        // Xiaomi/MIUI and a few others gate injection behind an extra developer option.
        return if (t is SecurityException) "$base (on Xiaomi phones also turn on \"USB debugging (Security settings)\")" else base
    }
}
