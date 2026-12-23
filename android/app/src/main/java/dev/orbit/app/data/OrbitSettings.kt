// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.data

import android.content.Context
import android.os.Build
import android.provider.Settings
import androidx.datastore.core.DataStore
import androidx.datastore.core.handlers.ReplaceFileCorruptionHandler
import androidx.datastore.preferences.core.MutablePreferences
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.emptyPreferences
import androidx.datastore.preferences.core.intPreferencesKey
import androidx.datastore.preferences.core.longPreferencesKey
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.core.stringSetPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import dev.orbit.shared.HomeNet
import dev.orbit.shared.Alerts
import dev.orbit.shared.Location
import dev.orbit.shared.DEFAULT_PORT
import dev.orbit.shared.LeftBehindStyle
import dev.orbit.shared.Modules
import dev.orbit.shared.Parked
import dev.orbit.shared.PeerLinks
import dev.orbit.shared.Usage
import dev.orbit.shared.UsageStat
import dev.orbit.shared.decodeJsonOrNull
import dev.orbit.shared.encodeJson
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.catch
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.serialization.Serializable
import java.io.IOException
import java.security.SecureRandom

/**
 * A PC this phone paired with (PROTOCOL 19.2): QR or address + one-time code, always after the user confirmed.
 * Only these hosts are ever contacted; other agents' device lists never add or change entries. [token] is this
 * phone's token for the agent, sealed with [SecretBox] (Android Keystore AES-GCM). [host] is its Tailscale address
 * (empty when paired over the home network); [links] = home network / Bluetooth details (PROTOCOL 20.3).
 */
@Serializable
data class AgentEntry(
    val id: String,
    val name: String,
    val host: String,
    val port: Int = DEFAULT_PORT,
    val token: String? = null,
    val pairedAt: String? = null,
    val links: PeerLinks = PeerLinks(),
)

/** User-added "other device" (id "x:<hex>"), probed by TCP like the agent's manual devices. */
@Serializable
data class ExtraDevice(val id: String, val name: String, val host: String, val kind: String = "other")

/**
 * What the phone remembers about one of its accessories (PROTOCOL 12): where/when it last disconnected and whether
 * the user muted its left-behind alert ("They're with me", until the next connect). [disconnectedAt] epoch ms.
 */
@Serializable
data class AccessoryMemo(
    val name: String = "",
    val kind: String = "other",
    val location: Location? = null,
    val lastConnected: String? = null,
    val disconnectedAt: Long? = null,
    val muted: Boolean = false,
    /** Wi-Fi access point (BSSID) the phone was on at the disconnect: still on it = not left (no fix needed). */
    val wifi: String? = null,
    /** That Wi-Fi network's fingerprint (no permission needed) and name (with location), for "Left home Wi-Fi". */
    val wifiPrint: dev.orbit.shared.WifiPrint? = null,
    val ssid: String? = null,
    /** Epoch ms of the left-behind alert raised for this disconnect: no second one until the next disconnect. */
    val alertedAt: Long? = null,
)

