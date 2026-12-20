// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.medialink

import android.Manifest
import android.content.ContentUris
import android.content.Context
import android.database.ContentObserver
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.MediaStore
import androidx.core.app.NotificationCompat
import dev.orbit.app.data.AgentEntry
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.Notifier
import dev.orbit.app.sync.granted
import dev.orbit.app.phonelink.PairedPhone
import dev.orbit.app.phonelink.PhoneLink
import dev.orbit.app.phonelink.PhoneStore
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Msgs
import dev.orbit.shared.PcShotBody
import dev.orbit.shared.PcShots
import dev.orbit.shared.ScreenshotDedupe
import dev.orbit.shared.ShotFanout
import dev.orbit.shared.ShotTargets
import dev.orbit.shared.Hashes
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.ByteArrayInputStream
import java.security.MessageDigest

/**
 * "Send new screenshots to" (PROTOCOL 29.5 + 31.4, off by default): a MediaStore observer on images, registered only
 * while the setting lists a target and photo access is granted (READ_MEDIA_IMAGES on 13+, READ_EXTERNAL_STORAGE
 * below). Each new screenshot ([ScreenshotDedupe]) goes to every target once ([ShotFanout]: at most 4 targets at a
 * time, one screenshot each, a failing target never holds up the others):
 * - a paired PC: `POST /api/phone/screenshot`; a PC with "Screenshots from phones" off (409) gets a normal file share;
 * - a linked phone: Msg `phone_shot` over the phone link (its trust applies there; "ask" prompts), then the file as a
 *   normal `share` (staged on a PC, PROTOCOL 27.3).
 */
