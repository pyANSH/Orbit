// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.pointer

import android.content.Context
import android.net.LocalServerSocket
import android.net.LocalSocket
import android.util.Log
import dev.orbit.shared.OrbitOff
import dev.orbit.shared.PointerLines
import java.io.IOException
import java.io.InputStream
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Shared mouse and keyboard, the pointer picture's socket (PROTOCOL 24): while Orbit's process lives it listens on
 * the abstract local socket `dev.orbit.pointer`, which a PC reaches only through adb (`adb forward tcp:0
 * localabstract:dev.orbit.pointer`). A connection is taken only from adb's shell user or root, one at a time (a new one
 * replaces the old). On connect it writes `orbit-pointer 1`; then `m X Y` shows the pointer with its tip there and `h`
 * hides it; after the first `m` it answers `ok` or `error <why>` once. The end of the connection hides the pointer.
 * While Orbit is turned off on the phone (OrbitPower) nothing is drawn and that first answer says so.
 *
 * No setting, no screen, no service of its own: it lives exactly as long as the app's process ([start] from
 * OrbitApp, and from [PointerWake], the broadcast the PC sends to start the process).
 */
object PointerListener {
    private const val TAG = "OrbitPointer"
    private const val RETRY_MIN_MS = 1_000L
    private const val RETRY_MAX_MS = 60_000L
    private const val OFF = "Orbithread is turned off on this phone"

    private val started = AtomicBoolean(false)
    private val lock = Any()
    private var current: LocalSocket? = null

    /** Starts listening once per process; later calls do nothing. */
    fun start(context: Context) {
        if (!started.compareAndSet(false, true)) return
        val app = context.applicationContext ?: context
        Thread({ serve(app) }, "orbit-pointer").apply { isDaemon = true }.start()
    }

    private fun serve(app: Context) {
        val overlay = PointerOverlay(app)
        var retry = RETRY_MIN_MS
        while (true) {
            val server = try {
                LocalServerSocket(PointerLines.SOCKET)
            } catch (t: Throwable) {
                // the name is taken (an Orbit process that is going away) or sockets aren't available: try again later
                Log.w(TAG, "can't listen on @${PointerLines.SOCKET}: $t")
                try { Thread.sleep(retry) } catch (_: InterruptedException) { return }
                retry = (retry * 2).coerceAtMost(RETRY_MAX_MS)
                continue
            }
            retry = RETRY_MIN_MS
            try {
                while (true) {
                    val s = server.accept()
                    val uid = try { s.peerCredentials.uid } catch (_: Throwable) { -1 }
                    if (!PointerLines.allowedPeer(uid)) {
                        Log.w(TAG, "refused a connection from uid $uid")
                        runCatching { s.close() }
                        continue
                    }
                    take(s, overlay)
                    Thread({ session(s, overlay) }, "orbit-pointer-link").apply { isDaemon = true }.start()
                }
            } catch (t: Throwable) {
                Log.w(TAG, "pointer socket stopped: $t")
            } finally {
                runCatching { server.close() }
            }
        }
    }

    /** [s] becomes the one connection: the old one is closed, and the pointer hides until [s] places it. */
    private fun take(s: LocalSocket, overlay: PointerOverlay) {
        val old = synchronized(lock) { current.also { current = s } }
        if (old != null) {
            runCatching { old.shutdownInput() }
            runCatching { old.close() }
        }
        overlay.hide()
        overlay.size(0)
    }

    private fun session(s: LocalSocket, overlay: PointerOverlay) {
        try {
            val out = s.outputStream
            fun say(line: String) {
                out.write((line + "\n").toByteArray(Charsets.UTF_8))
                out.flush()
            }
            say(PointerLines.GREETING)
            val input = s.inputStream.buffered(512)
            var answered = false
            while (true) {
                val line = readLine(input) ?: break
                if (!isCurrent(s)) break
                when (val l = PointerLines.parse(line)) {
                    // Turn Orbit off: no pointer is drawn, and the PC hears why (its mouse itself goes through adb)
                    is PointerLines.Move -> if (OrbitOff.off) {
                        overlay.hide()
                        if (!answered) { answered = true; say(PointerLines.error(OFF)) }
                    } else if (!answered) {
                        answered = true
                        val why = overlay.showNow(l.x, l.y)
                        say(if (why == null) PointerLines.OK else PointerLines.error(why))
                    } else overlay.move(l.x, l.y)
                    PointerLines.Hide -> overlay.hide()
                    is PointerLines.Size -> overlay.size(l.n)
                    PointerLines.Blank -> Unit
                    is PointerLines.Bad -> Log.w(TAG, "ignored a line: ${l.message}")
                }
            }
        } catch (_: IOException) {
            // the PC went, or a newer connection replaced this one
        } catch (t: Throwable) {
            Log.w(TAG, "pointer connection ended: $t")
        } finally {
            val wasCurrent = synchronized(lock) { (current === s).also { if (it) current = null } }
            if (wasCurrent) { overlay.hide(); overlay.size(0) } // its own size again
            runCatching { s.close() }
        }
    }

    private fun isCurrent(s: LocalSocket) = synchronized(lock) { current === s }

    /** One line without its end; null at the end of the stream; a line over [PointerLines.MAX_LINE] ends the link. */
    private fun readLine(input: InputStream): String? {
        val buf = StringBuilder(32)
        while (true) {
            val b = input.read()
            if (b < 0) return if (buf.isEmpty()) null else buf.toString()
            if (b == '\n'.code) return buf.toString()
            if (buf.length >= PointerLines.MAX_LINE) throw IOException("line too long")
            buf.append(b.toChar()) // the lines are ASCII
        }
    }
}