data class SettingsData(
    /** Paired agents (entries without a token — pre-v2 installs — are dropped: pair again). */
    val agents: List<AgentEntry> = emptyList(),
    val phoneId: String = "",
    val phoneName: String = "",
    val reportEnabled: Boolean = true,
    /** Ordered; empty = all non-hidden devices. */
    val widgetDeviceIds: List<String> = emptyList(),
    /** Phone-local hides. */
    val hiddenIds: Set<String> = emptySet(),
    val extraDevices: List<ExtraDevice> = emptyList(),
    /** bt:<MAC> ids to show; empty = every connected device that reports battery. */
    val shownBluetooth: Set<String> = emptySet(),
    /** appWidgetId → deviceId of each ControlWidget instance. */
    val controlWidgets: Map<Int, String> = emptyMap(),
    val showSsid: Boolean = false,
    // --- v1.1 (PROTOCOL 11/12) ---
    /** Foreground service with the inbox long poll ("Run in background"). */
    val runInBackground: Boolean = true,
    val sendNotifications: Boolean = true,
    val showOtherNotifications: Boolean = true,
    /** "Notifications from other devices: In Orbit only" (PROTOCOL 33): kept in Orbit's list, not posted. */
    val otherNotificationsInOrbit: Boolean = false,
    /** Allowed to pop up in In Orbit only: packages or app names ([dev.orbit.shared.OtherDevicePopups.key]). */
    val popupApps: Set<String> = emptySet(),
    /** Package names never sent by the notification listener. */
    val excludedApps: Set<String> = emptySet(),
    val pauseOnCall: Boolean = false,
    val lowBatteryAlerts: Boolean = true,
    val fullChargeAlerts: Boolean = false,
    /** Accessory id (bt:…) → left-behind alert on/off; missing = default by kind ([Alerts.LEFT_BEHIND_KINDS]). */
    val leftBehind: Map<String, Boolean> = emptyMap(),
    /** Accessory id → last-seen memo. */
    val memos: Map<String, AccessoryMemo> = emptyMap(),
    // --- v1.2 (PROTOCOL 14) ---
    /** "Share calls & SMS with my devices". */
    val shareTelephony: Boolean = true,
    // --- v1.3 (PROTOCOL 15) ---
    /** Automatic clipboard sync (incoming always; outgoing while Orbit is visible). */
    val clipboardSync: Boolean = true,
    /** Removed in v3 (the READ_LOGS + overlay background reader is gone); always false. */
    val clipboardBackground: Boolean = false,
    /** "Lock Orbit": biometric / device credential on open. */
    val appLock: Boolean = false,
    /** "Also for power actions & screen control". */
    val lockActions: Boolean = false,
    // --- v1.4 (PROTOCOL 16) ---
    /** Device id → charge limit 50..100 % ("Unplug …" notification); missing = off. */
    val chargeLimits: Map<String, Int> = emptyMap(),
    // --- Security v2 (PROTOCOL 19) ---
    /** "Forward one-time codes": off → codes in forwarded SMS / notifications are redacted. */
    val forwardOtp: Boolean = false,
    /** "Replies from PCs" (PROTOCOL 47): paired PCs may reply to and press the buttons of this phone's notifications. */
    val notifActions: Boolean = true,
    // --- v2 UX (DESIGN "fast day-to-day use") ---
    /** Quick buttons (Quick ids, in order); null = never edited → the defaults follow the devices. */
    val quickPins: List<String>? = null,
    /** deviceId → actions pinned to its card ("Pin action"), in order. */
    val cardPins: Map<String, List<String>> = emptyMap(),
    /** "deviceId|action" → usage: ranks the card actions and picks the main PC. */
    val usage: Map<String, UsageStat> = emptyMap(),
    /** Smart defaults: last share / file target (device id or "*"). */
    val lastShareTarget: String? = null,
    /** Smart defaults: phone to call from (another phone's id); null = this phone. */
    val lastCallFrom: String? = null,
    /** First-run steps finished (existing installs with paired PCs count as done). */
    val onboardingDone: Boolean = false,
    /** Epoch ms of the last visit to Messages (unread strip). */
    val inboxSeenAt: Long = 0,
    // --- v2.2 connections (PROTOCOL 20.4) ---
    /**
     * "Home network": reach PCs over the LAN (HTTPS, pinned key), first when at home (HOMEFIRST). On by default, also
     * for updates that never touched it ([HomeNet.on]); turning it off is kept.
     */
    val lanEnabled: Boolean = HomeNet.DEFAULT_ON,
    /**
     * "Bluetooth": reach bonded PCs over RFCOMM when neither Tailscale nor the home network answers. On by default
     * once Nearby devices is allowed ([OrbitSettings.enableBtByDefault]); an explicit choice ([btUserSet]) wins.
     */
    val btEnabled: Boolean = false,
    /** The user chose the Bluetooth switch (or dismissed the Home offer); the default no longer applies. */
    val btUserSet: Boolean = false,
    // --- v3 modules (docs/REDESIGN.md §3) ---
    /**
     * Modules switched on ([Modules] ids). [shareTelephony] / [sendNotifications] above already include their module:
     * they read false while the module is off.
     */
    val modules: Set<String> = Modules.enabled(emptyMap()),
    // --- v3.1 cross-device sync (docs/SYNC.md §1) ---
    /** "Sync media": start playing anywhere → everything else pauses. Mirrors the PCs' `sync.media`. */
    val syncMedia: Boolean = false,
    /** "Sync Do Not Disturb": DND on/off on any device → all follow. Mirrors `sync.dnd`. */
    val syncDnd: Boolean = false,
    /** Epoch ms of the newest `sync_settings` applied here (newest `at` wins); 0 = never set. */
    val syncAt: Long = 0,
    /** "Show other devices' media": the ongoing media notification (phone-local). */
    val showOtherMedia: Boolean = true,
    /** Epoch ms until which that notification is snoozed; 0 = not snoozed. */
    val otherMediaSnoozeUntil: Long = 0,
    // ---- Smart triggers (PROTOCOL 26) ----
    /** "Left-behind alerts" master switch (paired PCs' smart triggers may switch it); off = no accessory/phone alerts. */
    val leftBehindAll: Boolean = true,
    /** How a left-behind alert beeps and vibrates here, and for how long (Settings → Automations). */
    val leftBehindStyle: LeftBehindStyle = LeftBehindStyle(),
    /** Home Wi-Fi networks (fingerprints, no SSID needed), at most [dev.orbit.shared.Rules.MAX_HOME_WIFI]. */
    val homeWifi: dev.orbit.shared.HomeWifiSet = dev.orbit.shared.HomeWifiSet(),
    /** Last home / away decision (+ pending-away deadline, not-yet-sent flag). */
    val homePresence: dev.orbit.shared.HomePresence = dev.orbit.shared.HomePresence(),
    // ---- end Smart triggers ----
    // --- calendar (PROTOCOL 25.1) ---
    /** "Show my calendar on my PCs" (25.1): off by default; needs READ_CALENDAR. */
    val calendarSync: Boolean = false,
    /** An answered agent call is read aloud, and "yes, send" sends a spoken answer (PROTOCOL 40.1). */
    val readAgentCalls: Boolean = true,
    // --- end calendar ---
    // --- phone ↔ PC media (PROTOCOL 29) ---
    /** "Always allow <PC>" for a PC-started mic / camera link: [dev.orbit.shared.MediaLinks.allowKey] entries. */
    val mediaAllow: Set<String> = emptySet(),
    /**
     * "Mute <PC> speakers while listening" is off for these PC ids (the user's choice, or that PC's capture went silent
     * when muted, LinkService). Default (not listed) = mute, so the sound isn't heard twice.
     */
    val listenNoMute: Set<String> = emptySet(),
    /** "Mute this phone while playing on PC speakers" is off (the user's choice, or muting silenced the capture). */
    val speakersKeepPhone: Boolean = false,
    /**
     * "Send new screenshots to" (PROTOCOL 31.4): [dev.orbit.shared.ShotTargets] keys (`pc:<id>` / `phone:<id>`); empty =
     * off (the default). PCs no longer paired are left out here; linked phones are checked where it is used.
     */
    val shotTargets: List<String> = emptyList(),
    /** Nobody ever picked [shotTargets]: new screenshots go to every paired PC and phone. */
    val shotsEverywhere: Boolean = false,
    /** PROTOCOL 45: the paired PCs whose dashboard may browse this phone's photos: every one (Files and photos), unless an older version stored a pick; empty = off. */
    val photoPcs: Set<String> = emptySet(),
    /**
     * PROTOCOL 19.6, [dev.orbit.shared.PcGrants]: the paired PCs that may send texts, make calls and reply to
     * notifications without the phone asking ("Always allow from <PC>"); empty = every PC asks (the default).
     */
    val telGrantPcs: Set<String> = emptySet(),
    /** The paired PCs that may read texts, contacts and call log; null = no list yet (paired before 5.1.1: every PC). */
    val telReadPcs: Set<String>? = null,
    // --- end phone ↔ PC media ---
    // --- PC screenshots (PROTOCOL 31) ---
    /** "Receive screenshots" (31.1/31.4): on by default; off → this phone refuses `pc_shot` / `phone_shot` (409). */
    val receivePcShots: Boolean = true,
    /** The PC the "Screenshot PC" tile grabs (31.2): the last one used, while still paired. */
    val lastShotPc: String? = null,
    // --- end PC screenshots ---
) {
    fun otherMediaSnoozed(nowMs: Long): Boolean = otherMediaSnoozeUntil > nowMs

    // ---- Smart triggers (PROTOCOL 26) ----
    /** Left-behind alert for this accessory actually armed: master switch on and its own toggle on. */
    fun leftBehindActive(accessoryId: String, kind: String?): Boolean = leftBehindAll && leftBehindOn(accessoryId, kind)
    // ---- end Smart triggers ----

    fun moduleOn(id: String): Boolean = id in modules

    fun leftBehindOn(accessoryId: String, kind: String?): Boolean = leftBehind[accessoryId] ?: (kind in Alerts.LEFT_BEHIND_KINDS)

    fun agent(id: String?): AgentEntry? = id?.let { i -> agents.firstOrNull { it.id == i } }
    fun isPaired(id: String?): Boolean = agent(id) != null

    /** [pcId] may send texts, make calls and reply to notifications without the phone asking. */
    fun telGranted(pcId: String?): Boolean = pcId != null && pcId in telGrantPcs
    /** [pcId] may read texts, contacts and call log ([dev.orbit.shared.PcGrants.canRead]). */
    fun telReadable(pcId: String?): Boolean =
        pcId != null && dev.orbit.shared.PcGrants.canRead(shareTelephony, isPaired(pcId), telReadPcs, pcId)

    /** Decrypted token for [agent] (null if it can't be opened → the agent answers 401 → pair again). */
    fun tokenFor(agent: AgentEntry): String? = SecretBox.open(agent.token)
}

