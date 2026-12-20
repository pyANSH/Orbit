// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.routine

import android.app.AppOpsManager
import android.app.usage.UsageEvents
import android.app.usage.UsageStatsManager
import android.content.Context
import android.content.Intent
import android.hardware.Sensor
import android.hardware.SensorEvent
import android.hardware.SensorEventListener
import android.hardware.SensorManager
import android.media.AudioManager
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.Process
import android.os.SystemClock
import android.provider.Settings
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext
import java.net.Inet4Address
import kotlin.math.sqrt

/**
 * What the phone notices for Routines, only while the launcher is on screen: whether it is walking (a short look at
 * the accelerometer), whether headphones are the audio output, and which marked Wi-Fi network it is on. No location,
 * no runtime permission, nothing running in the background: [stop] lets go of the sensor whenever the launcher leaves
 * the screen.
 */
class Sensing private constructor(private val app: Context) {
    private val sensors = app.getSystemService(SensorManager::class.java)
    private val handler = Handler(Looper.getMainLooper())
    private val _moving = MutableStateFlow(false)
    /** The latest walking verdict; it holds for [VERDICT_MS]. */
    val moving: StateFlow<Boolean> = _moving.asStateFlow()
    private var verdictAt = 0L
    private var times = LongArray(0)
    private var values = FloatArray(0)
    private var count = 0
    private var listening = false

    private val listener = object : SensorEventListener {
        override fun onSensorChanged(event: SensorEvent) {
            if (count >= times.size) return
            val (x, y, z) = Triple(event.values[0], event.values[1], event.values[2])
            times[count] = event.timestamp
            values[count] = sqrt(x * x + y * y + z * z)
            count++
        }
        override fun onAccuracyChanged(sensor: Sensor?, accuracy: Int) = Unit
    }

    private val finish = Runnable {
        stopSensor()
        val n = count
        _moving.value = Walking.walking(times.copyOf(n), values.copyOf(n))
        verdictAt = SystemClock.elapsedRealtime()
    }

    /** The launcher came on screen: look at the accelerometer for about 2.5 s, unless a verdict younger than [VERDICT_MS] still holds. */
    fun checkWalking() {
        if (listening) return
        if (verdictAt > 0 && SystemClock.elapsedRealtime() - verdictAt < VERDICT_MS) return
        // While the new look runs, a recent verdict stands, so the row doesn't flip away and back for someone still walking.
        if (verdictAt == 0L || SystemClock.elapsedRealtime() - verdictAt > STALE_MS) _moving.value = false
        val sensor = sensors?.getDefaultSensor(Sensor.TYPE_ACCELEROMETER) ?: return
        times = LongArray(MAX_SAMPLES); values = FloatArray(MAX_SAMPLES); count = 0
        listening = runCatching { sensors.registerListener(listener, sensor, SensorManager.SENSOR_DELAY_GAME, handler) }.getOrDefault(false)
        if (listening) handler.postDelayed(finish, SAMPLE_MS)
    }

    /** The launcher left the screen (or "On the move" is off): the sensor is let go at once, the half-done look dropped. */
    fun stop() {
        handler.removeCallbacks(finish)
        stopSensor()
    }

    /** No walking verdict any more ("On the move" turned off). */
    fun forget() { stop(); _moving.value = false; verdictAt = 0 }

    private fun stopSensor() {
        if (listening) runCatching { sensors?.unregisterListener(listener) }
        listening = false
    }

    /** Whether the audio goes to headphones now (wired, USB, Bluetooth audio: which may also be a speaker). */
    fun headphones(): Boolean = runCatching {
        val audio = app.getSystemService(AudioManager::class.java) ?: return false
        Headphones.on(audio.getDevices(AudioManager.GET_DEVICES_OUTPUTS).map { it.type })
    }.getOrDefault(false)

