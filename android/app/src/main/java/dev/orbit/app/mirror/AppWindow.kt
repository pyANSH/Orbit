// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.mirror

import android.annotation.SuppressLint
import android.content.Context
import android.hardware.display.DisplayManager
import android.hardware.display.VirtualDisplay
import android.view.Surface
import java.lang.reflect.InvocationTargetException

/**
 * One phone app in a PC window of its own (PROTOCOL 24, "Phone apps in their own window"). Started by the PC's adb as
 * the shell user:
 * `exec-out CLASSPATH=<this apk> app_process / dev.orbit.app.mirror.AppWindow win=<id> <kbps> <w> <h> <dpi> [max=N]
 * [fps=N] [app=<package>] [fixed]` ([CapturePlan.parseWindow]).
 *
 * It makes a display of its own of that size and density (not shown on the phone's screen), starts the app on it and
 * streams it framed exactly like [Capture] streams the phone's screen, with the display's id in its info packets. The
 * PC's injector, started with `display=<id>`, sends touches and keys there. A control socket per display
 * ([CapturePlan.control]) takes the bitrate, key frames and new sizes (`size W H DPI`). When the PC goes away (stdout
 * closes, a write blocks too long, or the process is killed) the display goes, and the app on it is closed with it.
 *
 * Its own class, not a mode of Capture, so the PC's clean-up of a stuck phone screen (`pkill -f …Capture`) never ends
 * an app window, and each window can be stopped by its id.
 */
@SuppressLint("PrivateApi", "DiscouragedPrivateApi", "BlockedPrivateApi", "SoonBlockedPrivateApi")
object AppWindow {
    @JvmStatic
    fun main(args: Array<String>) {
        val code = try {
            Capture.window(CapturePlan.parseWindow(args))
            0
        } catch (t: Throwable) {
            System.err.println("app window stopped: " + describe(t))
            System.err.flush()
            1
        }
        System.exit(code)
    }

    internal fun describe(t: Throwable): String {
        val c = if (t is InvocationTargetException && t.targetException != null) t.targetException else t
        return c.javaClass.simpleName + (c.message?.let { ": $it" } ?: "")
    }
}

/** The display an app window shows: made with the best flags this phone lets the shell have; released at the end. */
@SuppressLint("PrivateApi", "DiscouragedPrivateApi", "BlockedPrivateApi", "SoonBlockedPrivateApi", "WrongConstant")
internal class AppDisplay private constructor(private val vd: VirtualDisplay, val id: Int, val flags: Int, val ime: String,
                                               private var size: CapturePlan.WindowSize) {
    /** Resizes the display to [s] (when it differs) and points it at the encoder's [surface]; returns the detach. */
    fun show(s: CapturePlan.WindowSize, surface: Surface): () -> Unit {
        if (s != size) {
            vd.resize(s.w, s.h, s.dpi)
            size = s
        }
        vd.surface = surface
        return { try { vd.surface = null } catch (_: Throwable) {} }
    }

    /** The app turned the display (it rotates with its content): its width and height are swapped. */
    fun turned(): Boolean = try {
        val c = Class.forName("android.hardware.display.DisplayManagerGlobal")
        val dmg = c.getDeclaredMethod("getInstance").apply { isAccessible = true }.invoke(null)
        val info = c.getDeclaredMethod("getDisplayInfo", Int::class.javaPrimitiveType).apply { isAccessible = true }.invoke(dmg, id)
        info != null && info.javaClass.getField("rotation").getInt(info) and 1 == 1
    } catch (_: Throwable) { false }

    fun release() {
        try { vd.release() } catch (_: Throwable) {}
    }

    companion object {
        private const val IME_POLICY_HIDE = 2 // WindowManager.DISPLAY_IME_POLICY_HIDE

        fun create(s: CapturePlan.WindowSize): AppDisplay {
            // A DisplayManager speaking as the shell package: the system checks the package against the caller's uid.
            val ctx = ShellContext.shell ?: error("this phone doesn't let Orbithread make a display")
            val dm = DisplayManager::class.java.getDeclaredConstructor(Context::class.java).apply { isAccessible = true }.newInstance(ctx)
            val errors = ArrayList<String>()
            for (flags in CapturePlan.windowFlagSets(android.os.Build.VERSION.SDK_INT)) {
                try {
                    val vd = dm.createVirtualDisplay("orbit-app", s.w, s.h, s.dpi, null, flags)
                    if (vd == null) { errors += "null"; continue }
                    val id = vd.display.displayId
                    return AppDisplay(vd, id, flags, hideKeyboard(id), s)
                } catch (t: Throwable) {
                    errors += CapturePlan.flagNames(flags) + ": " + AppWindow.describe(t)
                    if (t !is SecurityException && (t as? InvocationTargetException)?.targetException !is SecurityException) break
                }
            }
            throw IllegalStateException("couldn't make a display: " + errors.takeLast(2).joinToString("; "))
        }

        /**
         * The phone's on-screen keyboard never opens for this display (it would show on the phone's own screen):
         * typing comes from the PC's keyboard as key events. Android 12+ has a policy per display; 10 and 11 a yes/no.
         */
        private fun hideKeyboard(id: Int): String {
            val wm = try {
                Class.forName("android.view.WindowManagerGlobal").getDeclaredMethod("getWindowManagerService")
                    .apply { isAccessible = true }.invoke(null)
            } catch (_: Throwable) { null } ?: return "default"
            try {
                wm.javaClass.getMethod("setDisplayImePolicy", Int::class.javaPrimitiveType, Int::class.javaPrimitiveType).invoke(wm, id, IME_POLICY_HIDE)
                return "hidden"
            } catch (_: Throwable) {}
            try {
                wm.javaClass.getMethod("setShouldShowIme", Int::class.javaPrimitiveType, Boolean::class.javaPrimitiveType).invoke(wm, id, false)
                return "hidden"
            } catch (_: Throwable) {}
            return "default"
        }
    }
}