private val Context.orbitStore: DataStore<Preferences> by preferencesDataStore(
    name = "orbit",
    corruptionHandler = ReplaceFileCorruptionHandler { emptyPreferences() },
)

/** All phone settings in one DataStore file. Get it with [OrbitSettings.get]. */
class OrbitSettings private constructor(private val app: Context) {
    private val store = app.orbitStore

    val data: Flow<SettingsData> = store.data
        .catch { e -> if (e is IOException) emit(emptyPreferences()) else throw e }
        .map { read(it) }
        .distinctUntilChanged()

    val agents: Flow<List<AgentEntry>> = field { it.agents }
    val phoneName: Flow<String> = field { it.phoneName }
    val reportEnabled: Flow<Boolean> = field { it.reportEnabled }
    val widgetDeviceIds: Flow<List<String>> = field { it.widgetDeviceIds }
    val hiddenIds: Flow<Set<String>> = field { it.hiddenIds }
    val extraDevices: Flow<List<ExtraDevice>> = field { it.extraDevices }
    val shownBluetooth: Flow<Set<String>> = field { it.shownBluetooth }
    val controlWidgets: Flow<Map<Int, String>> = field { it.controlWidgets }
    val showSsid: Flow<Boolean> = field { it.showSsid }

    private suspend fun edit(block: suspend (MutablePreferences) -> Unit) {
        store.edit(block)
    }

    private fun <T> field(get: (SettingsData) -> T): Flow<T> = data.map(get).distinctUntilChanged()

    suspend fun snapshot(): SettingsData = data.first()

    /** Stable phone id ("android-" + 16 hex), created on first use. */
    suspend fun phoneId(): String {
        snapshot().phoneId.takeIf { it.isNotEmpty() }?.let { return it }
        var id = ""
        edit { p -> id = p[PHONE_ID] ?: ("android-" + randomHex(8)).also { p[PHONE_ID] = it } }
        return id
    }

    /** Security v2: forget the shared network key and agents paired with it (they must be paired again). */
    suspend fun migrateV2() = edit { p ->
        if (p.contains(NETWORK_KEY)) p.remove(NETWORK_KEY)
        val raw = decodeJsonOrNull<List<AgentEntry>>(p[AGENTS]).orEmpty()
        val kept = raw.filter { !it.token.isNullOrEmpty() }
        if (kept.size != raw.size) p[AGENTS] = encodeJson(kept)
    }

    /** Inserts or replaces (by id) an agent. */
    suspend fun upsertAgent(entry: AgentEntry) = editAgents { list ->
        if (list.any { it.id == entry.id }) list.map { if (it.id == entry.id) entry else it } else list + entry
    }

    suspend fun removeAgent(id: String) = editAgents { list -> list.filterNot { it.id == id } }

    /** Read-modify-write of one agent's [AgentEntry] (no-op when it is not paired any more). */
    suspend fun editAgent(id: String, transform: (AgentEntry) -> AgentEntry) = editAgents { list ->
        list.map { if (it.id == id) transform(it) else it }
    }

    suspend fun editAgents(transform: (List<AgentEntry>) -> List<AgentEntry>) = edit { p ->
        val cur = decodeJsonOrNull<List<AgentEntry>>(p[AGENTS]).orEmpty()
        val next = transform(cur)
        if (next != cur) p[AGENTS] = encodeJson(next)
    }

    /** null or blank → back to the default (device name). */
    suspend fun setPhoneName(name: String?) = edit {
        if (name.isNullOrBlank()) it.remove(PHONE_NAME) else it[PHONE_NAME] = name.trim()
    }

    suspend fun setReportEnabled(enabled: Boolean) = edit { it[REPORT] = enabled }

    suspend fun setWidgetDeviceIds(ids: List<String>) = edit { it[WIDGET_IDS] = encodeJson(ids.distinct()) }

    suspend fun setHidden(id: String, hidden: Boolean) = edit { p ->
        val cur = p[HIDDEN].orEmpty()
        p[HIDDEN] = if (hidden) cur + id else cur - id
    }

    suspend fun addExtraDevice(name: String, host: String, kind: String = "other"): ExtraDevice {
        val dev = ExtraDevice("x:" + randomHex(4), name.trim(), host.trim(), kind)
        edit { p -> p[EXTRA] = encodeJson(decodeJsonOrNull<List<ExtraDevice>>(p[EXTRA]).orEmpty() + dev) }
        return dev
    }