    /**
     * The id of the Wi-Fi network the phone is on ([PlaceId]), also when a VPN carries the traffic; null when it isn't
     * on Wi-Fi. Reads only how the network is set up (ACCESS_NETWORK_STATE), never its name or location.
     */
    @Suppress("DEPRECATION") // allNetworks: the one way to see the Wi-Fi network under a VPN without a callback running
    fun place(salt: String): String? = runCatching {
        if (salt.isEmpty()) return null
        val cm = app.getSystemService(ConnectivityManager::class.java) ?: return null
        for (n in cm.allNetworks) {
            val caps = cm.getNetworkCapabilities(n) ?: continue
            if (!caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) continue
            val lp = cm.getLinkProperties(n) ?: continue
            val gateway = lp.routes.firstOrNull { it.isDefaultRoute && it.gateway is Inet4Address }?.gateway?.hostAddress
            val prefixes = lp.routes.filter { !it.isDefaultRoute && it.destination.address is Inet4Address && (it.gateway == null || it.gateway!!.isAnyLocalAddress) }
                .map { it.destination.toString() }
            val dhcp = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) lp.dhcpServerAddress?.hostAddress else null
            val dns = lp.dnsServers.filterIsInstance<Inet4Address>().mapNotNull { it.hostAddress }
            return PlaceId.of(salt, gateway, prefixes, dhcp, lp.domains, dns)
        }
        null
    }.getOrNull()

    companion object {
        /** The default dialer and SMS app: no permission needed to know which they are. */
        fun phoneApps(context: Context): Set<String> = setOfNotNull(
            runCatching { context.getSystemService(android.telecom.TelecomManager::class.java)?.defaultDialerPackage }.getOrNull(),
            runCatching { android.provider.Telephony.Sms.getDefaultSmsPackage(context) }.getOrNull(),
        )

        const val VERDICT_MS = 3 * 60_000L
        const val STALE_MS = 10 * 60_000L
        const val SAMPLE_MS = 2_500L
        private const val MAX_SAMPLES = 400

        @Volatile private var instance: Sensing? = null
        fun get(context: Context): Sensing = instance ?: synchronized(this) {
            instance ?: Sensing(context.applicationContext).also { instance = it }
        }
    }
}

/**
 * "Learn from all app use": Android's usage access, which the person gives Orbit Launcher in Android's settings. Read
 * only while the launcher comes on screen, off the main thread, and only which app came to the front when.
 */
object UsageAccess {
    @Suppress("DEPRECATION") // checkOpNoThrow: the call that exists on every version the launcher runs on
    fun granted(context: Context): Boolean = runCatching {
        val ops = context.getSystemService(AppOpsManager::class.java) ?: return false
        val mode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) ops.unsafeCheckOpNoThrow(AppOpsManager.OPSTR_GET_USAGE_STATS, Process.myUid(), context.packageName)
        else ops.checkOpNoThrow(AppOpsManager.OPSTR_GET_USAGE_STATS, Process.myUid(), context.packageName)
        mode == AppOpsManager.MODE_ALLOWED
    }.getOrDefault(false)

    /** Android's usage access page, on Orbit Launcher's entry where the system can open that. */
    fun open(context: Context) {
        val mine = Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS, Uri.fromParts("package", context.packageName, null))
        val list = Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS)
        for (intent in listOf(mine, list)) {
            if (runCatching { context.startActivity(intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess) return
        }
    }

    /** Apps that came to the front from [from] to [to] (ms), in this profile. Empty without access. */
    suspend fun events(context: Context, from: Long, to: Long): List<UseEvent> = withContext(Dispatchers.IO) {
        runCatching {
            val usage = context.getSystemService(UsageStatsManager::class.java) ?: return@runCatching emptyList()
            val events = usage.queryEvents(from, to) ?: return@runCatching emptyList()
            val out = ArrayList<UseEvent>()
            val e = UsageEvents.Event()
            while (events.hasNextEvent() && out.size < MAX_EVENTS) {
                if (!events.getNextEvent(e)) break
                @Suppress("DEPRECATION") // MOVE_TO_FOREGROUND has ACTIVITY_RESUMED's number, and exists before Android 10
                if (e.eventType == UsageEvents.Event.MOVE_TO_FOREGROUND) out += UseEvent(e.packageName.orEmpty(), e.className.orEmpty(), e.timeStamp, front = true)
            }
            out
        }.getOrDefault(emptyList())
    }

    private const val MAX_EVENTS = 50_000
}