object ScreenshotWatcher {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val dedupe = ScreenshotDedupe()
    private val fanout = ShotFanout()
    /** Screenshots waiting in [fanout] (by key "id:size"), newest kept. */
    private val shots = object : LinkedHashMap<String, Shot>() {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Shot>?) = size > 64
    }
    private val mutex = Mutex()
    private var observer: ContentObserver? = null
    private var pending: Job? = null
    private var started = false

    val permission: String
        get() = if (Build.VERSION.SDK_INT >= 33) Manifest.permission.READ_MEDIA_IMAGES else Manifest.permission.READ_EXTERNAL_STORAGE

    fun hasPermission(ctx: Context): Boolean = granted(ctx, permission)

    /** Once per process (OrbitApp): follows the setting. */
    fun start(ctx: Context) {
        val app = ctx.applicationContext
        synchronized(this) { if (started) return; started = true }
        scope.launch {
            runCatching { OrbitSettings.get(app).migrateShotTargets() }
            // Turn Orbit off: the observer goes with it and comes back with it.
            combine(OrbitSettings.get(app).data.map { it.shotsEverywhere || it.shotTargets.isNotEmpty() }, dev.orbit.app.service.OrbitPower.off, dev.orbit.app.data.FeatureSwitches.off) { on, off, f -> on && !off && dev.orbit.shared.Features.SCREENSHOTS !in f }
                .distinctUntilChanged().collect { apply(app, it) }
        }
    }

    /** Photo access was just granted / revoked (Settings). */
    fun permissionChanged(ctx: Context) {
        val app = ctx.applicationContext
        scope.launch { apply(app, OrbitSettings.get(app).snapshot().let { it.shotsEverywhere || it.shotTargets.isNotEmpty() } && !dev.orbit.shared.OrbitOff.off && dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.SCREENSHOTS)) }
    }

    private suspend fun apply(app: Context, on: Boolean) = withContext(Dispatchers.Main) {
        val want = on && hasPermission(app)
        if (want && observer == null) {
            val o = object : ContentObserver(Handler(Looper.getMainLooper())) {
                override fun onChange(selfChange: Boolean) = changed(app)
                override fun onChange(selfChange: Boolean, uri: Uri?) = changed(app)
            }
            if (runCatching { app.contentResolver.registerContentObserver(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, true, o) }.isSuccess) observer = o
        } else if (!want && observer != null) {
            observer?.let { runCatching { app.contentResolver.unregisterContentObserver(it) } }
            observer = null
        }
    }

    /** MediaStore notifies several times per screenshot (insert, size, publish): scan once it settles. */
    private fun changed(app: Context) {
        pending?.cancel()
        pending = scope.launch {
            delay(SETTLE_MS)
            mutex.withLock { runCatching { scan(app) } }
        }
    }

    private class Shot(val key: String, val uri: Uri, val name: String, val mime: String, val size: Long)

    /** The listed targets still paired here (PCs from the settings, phones from the phone link). */
    private suspend fun targets(app: Context): List<ShotTargets.Target> {
        val s = OrbitSettings.get(app).snapshot()
        val phones = PhoneStore.get(app).value.phones.map { it.id }.toSet()
        val pcs = s.agents.map { it.id }.toSet()
        return ShotTargets.resolve(if (s.shotsEverywhere) ShotTargets.all(pcs, phones) else s.shotTargets, pcs, phones)
    }

    private suspend fun scan(app: Context) {
        val targets = targets(app)
        if (targets.isEmpty() || !hasPermission(app)) return
        val now = System.currentTimeMillis()
        for (shot in query(app, now)) {
            if (shot.size > ScreenshotDedupe.MAX_BYTES) continue
            synchronized(shots) { shots[shot.key] = shot }
            fanout.offer(shot.key, targets.map { it.key }, now)
        }
        pump(app)
    }

    /** Starts every job [fanout] allows now; each finished one starts the next. */
    private fun pump(app: Context) {
        while (true) {
            val job = fanout.next() ?: return
            scope.launch {
                try { runCatching { run(app, job) } } finally { fanout.done(job); pump(app) }
            }
        }
    }

    private suspend fun run(app: Context, job: ShotFanout.Job) {
        val shot = synchronized(shots) { shots[job.shot] } ?: return
        // Re-checked now: the target may have been removed or unpaired while it waited.
        val target = targets(app).firstOrNull { it.key == job.target } ?: return
        val bytes = read(app, shot) ?: return
        if (target.isPhone) {
            val p = PhoneStore.get(app).value.phone(target.id) ?: return
            sendPhone(app, p, shot, bytes)
        } else {
            val pc = OrbitSettings.get(app).snapshot().agent(target.id) ?: return
            send(app, pc, shot, bytes)
        }
    }

    private fun query(app: Context, now: Long): List<Shot> {
        val base = MediaStore.Images.Media.EXTERNAL_CONTENT_URI
        val cols = buildList {
            add(MediaStore.Images.Media._ID); add(MediaStore.Images.Media.SIZE); add(MediaStore.Images.Media.DATE_ADDED)
            add(MediaStore.Images.Media.MIME_TYPE); add(MediaStore.Images.Media.DISPLAY_NAME)
            if (Build.VERSION.SDK_INT >= 29) { add(MediaStore.Images.Media.RELATIVE_PATH); add(MediaStore.Images.Media.IS_PENDING) }
            else @Suppress("DEPRECATION") add(MediaStore.Images.Media.DATA)
        }.toTypedArray()
        val since = (now - LOOKBACK_MS) / 1000
        val out = ArrayList<Shot>()
        runCatching {
            app.contentResolver.query(base, cols, "${MediaStore.Images.Media.DATE_ADDED} >= ?", arrayOf(since.toString()),
                "${MediaStore.Images.Media.DATE_ADDED} DESC")?.use { c ->
                val iId = c.getColumnIndexOrThrow(MediaStore.Images.Media._ID)
                val iSize = c.getColumnIndexOrThrow(MediaStore.Images.Media.SIZE)
                val iAdded = c.getColumnIndexOrThrow(MediaStore.Images.Media.DATE_ADDED)
                val iMime = c.getColumnIndexOrThrow(MediaStore.Images.Media.MIME_TYPE)
                val iName = c.getColumnIndexOrThrow(MediaStore.Images.Media.DISPLAY_NAME)
                @Suppress("DEPRECATION")
                val iPath = c.getColumnIndexOrThrow(if (Build.VERSION.SDK_INT >= 29) MediaStore.Images.Media.RELATIVE_PATH else MediaStore.Images.Media.DATA)
                val iPending = if (Build.VERSION.SDK_INT >= 29) c.getColumnIndex(MediaStore.Images.Media.IS_PENDING) else -1
                var n = 0
                while (c.moveToNext() && n++ < 20) {
                    val row = ScreenshotDedupe.Row(
                        id = c.getLong(iId), size = c.getLong(iSize), addedMs = c.getLong(iAdded) * 1000,
                        path = c.getString(iPath).orEmpty(), mime = c.getString(iMime),
                        pending = iPending >= 0 && c.getInt(iPending) != 0,
                    )
                    if (!dedupe.accept(row, now)) continue
                    out += Shot("${row.id}:${row.size}", ContentUris.withAppendedId(base, row.id),
                        c.getString(iName)?.takeIf { it.isNotBlank() } ?: "Screenshot.png", row.mime!!, row.size)
                }
            }
        }
        return out.asReversed() // oldest first
    }

    /** The screenshot's bytes (≤ 25 MB), read once per target so nothing big waits in memory; null = gone / too big. */
    private fun read(app: Context, shot: Shot): ByteArray? = runCatching {
        app.contentResolver.openInputStream(shot.uri)?.use { input ->
            val buf = java.io.ByteArrayOutputStream()
            val chunk = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(chunk)
                if (n < 0) break
                buf.write(chunk, 0, n)
                if (buf.size() > ScreenshotDedupe.MAX_BYTES) return null
            }
            buf.toByteArray()
        }
    }.getOrNull()?.takeIf { it.isNotEmpty() }

    private suspend fun send(app: Context, pc: AgentEntry, shot: Shot, bytes: ByteArray) {
        val repo = OrbitRepository.get(app)
        when (val r = repo.callAgentById(pc.id, SEND_TIMEOUT) { phoneScreenshot(shot.name, bytes, shot.mime) }) {
            is ApiResult.Ok -> Unit
            is ApiResult.Err -> if (r.code == 409) {
                // "Screenshots from phones" is off on that PC: a normal file share instead.
                val o = Messenger.shareFiles(app, pc.id, pc.name, listOf(Messenger.OutFile(shot.name, bytes.size.toLong()) { ByteArrayInputStream(bytes) }))
                if (!o.ok) failed(app, ShotTargets.pc(pc.id), pc.name, o.message)
            } else failed(app, ShotTargets.pc(pc.id), pc.name, r.message)
        }
    }

    /**
     * PROTOCOL 31.4 phone → phone: `phone_shot` {name,size,sha256,mime} straight to [p] (waits for its "ask" prompt),
     * else relayed by a PC; then the bytes as a normal `share` file with the same name and size.
     */
    private suspend fun sendPhone(app: Context, p: PairedPhone, shot: Shot, bytes: ByteArray) {
        val mime = PcShots.sniff(bytes, minOf(bytes.size, 16)) ?: return
        val name = PcShots.fileName(shot.name, mime) ?: return
        val sha = Hashes.hex(MessageDigest.getInstance("SHA-256").digest(bytes))
        val m = Messenger.create(app, Msgs.PHONE_SHOT, p.id, PcShotBody(name, bytes.size.toLong(), sha, mime))
        val link = PhoneLink.get(app)
        val sent = link.sendMsg(m, PhoneLink.ACTION_TIMEOUT)?.takeIf { it !is ApiResult.Err || it.code != 401 } ?: Messenger.sendViaPc(app, m)
        if (sent is ApiResult.Err) {
            failed(app, ShotTargets.phone(p.id), p.name, if (sent.code == 403) "Not allowed on ${p.name}" else sent.message)
            return
        }
        val o = Messenger.shareFiles(app, p.id, p.name, listOf(Messenger.OutFile(name, bytes.size.toLong()) { ByteArrayInputStream(bytes) }))
        if (!o.ok) failed(app, ShotTargets.phone(p.id), p.name, o.message)
    }

    /** One notification per target (a failing one never hides another's). */
    private fun failed(app: Context, target: String, name: String, why: String) {
        val n = Notifier.builder(app, Notifier.CH_TRANSFER)
            .setContentTitle("Screenshot not sent to $name")
            .setContentText(why)
            .setStyle(NotificationCompat.BigTextStyle().bigText(why))
            .setAutoCancel(true)
            .setTimeoutAfter(10 * 60_000L)
            .build()
        Notifier.post(app, "screenshot-failed:$target", Notifier.ID_ITEM, n)
    }

    private const val SETTLE_MS = 800L
    /** Rows added this long ago are looked at (the dedupe skips those over 60 s at first sight). */
    private const val LOOKBACK_MS = 120_000L
    private const val SEND_TIMEOUT = 10_000
}