    suspend fun updateExtraDevice(dev: ExtraDevice) = edit { p ->
        p[EXTRA] = encodeJson(decodeJsonOrNull<List<ExtraDevice>>(p[EXTRA]).orEmpty().map { if (it.id == dev.id) dev else it })
    }

    suspend fun removeExtraDevice(id: String) = edit { p ->
        p[EXTRA] = encodeJson(decodeJsonOrNull<List<ExtraDevice>>(p[EXTRA]).orEmpty().filterNot { it.id == id })
    }

    suspend fun setShownBluetooth(ids: Set<String>) = edit { it[SHOWN_BT] = ids }

    suspend fun setBluetoothShown(id: String, shown: Boolean) = edit { p ->
        val cur = p[SHOWN_BT].orEmpty()
        p[SHOWN_BT] = if (shown) cur + id else cur - id
    }

    /** deviceId null → forget the widget instance (call from onDeleted). */
    suspend fun setControlWidget(appWidgetId: Int, deviceId: String?) = edit { p ->
        val cur = readControl(p[CONTROL])
        val next = if (deviceId == null) cur - appWidgetId else cur + (appWidgetId to deviceId)
        p[CONTROL] = encodeJson(next.mapKeys { it.key.toString() })
    }

    suspend fun setRunInBackground(on: Boolean) = edit { it[RUN_BG] = on }
    suspend fun setSendNotifications(on: Boolean) = edit { it[SEND_NOTIF] = on }
    suspend fun setShowOtherNotifications(on: Boolean) = edit { it[SHOW_NOTIF] = on }
    suspend fun setPopupApp(key: String, allowed: Boolean) = edit { p ->
        val cur = p[POPUP_APPS].orEmpty()
        p[POPUP_APPS] = when {
            !allowed -> cur - key
            key.isBlank() || key.length > dev.orbit.shared.OtherDevicePopups.MAX_KEY || cur.size >= dev.orbit.shared.OtherDevicePopups.MAX_APPS -> cur
            else -> cur + key
        }
    }
    suspend fun setShareTelephony(on: Boolean) = edit { it[SHARE_TEL] = on }
    suspend fun setClipboardSync(on: Boolean) = edit { it[CLIP_SYNC] = on }
    /** The background clipboard reader was removed in v3: this only clears the old flag. */
    @Suppress("UNUSED_PARAMETER")
    suspend fun setClipboardBackground(on: Boolean) = edit { it.remove(CLIP_BG) }
    suspend fun setAppLock(on: Boolean) = edit { it[APP_LOCK] = on }
    suspend fun setLockActions(on: Boolean) = edit { it[LOCK_ACTIONS] = on }
    suspend fun setForwardOtp(on: Boolean) = edit { it[FORWARD_OTP] = on }
    /** [limit] null → off; else clamped to 50..100. */
    suspend fun setChargeLimit(deviceId: String, limit: Int?) = edit { p ->
        val cur = decodeJsonOrNull<Map<String, Int>>(p[CHARGE_LIMITS]).orEmpty()
        p[CHARGE_LIMITS] = encodeJson(if (limit == null) cur - deviceId else cur + (deviceId to limit.coerceIn(50, 100)))
    }
    suspend fun setLowBatteryAlerts(on: Boolean) = edit { it[LOW_BATT] = on }
    suspend fun setFullChargeAlerts(on: Boolean) = edit { it[FULL_CHARGE] = on }
    suspend fun setLeftBehind(accessoryId: String, on: Boolean) = edit { p ->
        p[LEFT_BEHIND] = encodeJson(decodeJsonOrNull<Map<String, Boolean>>(p[LEFT_BEHIND]).orEmpty() + (accessoryId to on))
    }

    /** Read-modify-write of one accessory memo; [transform] gets the current one (or a blank memo). */
    suspend fun editMemo(accessoryId: String, transform: (AccessoryMemo) -> AccessoryMemo) = edit { p ->
        val cur = decodeJsonOrNull<Map<String, AccessoryMemo>>(p[MEMOS]).orEmpty()
        val next = transform(cur[accessoryId] ?: AccessoryMemo())
        if (next != cur[accessoryId]) p[MEMOS] = encodeJson(cur + (accessoryId to next))
    }

    // --- v2 UX ---
    suspend fun setQuickPins(ids: List<String>?) = edit { p ->
        if (ids == null) p.remove(QUICK_PINS) else p[QUICK_PINS] = encodeJson(ids.distinct())
    }
    suspend fun setCardPins(deviceId: String, actions: List<String>) = edit { p ->
        val cur = decodeJsonOrNull<Map<String, List<String>>>(p[CARD_PINS]).orEmpty()
        p[CARD_PINS] = encodeJson(if (actions.isEmpty()) cur - deviceId else cur + (deviceId to actions.distinct()))
    }
    /** One more use of [action] on [deviceId] (user-started actions only). */
    suspend fun recordUsage(deviceId: String, action: String) = edit { p ->
        val cur = decodeJsonOrNull<Map<String, UsageStat>>(p[USAGE]).orEmpty()
        p[USAGE] = encodeJson(Usage.record(cur, Usage.key(deviceId, action), System.currentTimeMillis()))
    }
    suspend fun setLastShareTarget(id: String) = edit { it[LAST_SHARE] = id }
    suspend fun setLastCallFrom(id: String?) = edit { if (id == null) it.remove(LAST_CALL_FROM) else it[LAST_CALL_FROM] = id }
    suspend fun setOnboardingDone(done: Boolean) = edit { it[ONBOARDED] = done }
    suspend fun setInboxSeenAt(at: Long) = edit { it[INBOX_SEEN] = at }
    suspend fun setLanEnabled(on: Boolean) = edit { it[LAN_ON] = on }
    /** The user's own choice (switch, or the Home card's "Turn on"). */
    suspend fun setBtEnabled(on: Boolean) = edit { it[BT_ON] = on }

