// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.phonelink

import android.content.Context
import android.net.ConnectivityManager
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.util.Log
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.data.SecretBox
import dev.orbit.app.find.AccessoryRinger
import dev.orbit.app.find.Locator
import dev.orbit.app.media.PhoneMedia
import dev.orbit.app.msg.MessageHandler
import dev.orbit.app.rules.HomeAway
import dev.orbit.app.sync.BatteryCollector
import dev.orbit.app.sync.NetworkCollector
import dev.orbit.shared.ActionRequest
import dev.orbit.shared.ActionResult
import dev.orbit.shared.Actions
import dev.orbit.shared.Decision
import dev.orbit.shared.Device
import dev.orbit.shared.HomeWifi
import dev.orbit.shared.HttpError
import dev.orbit.shared.Kinds
import dev.orbit.shared.Lan
import dev.orbit.shared.Location
import dev.orbit.shared.MiniHttpServer
import dev.orbit.shared.Msg
import dev.orbit.shared.PHONE_NSD_TYPE
import dev.orbit.shared.PHONE_PORT
import dev.orbit.shared.PairCodeBook
import dev.orbit.shared.PhoneActions
import dev.orbit.shared.PhoneLan
import dev.orbit.shared.PhoneApi
import dev.orbit.shared.PhoneScope
import dev.orbit.shared.PhoneBackend
import dev.orbit.shared.PhoneCaps
import dev.orbit.shared.PhonePairInfo
import dev.orbit.shared.PhonePairRequest
import dev.orbit.shared.PhonePairResponse
import dev.orbit.shared.PhonePeer
import dev.orbit.shared.PhonePerm
import dev.orbit.shared.PhoneTrust
import dev.orbit.shared.Rules
import dev.orbit.shared.Status
import dev.orbit.shared.Tailnet
import dev.orbit.shared.Times
import dev.orbit.shared.Tokens
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import java.net.Inet4Address
import java.net.InetAddress

/**
 * This phone's side of the phone link (PHONE-LINK 1): the HTTPS server other paired phones talk to. Runs **only while
 * Orbit's foreground service runs** ([start] / [stop] from OrbitService), and only listens while a phone is paired or
 * a pairing code is shown — on the Tailscale address (tailnet peers only) and, with the Home network switch on and the
 * phone on a home Wi-Fi, or while pairing, on the Wi-Fi address (private peers only), advertised there as
 * `_orbit._tcp` ([PhoneLan]). TLS 1.3 with a Keystore key
 * ([PhoneTls]). Implements [PhoneBackend] for [PhoneApi], which does auth, limits and trust.
 */
class PhoneHost private constructor(private val app: Context) : PhoneBackend {
    private val store = PhoneStore.get(app)
    private val settings = OrbitSettings.get(app)
    val api = PhoneApi(this)
    private val server = MiniHttpServer(api::handle, log = { Log.i(TAG, it) })

    @Volatile private var id: String = ""
    @Volatile private var name: String = ""
    @Volatile private var lanSwitch = false
    @Volatile private var homeWifi = emptyList<HomeWifi>()
    @Volatile private var running = false
    private var scope: CoroutineScope? = null
    private var jobs = emptyList<Job>()
    @Volatile private var tsAddr: InetAddress? = null
    @Volatile private var lanAddr: InetAddress? = null
    @Volatile private var sharedFix: Pair<Long, Location>? = null
    private val kicks = MutableStateFlow(0)

    private val _pairing = MutableStateFlow<PhonePairInfo?>(null)
    /** The code shown on this phone right now ("Pair a phone"), null when none. */
    val pairing: StateFlow<PhonePairInfo?> = _pairing.asStateFlow()

    private val _paired = MutableSharedFlow<String>(extraBufferCapacity = 4)
    /** Name of a phone that just paired with the code shown here. */
    val paired: SharedFlow<String> = _paired.asSharedFlow()

    private val _listening = MutableStateFlow<List<String>>(emptyList())
    /** Addresses the server listens on (Settings shows them). */
    val listening: StateFlow<List<String>> = _listening.asStateFlow()

    val isRunning: Boolean get() = running

    /**
     * Debug builds only (src/debug PhoneLinkDebug): also listen on loopback so two emulators can reach each other through
     * the host's `adb forward`. Every read is behind [dev.orbit.app.BuildConfig.DEBUG]; release builds never listen there.
     */
    @Volatile var debugLoopback = false
    private val loopback: InetAddress? get() = InetAddress.getByName("127.0.0.1").takeIf { dev.orbit.app.BuildConfig.DEBUG && debugLoopback }

