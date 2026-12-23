// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.service

import android.app.Notification
import android.app.PendingIntent
import android.app.Service
import android.bluetooth.BluetoothAdapter
import android.bluetooth.BluetoothDevice
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.link.WarmLinks
import dev.orbit.app.msg.MessageHandler
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.Notifier
import dev.orbit.app.share.ClipboardActivity
import dev.orbit.app.sync.SyncWorker
import dev.orbit.app.tel.CallWatcher
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Format
import dev.orbit.shared.Parked
import dev.orbit.shared.Transport
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/**
 * Background connection (PROTOCOL 11): foreground service (type specialUse) with a low-importance ongoing
 * notification "3 of 6 online". It long-polls the home agent's inbox (one connection; 25 s waits; backoff 5 s → 60 s
 * on errors; paused without network, restarted when the default network changes) and refreshes / reports to all
 * agents every 5 min. No wake lock is held while waiting on the network. It also watches this phone's call state
 * (PROTOCOL 14) while "Share calls & SMS" is on. Bluetooth (PROTOCOL 20.2): with no network at all it keeps going
 * when a PC is reachable over Bluetooth; it holds the warm link ([WarmLinks]) and re-evaluates transports at once
 * when the Tailscale VPN / Wi-Fi network or the Bluetooth radio changes.
 */