    /**
     * SYNC §1/§3: stores the sync flags as of [at] (epoch ms) when that is newer than what is stored (newest wins).
     * True when they were applied.
     */
    suspend fun setSyncFlags(media: Boolean, dnd: Boolean, at: Long): Boolean {
        var applied = false
        edit { p ->
            if (at <= (p[SYNC_AT] ?: 0L)) return@edit
            p[SYNC_MEDIA] = media; p[SYNC_DND] = dnd; p[SYNC_AT] = at
            applied = true
        }
        return applied
    }
    /** 0 = resume now. */
    suspend fun setOtherMediaSnooze(untilMs: Long) = edit { if (untilMs <= 0) it.remove(OTHER_MEDIA_SNOOZE) else it[OTHER_MEDIA_SNOOZE] = untilMs }
    // --- calendar (PROTOCOL 25.1) ---
    suspend fun setCalendarSync(on: Boolean) = edit { it[CALENDAR_SYNC] = on }
    suspend fun setReadAgentCalls(on: Boolean) = edit { it[READ_AGENT_CALLS] = on }
    // --- end calendar ---
    // --- phone ↔ PC media (PROTOCOL 29) ---
    suspend fun setMediaAllow(key: String, on: Boolean) = edit { p ->
        val cur = p[MEDIA_ALLOW].orEmpty()
        p[MEDIA_ALLOW] = if (on) cur + key else cur - key
    }
    suspend fun setListenMute(pcId: String, on: Boolean) = edit { p ->
        val cur = p[LISTEN_NO_MUTE].orEmpty()
        p[LISTEN_NO_MUTE] = if (on) cur - pcId else cur + pcId
    }
    suspend fun setSpeakersMutePhone(on: Boolean) = edit { it[SPEAKERS_KEEP_PHONE] = !on }
    /** Forgets every "Always allow" of [pcId] and turns screenshots off when they went to it (unpair). */
    suspend fun forgetMediaFor(pcId: String) = edit { p ->
        p[MEDIA_ALLOW] = p[MEDIA_ALLOW].orEmpty().filterNot { dev.orbit.shared.MediaLinks.allowKeyParts(it)?.first == pcId }.toSet()
        p[LISTEN_NO_MUTE] = p[LISTEN_NO_MUTE].orEmpty() - pcId
        p[PHOTO_PCS]?.let { p[PHOTO_PCS] = it - pcId }
        val targets = shotTargetsOf(p)
        val next = dev.orbit.shared.ShotTargets.without(targets, dev.orbit.shared.ShotTargets.PC, pcId)
        if (next != targets) putShotTargets(p, next)
    }
    /** PROTOCOL 19.6: "Let <PC> send texts, make calls and reply to notifications without asking" on or off. */
    suspend fun setTelGrant(pcId: String, on: Boolean) = edit { p ->
        val cur = p[TEL_GRANT_PCS].orEmpty()
        p[TEL_GRANT_PCS] = if (on) cur + pcId else cur - pcId
    }
    /** "Let <PC> read texts, contacts and call log" on or off; the first change stores the list (5.1.0: every PC). */
    suspend fun setTelRead(pcId: String, on: Boolean) = edit { p ->
        p[TEL_READ_PCS] = dev.orbit.shared.PcGrants.toggle(p[TEL_READ_PCS], agentIds(p), pcId, on)
    }
    /** A PC was just paired ([pairedBefore]: the PCs paired until then); [shareReads] is the choice made while pairing. */
    suspend fun pairedPc(pcId: String, pairedBefore: Collection<String>, shareReads: Boolean) = edit { p ->
        p[TEL_READ_PCS] = dev.orbit.shared.PcGrants.readPcsAfterPairing(p[TEL_READ_PCS], pairedBefore, pcId, shareReads)
    }
    /** Unpair: the PC's grants go (paired again, it asks again and reads nothing until allowed). */
    suspend fun forgetTelFor(pcId: String) = edit { p ->
        p[TEL_GRANT_PCS] = p[TEL_GRANT_PCS].orEmpty() - pcId
        p[TEL_READ_PCS] = (p[TEL_READ_PCS] ?: agentIds(p).toSet()) - pcId
    }
    private fun agentIds(p: Preferences): List<String> = decodeJsonOrNull<List<AgentEntry>>(p[AGENTS]).orEmpty().map { it.id }
    /** A linked phone was unpaired: it is no screenshot target any more. */
    suspend fun forgetShotPhone(phoneId: String) = edit { p ->
        val targets = shotTargetsOf(p)
        val next = dev.orbit.shared.ShotTargets.without(targets, dev.orbit.shared.ShotTargets.PHONE, phoneId)
        if (next != targets) putShotTargets(p, next)
    }
    /** The old single-PC `screenshots_to` becomes the list once (stored, old key dropped). */
    suspend fun migrateShotTargets() = edit { p ->
        if (p[SHOT_TARGETS] == null && p[SCREENSHOTS_TO] != null) putShotTargets(p, shotTargetsOf(p))
        else if (p[SHOT_TARGETS] != null && p[SCREENSHOTS_TO] != null) p.remove(SCREENSHOTS_TO)
    }
    private fun shotTargetsOf(p: Preferences): List<String> =
        dev.orbit.shared.ShotTargets.migrate(p[SHOT_TARGETS]?.let { decodeJsonOrNull<List<String>>(it) ?: emptyList() }, p[SCREENSHOTS_TO])
    private fun putShotTargets(p: MutablePreferences, keys: List<String>) {
        p[SHOT_TARGETS] = encodeJson(dev.orbit.shared.ShotTargets.clean(keys))
        p.remove(SCREENSHOTS_TO)
    }
    /** Files and photos turned on: what was switched off one by one before it was one switch comes on too; picks stay. */
    suspend fun filesAllOn() = edit { p ->
        if (shotTargetsOf(p).isEmpty()) { p.remove(SHOT_TARGETS); p.remove(SCREENSHOTS_TO) }
        if (p[PHOTO_PCS]?.isEmpty() == true) p.remove(PHOTO_PCS)
        p.remove(RECEIVE_PC_SHOTS)
    }
    // PROTOCOL 31: PC screenshots
    suspend fun setLastShotPc(pcId: String) = edit { it[LAST_SHOT_PC] = pcId }
    // --- end phone ↔ PC media ---

