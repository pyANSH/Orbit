// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.pointer

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.BlurMaskFilter
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PixelFormat
import android.graphics.Point
import android.hardware.display.DisplayManager
import android.hardware.input.InputManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.util.Log
import android.view.Display
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import dev.orbit.shared.PointerLines
import java.util.concurrent.FutureTask
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.ceil

/**
 * The mouse pointer drawn over the phone's screen while a PC's mouse is on it (Android draws none for injected mouse
 * events). A small window of type application overlay (SYSTEM_ALERT_WINDOW, granted by the PC through adb `appops`;
 * Orbit never asks the person) that never takes a touch or focus and sits one pixel right of and below the point, so
 * the pixel under the tip belongs to the app below: a click there is never blocked or marked obscured. Moves are
 * coalesced to one window update per main-thread turn.
 *
 * The Orbit app's own way (CTRL-CONTRACT, no adb) passes its Accessibility [service]: the same arrow, rules and
 * placement in an accessibility overlay of that service, which needs no "display over other apps".
 */
internal class PointerOverlay(private val app: Context, private val service: Context? = null) {
    private val type = if (service != null) WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY else WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY

    private val main = Handler(Looper.getMainLooper())

    /** Where the PC wants the tip (0..1), or null for hidden. Written from the socket thread, read on the main one. */
    @Volatile private var target: Pair<Float, Float>? = null
    /** How many times its normal size the arrow is drawn ([size]). */
    @Volatile private var scale = 1f
    private val posted = AtomicBoolean(false)
    private val apply = Runnable {
        posted.set(false)
        val t = target
        if (t == null) remove() else place(t.first, t.second)
    }

    // main thread only
    private var wm: WindowManager? = null
    private var display: Display? = null
    private var view: PointerView? = null
    private var params: WindowManager.LayoutParams? = null
    private val size = Point()

    /** The first `m`: shows the pointer now and says why it can't (null = drawn). */
    fun showNow(x: Float, y: Float): String? {
        target = Pair(x, y)
        val task = FutureTask<String?> { place(x, y) }
        main.post(task)
        return try {
            task.get(WAIT_MS, TimeUnit.MILLISECONDS)
        } catch (t: Throwable) {
            "the Orbithread app didn't draw the pointer in time"
        }
    }

    fun move(x: Float, y: Float) {
        target = Pair(x, y)
        schedule()
    }

    fun hide() {
        target = null
        schedule()
    }

    /** The pointer's size from here on ([PointerLines.scaleOf]; 0 = its normal one); one that shows changes at once. */
    fun size(n: Int) {
        val s = PointerLines.scaleOf(n)
        if (s == scale) return
        scale = s
        schedule()
    }

    private fun schedule() {
        if (posted.compareAndSet(false, true)) main.post(apply)
    }

    /** Main thread: the window at the tip ([x], [y] 0..1 of the screen as it is turned now). Null, or why not. */
    private fun place(x: Float, y: Float): String? {
        if (service == null && !Settings.canDrawOverlays(app)) {
            remove()
            return "Orbithread isn't allowed to display over other apps (appops SYSTEM_ALERT_WINDOW is not allowed)"
        }
        try {
            val wm = wm ?: windowManager().also { wm = it }
            val d = display ?: return "the phone's screen is unavailable"
            @Suppress("DEPRECATION") d.getRealSize(size) // the screen as it is turned now, the injector's space
            if (size.x <= 0 || size.y <= 0) return "the phone's screen size is unknown"
            val (wx, wy) = PointerLines.windowAt(PointerLines.pixel(x, size.x), PointerLines.pixel(y, size.y))
            if (view?.scale.let { it != null && it != scale }) remove() // drawn anew in its new size
            val v = view
            val p = params
            if (v == null || p == null) {
                val nv = PointerView(windowContext ?: service ?: app, scale)
                val np = layoutParams(nv).apply { this.x = wx; this.y = wy }
                wm.addView(nv, np)
                view = nv
                params = np
            } else if (p.x != wx || p.y != wy) {
                p.x = wx
                p.y = wy
                wm.updateViewLayout(v, p)
            }
            return null
        } catch (t: Throwable) {
            Log.w(TAG, "can't draw the pointer: $t")
            remove()
            return "can't draw the pointer: " + (t.message?.takeIf { it.isNotBlank() }?.let { "${t.javaClass.simpleName}: $it" } ?: t.javaClass.simpleName)
        }
    }

    private fun remove() {
        val v = view ?: return
        view = null
        params = null
        runCatching { wm?.removeViewImmediate(v) }
    }

    private var windowContext: Context? = null