    override val selfId: String get() = id
    override val selfName: String get() = name
    override val version: String? by lazy {
        @Suppress("DEPRECATION")
        runCatching { app.packageManager.getPackageInfo(app.packageName, 0).versionName }.getOrNull()
    }

    /** Called by OrbitService.onCreate. */
    @Synchronized
    fun start(scope: CoroutineScope) {
        if (running) return
        running = true
        this.scope = scope
        PhoneControls.onChange = { api.publishDevices() }
        jobs = listOf(
            scope.launch {
                id = settings.phoneId()
                settings.data.map { Triple(it.phoneName, it.lanEnabled, it.homeWifi.entries) }.distinctUntilChanged().collect { (n, lan, home) ->
                    name = n; lanSwitch = lan; homeWifi = home; kick()
                }
            },
            scope.launch {
                combine(store.data.map { it.phones.size }.distinctUntilChanged(), _pairing, kicks) { _, _, _ -> }.collect { rebind() }
            },
            scope.launch { while (true) { delay(REBIND_MS); rebind() } },
            scope.launch { watchState() },
        )
    }

    /** Called by OrbitService.onDestroy: nothing listens any more. */
    @Synchronized
    fun stop() {
        running = false
        jobs.forEach { it.cancel() }
        jobs = emptyList()
        server.close()
        api.hub.closeAll()
        unregisterNsd()
        tsAddr = null; lanAddr = null
        _listening.value = emptyList()
        _pairing.value = null
        api.codes.cancel()
    }

    /** A network came or went (OrbitService): rebind at once. */
    fun kick() { kicks.value++ }

    /**
     * "Pair a phone": issues a 5-minute one-time code and the QR contents. Null with the reason when this phone can't be
     * reached (no Tailscale and not on Wi-Fi, Android < 10, service not running).
     */
    suspend fun startPairing(): Pair<PhonePairInfo?, String?> {
        if (!PhoneTls.supported) return null to "Phone pairing needs Android 10 or newer"
        if (!running) return null to "Turn on Settings → General → Run in background first"
        id = settings.phoneId()
        name = settings.snapshot().phoneName
        val issued = api.codes.issue()
        val ts = NetworkCollector.tailscaleIp(app).orEmpty()
        val lan = lanAddress()?.hostAddress?.takeIf { Lan.isPrivateLiteral(it) }
        if (ts.isEmpty() && lan == null) {
            api.codes.cancel()
            return null to "Join your home Wi-Fi to pair a phone"
        }
        val info = PhonePairInfo(id, name, ts, listOfNotNull(lan), PHONE_PORT, PhoneTls.pin(id), issued.code)
        _pairing.value = info
        rebind()
        scope?.launch {
            delay(issued.expiresAt - System.currentTimeMillis())
            if (_pairing.value?.code == issued.code) stopPairing()
        }
        return info to null
    }

    fun stopPairing() {
        api.codes.cancel()
        _pairing.value = null
    }

    fun pairingExpiresAt(): Long? = api.codes.current()?.expiresAt

    // --- binding ---

    private fun lanAddress(): InetAddress? {
        val net = NetworkCollector.lanNetwork(app)?.first ?: return null
        val lp = runCatching { app.getSystemService(ConnectivityManager::class.java)?.getLinkProperties(net) }.getOrNull() ?: return null
        return lp.linkAddresses.map { it.address }.firstOrNull { it is Inet4Address && Lan.isPrivate(it) && !Tailnet.isTailnet(it) }
    }

    @Synchronized
    private fun rebind() {
        if (!running || !PhoneTls.supported) return
        val want = store.value.phones.isNotEmpty() || _pairing.value != null
        val ts = if (want) NetworkCollector.tailscaleIp(app)?.let { runCatching { InetAddress.getByName(it) }.getOrNull() } else null
        // The Wi-Fi only at home (or while pairing): elsewhere nothing listens or advertises there.
        val atHome = Rules.atHome(homeWifi, listOfNotNull(HomeAway.currentPrint(app)))
        val lan = if (want && PhoneLan.listen(lanSwitch, atHome, pairing = _pairing.value != null)) lanAddress() else null
        tsAddr = ts; lanAddr = lan
        val addrs = listOfNotNull(ts, lan, loopback.takeIf { want })
        if (addrs.isEmpty() || id.isEmpty()) {
            if (server.boundAddresses.isNotEmpty()) server.close()
            unregisterNsd()
            _listening.value = emptyList()
            return
        }
        server.bind(addrs, PHONE_PORT, { a, p -> PhoneTls.serverSocket(id, a, p) }) { local, remote ->
            when (local) {
                null -> false
                tsAddr -> Tailnet.isTailnet(remote)
                lanAddr -> Lan.isPrivate(remote) && !Tailnet.isTailnet(remote)
                loopback -> remote.isLoopbackAddress
                else -> false
            }
        }
        _listening.value = server.boundAddresses.mapNotNull { it.hostAddress }
        if (lan != null && lan in server.boundAddresses) registerNsd() else unregisterNsd()
    }