    // ---- Smart triggers (PROTOCOL 26) ----
    suspend fun setLeftBehindAll(on: Boolean) = edit { it[LEFT_BEHIND_ALL] = on }
    /** [LeftBehindStyle] values: seconds between beeps / buzzes (0 continuous, -1 off), minutes (0 until answered). */
    suspend fun setLeftBehindSound(sec: Int) = edit { it[LB_SOUND_SEC] = sec }
    suspend fun setLeftBehindVibrate(sec: Int) = edit { it[LB_VIBRATE_SEC] = sec }
    suspend fun setLeftBehindDuration(min: Int) = edit { it[LB_DURATION_MIN] = min }

    /** Read-modify-write of the home Wi-Fi set ([transform] null = unchanged); returns the set now stored. */
    suspend fun editHomeWifi(transform: (dev.orbit.shared.HomeWifiSet) -> dev.orbit.shared.HomeWifiSet?): dev.orbit.shared.HomeWifiSet {
        var out = dev.orbit.shared.HomeWifiSet()
        edit { p ->
            val cur = decodeJsonOrNull<dev.orbit.shared.HomeWifiSet>(p[HOME_WIFI]) ?: dev.orbit.shared.HomeWifiSet()
            val next = transform(cur) ?: cur
            if (next != cur) p[HOME_WIFI] = encodeJson(next)
            out = next
        }
        return out
    }

    /** Read-modify-write of the home / away decision; returns (before, after). */
    suspend fun editHomePresence(
        transform: (dev.orbit.shared.HomePresence) -> dev.orbit.shared.HomePresence,
    ): Pair<dev.orbit.shared.HomePresence, dev.orbit.shared.HomePresence> {
        var out = dev.orbit.shared.HomePresence() to dev.orbit.shared.HomePresence()
        edit { p ->
            val cur = decodeJsonOrNull<dev.orbit.shared.HomePresence>(p[HOME_PRESENCE]) ?: dev.orbit.shared.HomePresence()
            val next = transform(cur)
            if (next != cur) p[HOME_PRESENCE] = encodeJson(next)
            out = cur to next
        }
        return out
    }
    // ---- end Smart triggers ----

    /**
     * Default on: called once Nearby devices is allowed (or Android < 12). No-op when the user ever chose the
     * switch. Never call it without the permission.
     */
    suspend fun enableBtByDefault() = edit { if (it[BT_ON] == null && it[BT_AUTO] != true) it[BT_AUTO] = true }

    /** The Home offer was dismissed: remembered as the user's choice "off". */
    suspend fun declineBtDefault() = edit { if (it[BT_ON] == null) it[BT_ON] = false }

    /**
     * Turns module [id] on or off. Turning Calls / Notifications on also turns their v2 switch back on, so the module
     * works right away (permissions are the caller's: ask for [OrbitRepository.permissionsFor] first).
     */
    suspend fun setModule(id: String, on: Boolean) = edit { p ->
        val key = moduleKey(id) ?: return@edit
        p[key] = on
        if (on && id == Modules.CALLS) p[SHARE_TEL] = true
        if (on && id == Modules.NOTIFICATIONS) p[SEND_NOTIF] = true
    }

    /**
     * v3, once: a module the user had set up in v2 turns on ([Modules.migrate]); a fresh install gets the defaults.
     * [telephonyGranted] / [listenerEnabled]: the phone permissions / notification access as they are now.
     */
    suspend fun migrateModules(telephonyGranted: Boolean, listenerEnabled: Boolean) = edit { p ->
        if (p[MODULES_MIGRATED] == true) return@edit
        val agents = decodeJsonOrNull<List<AgentEntry>>(p[AGENTS]).orEmpty().filter { !it.token.isNullOrEmpty() }
        val legacy = Modules.Legacy(
            paired = agents.isNotEmpty(),
            shareTelephony = p[SHARE_TEL] ?: true,
            telephonyGranted = telephonyGranted,
            sendNotifications = p[SEND_NOTIF] ?: true,
            listenerEnabled = listenerEnabled,
        )
        for ((id, on) in Modules.migrate(legacy)) moduleKey(id)?.let { k -> if (p[k] == null) p[k] = on }
        p.remove(CLIP_BG) // the background clipboard reader is gone
        p[MODULES_MIGRATED] = true
    }

    private fun moduleKey(id: String) = when (id) {
        Modules.CALLS -> MOD_CALLS
        Modules.NOTIFICATIONS -> MOD_NOTIFICATIONS
        Modules.REMOTE -> MOD_REMOTE
        else -> null
    }

    private fun read(p: Preferences): SettingsData {
        val agents = decodeJsonOrNull<List<AgentEntry>>(p[AGENTS]).orEmpty().filter { !it.token.isNullOrEmpty() }
        return read(p, agents)
    }