    /**
     * The default display's WindowManager: from a window context for overlays on Android 11+ (what Android expects
     * for a window that isn't an activity's), else the application's.
     */
    private fun windowManager(): WindowManager {
        val d = app.getSystemService(DisplayManager::class.java)?.getDisplay(Display.DEFAULT_DISPLAY)
            ?: throw IllegalStateException("no default display")
        display = d
        // an accessibility overlay goes through its service's own WindowManager (it carries the service's window token)
        if (service != null) return service.getSystemService(WindowManager::class.java) ?: throw IllegalStateException("no window manager")
        val ctx = if (Build.VERSION.SDK_INT >= 30) {
            runCatching { app.createDisplayContext(d).createWindowContext(WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, null) }.getOrNull()
        } else null
        windowContext = ctx
        return (ctx ?: app).getSystemService(WindowManager::class.java) ?: throw IllegalStateException("no window manager")
    }

    private fun layoutParams(v: PointerView) = WindowManager.LayoutParams(
        v.widthPx, v.heightPx,
        type,
        WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE or
            WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
        PixelFormat.TRANSLUCENT,
    ).apply {
        gravity = Gravity.TOP or Gravity.LEFT
        title = "Orbithread pointer"
        windowAnimations = 0
        // place it on the cutout's side too: x, y are of the whole screen
        if (Build.VERSION.SDK_INT >= 30) layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
        else if (Build.VERSION.SDK_INT >= 28) layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
        if (Build.VERSION.SDK_INT >= 30) {
            fitInsetsTypes = 0
            isFitInsetsIgnoringVisibility = true
        }
        // Android 12+: a finger tapping the phone right on the drawn arrow still reaches the app below when the
        // window is at most this opaque (touches through another app's opaque overlay are blocked)
        if (Build.VERSION.SDK_INT >= 31 && service == null) {
            alpha = runCatching { app.getSystemService(InputManager::class.java).maximumObscuringOpacityForTouch }.getOrDefault(0.8f).coerceIn(0.5f, 1f)
        }
        noMoveAnimation(this)
    }

    /** WindowManager would animate a window's move on some versions; the pointer must jump. Hidden flag, best effort. */
    @SuppressLint("DiscouragedPrivateApi", "PrivateApi", "BlockedPrivateApi", "SoonBlockedPrivateApi")
    private fun noMoveAnimation(p: WindowManager.LayoutParams) {
        runCatching {
            val c = WindowManager.LayoutParams::class.java
            val flag = c.getField("PRIVATE_FLAG_NO_MOVE_ANIMATION").getInt(null)
            val f = c.getField("privateFlags")
            f.setInt(p, f.getInt(p) or flag)
        }
    }

    private companion object {
        const val TAG = "OrbitPointer"
        const val WAIT_MS = 3_000L
    }
}

/**
 * The arrow: white with a dark border and a soft shadow, so it reads on light and dark screens, about the size of a
 * desktop mouse pointer (13 × 20 dp), times [scale]. Its tip is the view's top-left corner.
 */
@SuppressLint("ViewConstructor")
internal class PointerView(context: Context, val scale: Float = 1f) : View(context) {
    private val dp = resources.displayMetrics.density * scale
    private val unit = 1.05f * dp // the outline below is in 12 × 19.5 units
    private val shadowOffset = 1f * dp
    private val shadowBlur = 1.5f * dp

    private val path = Path().apply {
        moveTo(0f, 0f)
        lineTo(0f, 16.6f * unit)
        lineTo(4.0f * unit, 12.9f * unit)
        lineTo(6.8f * unit, 19.2f * unit)
        lineTo(9.3f * unit, 18.1f * unit)
        lineTo(6.6f * unit, 11.9f * unit)
        lineTo(11.8f * unit, 11.9f * unit)
        close()
    }

    val widthPx: Int = ceil(12f * unit + shadowOffset + 2 * shadowBlur).toInt()
    val heightPx: Int = ceil(19.5f * unit + shadowOffset + 2 * shadowBlur).toInt()

    private val shadow = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = 0x66000000
        maskFilter = BlurMaskFilter(shadowBlur, BlurMaskFilter.Blur.NORMAL)
    }
    private val dark = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = 0xFF111111.toInt() }
    private val light = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = 0xFFFFFFFF.toInt() }
    private val border = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = 0xFF111111.toInt()
        style = Paint.Style.STROKE
        strokeWidth = 2.4f * dp // half of it shows, inside the outline
        strokeJoin = Paint.Join.MITER
    }

    init {
        setLayerType(LAYER_TYPE_SOFTWARE, null) // the blur needs it; the view is tiny and drawn once
        isClickable = false
        isFocusable = false
        importantForAccessibility = IMPORTANT_FOR_ACCESSIBILITY_NO
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) = setMeasuredDimension(widthPx, heightPx)

    override fun onDraw(canvas: Canvas) {
        canvas.save()
        canvas.translate(shadowOffset, shadowOffset)
        canvas.drawPath(path, shadow)
        canvas.restore()
        canvas.drawPath(path, dark)
        canvas.save()
        canvas.clipPath(path) // the border inside the outline: nothing is drawn above or left of the tip
        canvas.drawPath(path, light)
        canvas.drawPath(path, border)
        canvas.restore()
    }
}