    // --- NSD (_orbit._tcp) on the home network ---

    private var nsdListener: NsdManager.RegistrationListener? = null

    @Synchronized
    private fun registerNsd() {
        if (nsdListener != null) return
        val nsd = app.getSystemService(NsdManager::class.java) ?: return
        val info = NsdServiceInfo().apply {
            serviceName = "Orbit-" + Tokens.hash(id).take(8)
            serviceType = PHONE_NSD_TYPE
            port = PHONE_PORT
            setAttribute("id", id)
            setAttribute("v", "1")
        }
        val l = object : NsdManager.RegistrationListener {
            override fun onServiceRegistered(info: NsdServiceInfo) = Unit
            override fun onRegistrationFailed(info: NsdServiceInfo, code: Int) { synchronized(this@PhoneHost) { if (nsdListener === this) nsdListener = null } }
            override fun onServiceUnregistered(info: NsdServiceInfo) = Unit
            override fun onUnregistrationFailed(info: NsdServiceInfo, code: Int) = Unit
        }
        if (runCatching { nsd.registerService(info, NsdManager.PROTOCOL_DNS_SD, l) }.isSuccess) nsdListener = l
    }

    @Synchronized
    private fun unregisterNsd() {
        val l = nsdListener ?: return
        nsdListener = null
        runCatching { app.getSystemService(NsdManager::class.java)?.unregisterService(l) }
    }

    // --- live state for the event streams ---

    /** While someone watches (an event stream is open), publish `devices` when what they see changes. */
    private suspend fun watchState() {
        var last: Int? = null
        while (true) {
            delay(if (api.hub.count > 0) WATCH_MS else IDLE_MS)
            if (api.hub.count == 0) { last = null; continue }
            if (store.value.shareLocation) refreshSharedFix()
            val fp = listOf(PhoneControls.dnd(app), dev.orbit.app.sync.DeviceSync.dndSyncOn, BatteryCollector.read(app),
                sharedFix?.second, ownAccessories().map { it.id to it.connected }).hashCode()
            if (last != null && fp != last) api.publishDevices()
            last = fp
        }
    }

    private suspend fun refreshSharedFix() {
        val now = System.currentTimeMillis()
        if (sharedFix?.let { now - it.first < 60_000 } == true) return
        Locator.last(app)?.let { sharedFix = now to it }
    }

    private fun ownAccessories(): List<Device> {
        val st = OrbitRepository.cachedState(app)
        return st.devices.filter { it.parentId == id && it.source == "accessory" }
    }

    // --- PhoneBackend ---

    override fun peerByHash(hash: String): PhonePeer? =
        store.value.phones.firstOrNull { Tokens.sameHash(it.inHash, hash) }?.let { PhonePeer(it.id, it.name, it.trust) }

    override fun peers(): List<PhonePeer> = store.value.phones.map { PhonePeer(it.id, it.name, it.trust) }

    /**
     * [peer]'s view: status only. No actions and no control caps (PhoneScope: one phone never controls another); "send"
     * when [peer] may share with this phone; location only with full trust and "Share location with my phones" on.
     */
    private fun selfDevice(peer: PhonePeer): Device {
        val d = store.value
        val caps = listOf(PhoneCaps.SEND).filter { PhoneTrust.decide(peer.trust, PhonePerm.SHARE, true) != Decision.DENY }
        val seeLocation = PhoneTrust.decide(peer.trust, PhonePerm.LOCATION, true) == Decision.ALLOW
        val loc = if (!seeLocation) null else sharedFix?.second?.takeIf { d.shareLocation && fresh(it) }
        val now = Times.now()
        val kind = if (app.resources.configuration.smallestScreenWidthDp >= 600) Kinds.TABLET else Kinds.PHONE
        return Device(
            id = id, name = name, kind = kind, os = "android", source = "self", online = true, lastSeen = now,
            battery = BatteryCollector.read(app), network = runCatching { NetworkCollector.read(app, false) }.getOrNull(),
            actions = emptyList(), updatedAt = now, location = loc,
            caps = caps.ifEmpty { listOf(PhoneScope.NO_CAPS) },
            // With "Sync Do Not Disturb" on (SYNC §4: every device shows each one's DND state), read-only here.
            dnd = if (dev.orbit.app.sync.DeviceSync.dndSyncOn) PhoneControls.dnd(app) else null,
        )
    }