    private fun read(p: Preferences, agents: List<AgentEntry>): SettingsData {
        val modules = Modules.enabled(Modules.ALL.mapNotNull { id -> moduleKey(id)?.let { k -> p[k]?.let { id to it } } }.toMap())
        return SettingsData(
        agents = agents,
        phoneId = p[PHONE_ID].orEmpty(),
        phoneName = p[PHONE_NAME]?.takeIf { it.isNotBlank() } ?: defaultPhoneName,
        reportEnabled = p[REPORT] ?: true,
        widgetDeviceIds = decodeJsonOrNull<List<String>>(p[WIDGET_IDS]).orEmpty(),
        hiddenIds = p[HIDDEN].orEmpty(),
        extraDevices = decodeJsonOrNull<List<ExtraDevice>>(p[EXTRA]).orEmpty(),
        shownBluetooth = p[SHOWN_BT].orEmpty(),
        controlWidgets = readControl(p[CONTROL]),
        showSsid = p[SHOW_SSID] ?: false,
        runInBackground = p[RUN_BG] ?: true,
        sendNotifications = (p[SEND_NOTIF] ?: true) && Modules.NOTIFICATIONS in modules,
        showOtherNotifications = p[SHOW_NOTIF] ?: true,
        otherNotificationsInOrbit = p[NOTIF_IN_ORBIT] ?: false,
        popupApps = p[POPUP_APPS].orEmpty(),
        excludedApps = p[EXCLUDED].orEmpty(),
        pauseOnCall = p[PAUSE_CALL] ?: false,
        lowBatteryAlerts = p[LOW_BATT] ?: true,
        fullChargeAlerts = p[FULL_CHARGE] ?: false,
        leftBehind = decodeJsonOrNull<Map<String, Boolean>>(p[LEFT_BEHIND]).orEmpty(),
        memos = decodeJsonOrNull<Map<String, AccessoryMemo>>(p[MEMOS]).orEmpty(),
        shareTelephony = (p[SHARE_TEL] ?: true) && Modules.CALLS in modules,
        clipboardSync = p[CLIP_SYNC] ?: true,
        clipboardBackground = false,
        appLock = p[APP_LOCK] ?: false,
        lockActions = p[LOCK_ACTIONS] ?: false,
        chargeLimits = decodeJsonOrNull<Map<String, Int>>(p[CHARGE_LIMITS]).orEmpty(),
        forwardOtp = p[FORWARD_OTP] ?: false,
        notifActions = p[NOTIF_ACTIONS] ?: true,
        quickPins = decodeJsonOrNull<List<String>>(p[QUICK_PINS]),
        cardPins = decodeJsonOrNull<Map<String, List<String>>>(p[CARD_PINS]).orEmpty(),
        usage = decodeJsonOrNull<Map<String, UsageStat>>(p[USAGE]).orEmpty(),
        lastShareTarget = p[LAST_SHARE],
        lastCallFrom = p[LAST_CALL_FROM],
        onboardingDone = p[ONBOARDED] ?: agents.isNotEmpty(),
        inboxSeenAt = p[INBOX_SEEN] ?: 0L,
        lanEnabled = HomeNet.on(p[LAN_ON]),
        // Parked in v3: the Bluetooth data transport never turns on.
        btEnabled = Parked.BT_DATA_TRANSPORT && (p[BT_ON] ?: p[BT_AUTO] ?: false),
        btUserSet = p[BT_ON] != null,
        modules = modules,
        syncMedia = p[SYNC_MEDIA] ?: false,
        syncDnd = p[SYNC_DND] ?: false,
        syncAt = p[SYNC_AT] ?: 0L,
        showOtherMedia = p[OTHER_MEDIA] ?: true,
        otherMediaSnoozeUntil = p[OTHER_MEDIA_SNOOZE] ?: 0L,
        // ---- Smart triggers (PROTOCOL 26) ----
        leftBehindAll = p[LEFT_BEHIND_ALL] ?: true,
        leftBehindStyle = LeftBehindStyle(
            soundEverySec = LeftBehindStyle.pick(p[LB_SOUND_SEC], LeftBehindStyle.SOUND_OPTIONS, LeftBehindStyle.DEFAULT_SOUND_SEC),
            vibrateEverySec = LeftBehindStyle.pick(p[LB_VIBRATE_SEC], LeftBehindStyle.VIBRATE_OPTIONS, LeftBehindStyle.DEFAULT_VIBRATE_SEC),
            durationMin = LeftBehindStyle.pick(p[LB_DURATION_MIN], LeftBehindStyle.DURATION_OPTIONS, LeftBehindStyle.DEFAULT_DURATION_MIN),
        ),
        homeWifi = decodeJsonOrNull<dev.orbit.shared.HomeWifiSet>(p[HOME_WIFI]) ?: dev.orbit.shared.HomeWifiSet(),
        homePresence = decodeJsonOrNull<dev.orbit.shared.HomePresence>(p[HOME_PRESENCE]) ?: dev.orbit.shared.HomePresence(),
        // ---- end Smart triggers ----
        calendarSync = p[CALENDAR_SYNC] ?: false, // PROTOCOL 25.1
        readAgentCalls = p[READ_AGENT_CALLS] ?: true, // PROTOCOL 40.1
        // PROTOCOL 29: only for PCs still paired
        mediaAllow = p[MEDIA_ALLOW].orEmpty().filterTo(HashSet()) { k -> dev.orbit.shared.MediaLinks.allowKeyParts(k)?.first?.let { id -> agents.any { it.id == id } } == true },
        listenNoMute = p[LISTEN_NO_MUTE].orEmpty(),
        speakersKeepPhone = p[SPEAKERS_KEEP_PHONE] ?: false,
        shotTargets = shotTargetsOf(p).filter { k ->
            dev.orbit.shared.ShotTargets.parse(k)?.let { t -> t.isPhone || agents.any { it.id == t.id } } == true
        },
        shotsEverywhere = p[SHOT_TARGETS] == null && p[SCREENSHOTS_TO] == null,
        receivePcShots = p[RECEIVE_PC_SHOTS] ?: true, // PROTOCOL 31.1
        // Never picked: every paired PC.
        photoPcs = (p[PHOTO_PCS] ?: agents.map { it.id }.toSet()).filterTo(HashSet()) { id -> agents.any { it.id == id } }, // PROTOCOL 45
        telGrantPcs = p[TEL_GRANT_PCS].orEmpty().filterTo(HashSet()) { id -> agents.any { it.id == id } }, // PROTOCOL 19.6
        telReadPcs = p[TEL_READ_PCS]?.filterTo(HashSet()) { id -> agents.any { it.id == id } },
        lastShotPc = p[LAST_SHOT_PC]?.takeIf { id -> agents.any { it.id == id } },
        )
    }

    private fun readControl(json: String?): Map<Int, String> =
        decodeJsonOrNull<Map<String, String>>(json).orEmpty().mapNotNull { (k, v) -> k.toIntOrNull()?.let { it to v } }.toMap()