class OrbitService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val online = MutableStateFlow(false)
    /** Bumped when the default network changes: the long poll restarts on the new network at once. */
    private val netGen = MutableStateFlow(0)
    private var callback: ConnectivityManager.NetworkCallback? = null
    private var anyNetCallback: ConnectivityManager.NetworkCallback? = null
    /** Bluetooth fallback usable: switch on, permission, radio on, a PC with a stored address. */
    private val btReady = MutableStateFlow(false)
    /** Online, or a PC may answer over Bluetooth: the loops run. */
    private val reachable = MutableStateFlow(false)
    private val warm by lazy { WarmLinks(this, scope) }
    private var netChangeJob: Job? = null
    private val btReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            if (intent.action == BluetoothAdapter.ACTION_STATE_CHANGED &&
                intent.getIntExtra(BluetoothAdapter.EXTRA_STATE, BluetoothAdapter.ERROR) == BluetoothAdapter.STATE_OFF) {
                OrbitRepository.get(context).links.bt.closeAll()
            }
            scope.launch { updateBtReady() }
            warm.kick()
        }
    }
    @Volatile private var homeName: String? = null
    private val calls by lazy { CallWatcher(this, scope) }
    /** What the ongoing notification says Orbit does (modules on / off). */
    @Volatile private var doing: Pair<Boolean, Boolean> = false to false
    /** Holding the PCs' / phones' event streams for "Show other devices' media" (docs/SYNC.md). */
    @Volatile private var holdingLive = false

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        Notifier.createChannels(this)
        goForeground()
        // Turn Orbit off: a start that slipped through (a restart by the system) ends at once, before anything runs.
        if (dev.orbit.shared.OrbitOff.off) { stopSelf(); return }
        watchNetwork()
        watchAllNetworks()
        // Left-behind watches waiting on a Wi-Fi (PROTOCOL 12): catch up with what changed while the service was down.
        if (hearsNetworkChanges) scope.launch { runCatching { dev.orbit.app.find.LastSeen.onNetworkChanged(this@OrbitService) } }
        // ---- Smart triggers (PROTOCOL 26) ---- home / away from the Wi-Fi network (evaluated once now)
        dev.orbit.app.rules.HomeAway.start(this, scope)
        // ---- end Smart triggers ----
        val repo = OrbitRepository.get(this)
        val settings = OrbitSettings.get(this)
        // Bluetooth data transport: parked in v3 (Parked.BT_DATA_TRANSPORT) — no receiver, no warm RFCOMM link.
        if (Parked.BT_DATA_TRANSPORT) {
            val btFilter = IntentFilter(BluetoothAdapter.ACTION_STATE_CHANGED).apply { addAction(BluetoothDevice.ACTION_BOND_STATE_CHANGED) }
            runCatching { ContextCompat.registerReceiver(this, btReceiver, btFilter, ContextCompat.RECEIVER_EXPORTED) } // protected system broadcasts
            scope.launch { settings.data.map { it.btEnabled to it.agents.any { a -> a.links.btAddr != null } }.distinctUntilChanged().collect { updateBtReady() } }
            scope.launch { repo.state.map { it.lastSyncAt }.distinctUntilChanged().collect { updateBtReady() } } // permission granted meanwhile
            warm.start()
        }
        scope.launch { combine(online, btReady) { on, bt -> on || bt }.distinctUntilChanged().collect { reachable.value = it } }
        // PHONE-LINK 1: the phone-side HTTPS server exists only while this service runs.
        dev.orbit.app.phonelink.PhoneHost.get(this).start(scope)
        scope.launch {
            settings.data.map { it.shareTelephony to it.sendNotifications }.distinctUntilChanged().collect { doing = it; updateNotification() }
        }

        // SYNC (phones): the media notification follows other devices' play / pause within seconds, so while it is on the
        // event streams stay open in the background too (one connection per paired PC / phone, keep-alive 20 s).
        scope.launch {
            settings.data.map { it.showOtherMedia }.distinctUntilChanged().collect { on -> holdLive(on); updateNotification() }
        }
        scope.launch { settings.data.map { it.runInBackground }.distinctUntilChanged().collect { if (!it) stopSelf() } }
        scope.launch(Dispatchers.Main) {
            settings.data.map { it.shareTelephony }.distinctUntilChanged().collect { if (it) calls.start() else calls.stop() }
        }
        scope.launch { combine(reachable, netGen) { on, gen -> on to gen }.collectLatest { (on, _) -> if (on) pollLoop() } }
        scope.launch {
            reachable.collectLatest { on ->
                while (on) {
                    runCatching { repo.refresh() }
                    // ---- Smart triggers (PROTOCOL 26) ---- retry an unsent home_state
                    runCatching { dev.orbit.app.rules.HomeAway.evaluate(this@OrbitService) }
                    // ---- end Smart triggers ----
                    delay(REPORT_MS)
                }
            }
        }
        scope.launch {
            combine(repo.state, reachable) { st, on -> Triple(st.onlineCount, st.totalCount, on) }
                .distinctUntilChanged()
                .collect { updateNotification() }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        goForeground() // must follow every startForegroundService()
        if (dev.orbit.shared.OrbitOff.off) { stopSelf(); return START_NOT_STICKY }
        // Re-sent by Settings after a phone permission was granted.
        scope.launch(Dispatchers.Main) { if (OrbitSettings.get(this@OrbitService).snapshot().shareTelephony) calls.start() }
        return START_STICKY
    }

    override fun onDestroy() {
        listOfNotNull(callback, anyNetCallback).forEach { cb -> runCatching { getSystemService(ConnectivityManager::class.java)?.unregisterNetworkCallback(cb) } }
        if (hearsNetworkChanges) {
            hearsNetworkChanges = false
            // Leaving a Wi-Fi goes unheard from now on: left-behind watches waiting for it start now (PROTOCOL 12).
            val app = applicationContext
            if (!dev.orbit.shared.OrbitOff.off) starter.launch { runCatching { dev.orbit.app.find.LastSeen.resumeWatches(app) } }
        }
        if (Parked.BT_DATA_TRANSPORT) runCatching { unregisterReceiver(btReceiver) }
        calls.stop()
        holdLive(false)
        dev.orbit.app.phonelink.PhoneHost.get(this).stop()
        dev.orbit.app.rules.HomeAway.stop() // ---- Smart triggers (PROTOCOL 26) ----
        scope.cancel()
        super.onDestroy()
    }

    /** Inbox long poll on the home agent until cancelled (network change / loss). */
    private suspend fun pollLoop() {
        val settings = OrbitSettings.get(this)
        var backoff = MIN_BACKOFF
        while (true) {
            settings.data.first { it.agents.isNotEmpty() }
            val started = System.currentTimeMillis()
            val (agent, r) = Messenger.viaHome(this, CONNECT_TIMEOUT) { inbox(presence = presenceNow()) }
            // "Desk PC · Bluetooth" when the inbox runs off the tailnet (PROTOCOL 20.4).
            val name = agent?.let { a ->
                listOfNotNull(a.name, OrbitRepository.get(this).transport(a.id)?.takeIf { it != Transport.TAILSCALE }?.label).joinToString(" · ")
            }
            if (name != homeName) { homeName = name; updateNotification() }
            when (r) {
                is ApiResult.Ok -> {
                    backoff = MIN_BACKOFF
                    MessageHandler.handle(this, r.value.msgs, agent)
                    // An agent that answers instantly with nothing (no long-poll support) must not spin us.
                    if (r.value.msgs.isEmpty() && System.currentTimeMillis() - started < 2000) delay(MIN_BACKOFF)
                }
                is ApiResult.Err -> {
                    delay(backoff)
                    backoff = (backoff * 2).coerceAtMost(MAX_BACKOFF)
                }
            }
        }
    }

    private fun presenceNow() = dev.orbit.shared.InboxPresence(
        wifiDbm = dev.orbit.app.sync.NetworkCollector.wifiDbm(this),
        ap = dev.orbit.app.sync.NetworkCollector.bssid(this),
        screenOn = getSystemService(android.os.PowerManager::class.java)?.isInteractive == true,
    )

    private fun watchNetwork() {
        val cm = getSystemService(ConnectivityManager::class.java) ?: run { online.value = true; return }
        val cb = object : ConnectivityManager.NetworkCallback() {
            private var current: Network? = null
            override fun onAvailable(network: Network) {
                if (network != current) { current = network; netGen.value++ }
                online.value = true
            }
            override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
                online.value = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            }
            override fun onLost(network: Network) {
                if (network == current) current = null
                online.value = false
            }
        }
        if (runCatching { cm.registerDefaultNetworkCallback(cb) }.isSuccess) callback = cb else online.value = true
    }

    /**
     * Every network, VPNs included (PROTOCOL 20.4): the Tailscale VPN or Wi-Fi network coming or going drops the
     * remembered transports and re-evaluates them at once (debounced), and the warm link with them.
     */
    private fun watchAllNetworks() {
        val cm = getSystemService(ConnectivityManager::class.java) ?: return
        val req = NetworkRequest.Builder()
            .removeCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .removeCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .build()
        val since = android.os.SystemClock.elapsedRealtime()
        val cb = object : ConnectivityManager.NetworkCallback() {
            // The networks already up are announced right after registering: the service's first refresh covers them.
            private fun changed() { if (android.os.SystemClock.elapsedRealtime() - since > NET_SETTLE_MS * 2) networkChanged() }
            override fun onAvailable(network: Network) = changed()
            override fun onLost(network: Network) = changed()
        }
        if (runCatching { cm.registerNetworkCallback(req, cb) }.isSuccess) {
            anyNetCallback = cb
            hearsNetworkChanges = true
        }
    }

    private fun networkChanged() {
        synchronized(this) {
            netChangeJob?.cancel()
            netChangeJob = scope.launch {
                delay(NET_SETTLE_MS)
                OrbitRepository.get(this@OrbitService).onNetworkChanged()
                // ---- Smart triggers (PROTOCOL 26) ---- Wi-Fi came / went: home now, or away after 2 min
                runCatching { dev.orbit.app.rules.HomeAway.evaluate(this@OrbitService) }
                // ---- end Smart triggers ----
                // Left the Wi-Fi an accessory disconnected on: check it now, not at the next poll (PROTOCOL 12)
                runCatching { dev.orbit.app.find.LastSeen.onNetworkChanged(this@OrbitService) }
                dev.orbit.app.phonelink.PhoneHost.get(this@OrbitService).kick()
                    if (Parked.BT_DATA_TRANSPORT) warm.kick()
            }
        }
    }

    @Synchronized
    private fun holdLive(on: Boolean) {
        if (on == holdingLive) return
        holdingLive = on
        val repo = OrbitRepository.get(this)
        if (on) repo.startLive() else repo.stopLive()
    }

    private suspend fun updateBtReady() {
        val s = OrbitSettings.get(this).snapshot()
        btReady.value = s.btEnabled && s.agents.any { it.links.btAddr != null } && OrbitRepository.get(this).links.bt.available()
    }

    /**
     * Says plainly what Orbit is doing in the background: which PC it is connected to, what it listens for, and which
     * optional modules share something from this phone.
     */
    private fun notification(): Notification {
        val st = OrbitRepository.cachedState(this)
        val sub = when {
            !reachable.value -> "Waiting for a network to reach your PCs"
            homeName != null -> "Connected to $homeName"
            else -> "Connecting to your PC…"
        }
        val (callsOn, notifOn) = doing
        val does = buildList {
            add("Listening for rings, links, files and clipboard you send from your own devices")
            if (callsOn) add("Sharing this phone's calls and texts with your PCs")
            if (dev.orbit.app.phonelink.PhoneHost.get(this@OrbitService).listening.value.isNotEmpty()) add("Reachable by your paired phones")
            if (notifOn) add("Mirroring this phone's notifications to your PCs")
            if (holdingLive) add("Showing what your other devices play")
        }
        return Notifier.builder(this, Notifier.CH_SERVICE)
            .setContentTitle(if (st.totalCount > 0) "Orbithread · " + Format.onlineSummary(st.onlineCount, st.totalCount) else "Orbithread")
            .setContentText(sub)
            .setStyle(NotificationCompat.BigTextStyle().bigText(sub + "\n" + does.joinToString("\n")))
            .setOngoing(true)
            .setShowWhen(false)
            .setSilent(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setContentIntent(Notifier.openApp(this))
            .addAction(
                R.drawable.ic_clipboard, "Send clipboard",
                PendingIntent.getActivity(this, 1, ClipboardActivity.intent(this), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT),
            )
            .build()
    }

    /**
     * specialUse only (the inbox long poll, see the manifest's PROPERTY_SPECIAL_USE_FGS_SUBTYPE). The v2 connectedDevice
     * type for warm Bluetooth links is gone with the parked Bluetooth data transport.
     */
    private fun goForeground() {
        val types = if (Build.VERSION.SDK_INT >= 34) listOf(ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE) else listOf(0)
        for (type in types) {
            if (runCatching { ServiceCompat.startForeground(this, Notifier.ID_SERVICE, notification(), type) }.isSuccess) return
        }
        stopSelf() // not allowed right now (background start); WorkManager stays as the fallback
    }

    private fun updateNotification() = Notifier.post(this, null, Notifier.ID_SERVICE, notification())

    companion object {
        private const val REPORT_MS = 5 * 60_000L
        private const val MIN_BACKOFF = 5_000L
        private const val MAX_BACKOFF = 60_000L
        private const val CONNECT_TIMEOUT = 5000
        /** Network callbacks come in bursts (VPN + underlying network): act once they settle. */
        private const val NET_SETTLE_MS = 1_000L
        private val starter = CoroutineScope(SupervisorJob() + Dispatchers.IO)

        /** The service runs with its network callback: network changes reach LastSeen.onNetworkChanged at once. */
        @Volatile var hearsNetworkChanges = false
            private set

        /** Starts the service when "Run in background" is on (no-op if Android forbids a start from the background). */
        suspend fun ensureRunningNow(context: Context) {
            val app = context.applicationContext
            if (dev.orbit.shared.OrbitOff.off) return // Turn Orbit off: nothing starts it (boot, widgets, the app)
            if (!dev.orbit.shared.OrbitOff.mayStart(OrbitSettings.get(app).snapshot().runInBackground)) return
            runCatching { ContextCompat.startForegroundService(app, Intent(app, OrbitService::class.java)) }
        }

        fun ensureRunning(context: Context) {
            val app = context.applicationContext
            starter.launch { ensureRunningNow(app) }
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, OrbitService::class.java))
        }
    }
}

/** BOOT_COMPLETED / MY_PACKAGE_REPLACED → background service (+ the WorkManager fallback). */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        if (OrbitPower.isOff(context)) return // Turn Orbit off: stays off over a reboot and an update
        val app = context.applicationContext
        SyncWorker.schedule(app)
        val pending = goAsync()
        CoroutineScope(Dispatchers.IO).launch {
            try { OrbitService.ensureRunningNow(app) } finally { pending.finish() }
        }
    }
}