    private fun fresh(l: Location): Boolean = (Times.parse(l.time)?.toEpochMilli() ?: 0L) > System.currentTimeMillis() - 30 * 60_000L

    override fun devices(peer: PhonePeer): List<Device> =
        listOf(selfDevice(peer)) + ownAccessories().map { it.copy(location = null) }

    override fun status(peer: PhonePeer): Status {
        val d = selfDevice(peer)
        return Status(id = id, name = name, kind = d.kind, os = "android", version = version, battery = d.battery, network = d.network,
            actions = d.actions, location = d.location, time = Times.now(), volume = d.volume, media = d.media,
            soundMode = d.soundMode, dnd = d.dnd, torch = d.torch, caps = d.caps, dndSettable = d.dndSettable)
    }

    override fun owns(deviceId: String): Boolean = deviceId == id || ownAccessories().any { it.id == deviceId }

    override fun consent(peer: PhonePeer, what: String): Boolean = runBlocking(Dispatchers.IO) { PhoneConsent.ask(app, peer.name, what) }

    override fun msg(peer: PhonePeer, m: Msg) {
        val s = scope ?: return
        s.launch { runCatching { MessageHandler.handle(app, listOf(m), direct = true) } }
    }

    // PROTOCOL 31.4: "Receive screenshots" off → the sending phone hears 409 "Off on <phone>" at once (no prompt).
    override fun refusal(peer: PhonePeer, m: Msg): HttpError? {
        if (m.type != dev.orbit.shared.Msgs.PHONE_SHOT) return null
        val s = runBlocking(Dispatchers.IO) { settings.snapshot() }
        return if (s.receivePcShots) null else HttpError(409, dev.orbit.shared.PcShots.offText(s.phoneName))
    }

    // The file of a `phone_shot` the user already allowed ("ask" trust) doesn't ask a second time.
    override fun preApproved(peer: PhonePeer, m: Msg): Boolean =
        m.type == dev.orbit.shared.Msgs.SHARE && dev.orbit.app.medialink.PcShotSaver.expectsFromPhone(peer.id, m)

    override fun pair(req: PhonePairRequest, remoteIp: String): PhonePairResponse {
        // A phone taking a paired PC's id would be named and trusted as that PC wherever a lookup goes by id.
        if (runBlocking(Dispatchers.IO) { settings.snapshot() }.agent(req.id) != null) throw HttpError(400, "Bad id")
        val mine = Tokens.newToken()
        val sealed = SecretBox.seal(req.token) ?: throw HttpError(500, "This phone can't save the pairing securely")
        val lan = listOfNotNull(req.lanIp?.takeIf { Lan.isPrivateLiteral(it) }, remoteIp.takeIf { Lan.isPrivateLiteral(it) }).distinct()
        val old = store.value.phone(req.id)
        store.upsert(PairedPhone(
            id = req.id, name = req.name, pin = req.pin, outToken = sealed, inHash = Tokens.hash(mine),
            tsIp = req.tsIp?.takeIf { Tailnet.isTailscaleIpv4(it) } ?: remoteIp.takeIf { Tailnet.isTailscaleIpv4(it) }.orEmpty(),
            lanIps = lan, port = req.port, trust = old?.trust ?: PhoneTrust.FULL, pairedAt = Times.now(),
            leftBehind = old?.leftBehind ?: true,
        ))
        api.hub.closeAll(req.id) // a re-pairing: streams on the old token end
        _pairing.value = null
        _paired.tryEmit(req.name)
        scope?.launch { runCatching { OrbitRepository.get(app).refresh(manual = true) } }
        return PhonePairResponse(mine, id, name)
    }

    /** A paired phone was removed here: its streams end at once. */
    fun forget(phoneId: String) = api.hub.closeAll(phoneId)

    companion object {
        private const val TAG = "OrbitPhoneLink"
        private const val REBIND_MS = 30_000L
        private const val WATCH_MS = 2_000L
        private const val IDLE_MS = 5_000L

        @android.annotation.SuppressLint("StaticFieldLeak") // holds the application context only
        @Volatile private var instance: PhoneHost? = null
        fun get(context: Context): PhoneHost = instance ?: synchronized(this) {
            instance ?: PhoneHost(context.applicationContext).also { instance = it }
        }
    }
}