    private val defaultPhoneName: String by lazy {
        runCatching { Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME) }.getOrNull()
            ?.takeIf { it.isNotBlank() } ?: Build.MODEL ?: "Android"
    }

    companion object {
        private val NETWORK_KEY = stringPreferencesKey("network_key")
        private val AGENTS = stringPreferencesKey("agents")
        private val PHONE_ID = stringPreferencesKey("phone_id")
        private val PHONE_NAME = stringPreferencesKey("phone_name")
        private val REPORT = booleanPreferencesKey("report_enabled")
        private val WIDGET_IDS = stringPreferencesKey("widget_device_ids")
        private val HIDDEN = stringSetPreferencesKey("hidden_ids")
        private val EXTRA = stringPreferencesKey("extra_devices")
        private val SHOWN_BT = stringSetPreferencesKey("shown_bluetooth")
        private val CONTROL = stringPreferencesKey("control_widgets")
        private val SHOW_SSID = booleanPreferencesKey("show_ssid")
        private val RUN_BG = booleanPreferencesKey("run_in_background")
        private val SEND_NOTIF = booleanPreferencesKey("send_notifications")
        private val SHOW_NOTIF = booleanPreferencesKey("show_other_notifications")
        private val NOTIF_IN_ORBIT = booleanPreferencesKey("other_notifications_in_orbit")
        private val POPUP_APPS = stringSetPreferencesKey("popup_apps")
        private val EXCLUDED = stringSetPreferencesKey("excluded_apps")
        private val PAUSE_CALL = booleanPreferencesKey("pause_on_call")
        private val LOW_BATT = booleanPreferencesKey("low_battery_alerts")
        private val FULL_CHARGE = booleanPreferencesKey("full_charge_alerts")
        private val LEFT_BEHIND = stringPreferencesKey("left_behind")
        private val MEMOS = stringPreferencesKey("accessory_memos")
        private val SHARE_TEL = booleanPreferencesKey("share_telephony")
        private val CLIP_SYNC = booleanPreferencesKey("clipboard_sync")
        private val CLIP_BG = booleanPreferencesKey("clipboard_background")
        private val APP_LOCK = booleanPreferencesKey("app_lock")
        private val LOCK_ACTIONS = booleanPreferencesKey("lock_actions")
        private val CHARGE_LIMITS = stringPreferencesKey("charge_limits")
        private val FORWARD_OTP = booleanPreferencesKey("forward_otp")
        private val NOTIF_ACTIONS = booleanPreferencesKey("notif_actions")
        private val QUICK_PINS = stringPreferencesKey("quick_pins")
        private val CARD_PINS = stringPreferencesKey("card_pins")
        private val USAGE = stringPreferencesKey("usage")
        private val LAST_SHARE = stringPreferencesKey("last_share_target")
        private val LAST_CALL_FROM = stringPreferencesKey("last_call_from")
        private val ONBOARDED = booleanPreferencesKey("onboarding_done")
        private val INBOX_SEEN = longPreferencesKey("inbox_seen_at")
        private val LAN_ON = booleanPreferencesKey("lan_enabled")
        /** Present = the user's explicit choice (also for installs from before the default turned on). */
        private val BT_ON = booleanPreferencesKey("bt_enabled")
        /** Turned on by default (permission granted, no user choice). */
        private val BT_AUTO = booleanPreferencesKey("bt_default_on")
        // v3 modules; absent = Modules.DEFAULTS
        private val MOD_CALLS = booleanPreferencesKey("module_calls")
        private val MOD_NOTIFICATIONS = booleanPreferencesKey("module_notifications")
        private val MOD_REMOTE = booleanPreferencesKey("module_remote")
        private val MODULES_MIGRATED = booleanPreferencesKey("modules_migrated")
        // v3.1 sync (docs/SYNC.md)
        private val SYNC_MEDIA = booleanPreferencesKey("sync_media")
        private val SYNC_DND = booleanPreferencesKey("sync_dnd")
        private val SYNC_AT = longPreferencesKey("sync_at")
        private val OTHER_MEDIA = booleanPreferencesKey("show_other_media")
        private val OTHER_MEDIA_SNOOZE = longPreferencesKey("other_media_snooze_until")
        // ---- Smart triggers (PROTOCOL 26) ----
        private val LEFT_BEHIND_ALL = booleanPreferencesKey("left_behind_all")
        private val LB_SOUND_SEC = intPreferencesKey("left_behind_sound_sec")
        private val LB_VIBRATE_SEC = intPreferencesKey("left_behind_vibrate_sec")
        private val LB_DURATION_MIN = intPreferencesKey("left_behind_duration_min")
        private val HOME_WIFI = stringPreferencesKey("home_wifi")
        private val HOME_PRESENCE = stringPreferencesKey("home_presence")
        // ---- end Smart triggers ----
        private val CALENDAR_SYNC = booleanPreferencesKey("calendar_sync") // PROTOCOL 25.1
        private val READ_AGENT_CALLS = booleanPreferencesKey("read_agent_calls") // PROTOCOL 40.1
        // PROTOCOL 29 phone ↔ PC media
        private val MEDIA_ALLOW = stringSetPreferencesKey("media_allow")
        private val LISTEN_NO_MUTE = stringSetPreferencesKey("listen_no_mute")
        private val SPEAKERS_KEEP_PHONE = booleanPreferencesKey("speakers_keep_phone")
        /** Before PROTOCOL 31.4: the single PC; read once into [SHOT_TARGETS] ([migrateShotTargets]). */
        private val SCREENSHOTS_TO = stringPreferencesKey("screenshots_to")
        private val SHOT_TARGETS = stringPreferencesKey("shot_targets")
        private val PHOTO_PCS = stringSetPreferencesKey("photo_pcs") // PROTOCOL 45
        // PROTOCOL 19.6 per-PC grants (5.1.1)
        private val TEL_GRANT_PCS = stringSetPreferencesKey("tel_grant_pcs")
        private val TEL_READ_PCS = stringSetPreferencesKey("tel_read_pcs")
        // PROTOCOL 31 PC screenshots
        private val RECEIVE_PC_SHOTS = booleanPreferencesKey("receive_pc_shots")
        private val LAST_SHOT_PC = stringPreferencesKey("last_shot_pc")

        @Volatile private var instance: OrbitSettings? = null
        fun get(context: Context): OrbitSettings = instance ?: synchronized(this) {
            instance ?: OrbitSettings(context.applicationContext).also { instance = it }
        }

        private val random = SecureRandom()
        fun randomHex(bytes: Int): String = ByteArray(bytes).also { random.nextBytes(it) }.joinToString("") { "%02x".format(it) }
    }
}
