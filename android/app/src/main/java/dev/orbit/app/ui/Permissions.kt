// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.app.Activity
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.LocalActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.app.ActivityCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.calendar.PhoneCalendar
import dev.orbit.app.data.FeatureSwitches
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.data.SettingsData
import dev.orbit.app.find.LeftBehindHealth
import dev.orbit.app.find.Locator
import dev.orbit.app.medialink.ScreenshotWatcher
import dev.orbit.app.notify.Notifier
import dev.orbit.app.notify.OrbitNotificationListener
import dev.orbit.app.phonelink.PhoneControls
import dev.orbit.app.service.OrbitService
import dev.orbit.app.sync.BluetoothCollector
import dev.orbit.app.sync.granted
import dev.orbit.app.tags.TagStore
import dev.orbit.app.tel.Tel
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Features
import dev.orbit.shared.MediaLinks
import dev.orbit.shared.PermFeatures
import dev.orbit.shared.PermPlan
import dev.orbit.shared.PhoneLinkCaps
import dev.orbit.shared.PhoneTrust
import kotlinx.coroutines.launch

// The Permissions page (docs/ONBOARDING.md 4), Settings → Permissions, grouped by what you get (:shared PermFeatures).
// On top, what happens to the data (PrivacyCard, the same words on every Orbit app); then Basics (notifications, staying
// connected), a group for each feature that is on and uses a permission, and the features that are off with what each
// would ask for. A row says what Orbit uses it for, its live state (re-read on resume) and has one button that does the
// right thing (Android's prompt; the exact system page; Android's settings for Orbit once Android stops asking). The
// features that are off have no buttons: each asks when it is turned on, so a row there links to where that is.
// Sensitive ones show their prominent disclosure (Disclosure.kt) before Android's prompt. First run shows Basics only
// (BasicsRows). Nothing here is required: pairing and the device list need none of it. Settings adds what each paired
// PC / phone may do (DevicePermissions).

/** What one row is: fixed for a given Android version and phone. [perms] empty = a special access (system page). */
internal data class PermSpec(
    val id: String,
    val title: String,
    /** What Orbit uses it for, and what stops working without it (one short line). */
    val why: String,
    val icon: Int,
    val perms: List<String> = emptyList(),
    val after: String? = null,
    /** Android asks with a dialog of its own (battery), not a settings page. */
    val dialog: Boolean = false,
)

/** One row of the Permissions page: its [spec] and live state. */
internal data class PermEntry(val spec: PermSpec, val granted: Boolean, val asked: Boolean = false, val blocked: Boolean = false) {
    val id: String get() = spec.id
    val title: String get() = spec.title
    val perms: List<String> get() = spec.perms
    val kind: PermPlan.Kind get() = if (spec.perms.isEmpty()) PermPlan.Kind.SPECIAL else PermPlan.Kind.RUNTIME
    val plan: PermPlan.Item get() = PermPlan.Item(id, kind, granted, spec.perms, spec.after, asked, blocked, spec.dialog)
}

private class PermText(val id: String, val title: String, val why: String, val icon: Int)

/** Every row's words, in page order; which rows a phone has and what they ask for is PermFeatures'. */
private val PERM_TEXTS = listOf(
    PermText(PermFeatures.NOTIFICATIONS, "Notifications",
        "Alerts from your PC, rings, files, and AI agents' questions and calls. Without it they arrive silently.", R.drawable.ic_bell),
    PermText(PermFeatures.BATTERY, "Stay connected in the background",
        "Keeps Orbithread connected to your PC while the phone sleeps. Without it, alerts and files can wait until you open Orbithread.",
        R.drawable.ic_battery),
    PermText(PermFeatures.SMS, "SMS", "Read and reply to your texts on your PCs. Without it, texts stay on this phone.", R.drawable.ic_send),
    PermText(PermFeatures.PHONE, "Phone", "Shows calls on your PCs and places them from there. Without it, calls don't appear.", R.drawable.ic_phone),
    PermText(PermFeatures.ANSWER, "Answer calls", "Answer, decline and hang up from a PC. Without it, only on this phone.", R.drawable.ic_phone),
    PermText(PermFeatures.CALL_LOG, "Call log", "Shows the caller's number while it rings. Without it, calls show no number.", R.drawable.ic_phone),
    PermText(PermFeatures.LISTENER, "Notification access",
        "This phone's notifications and what's playing, on your PCs. Without it, neither shows there.", R.drawable.ic_key),
    PermText(PermFeatures.FULL_SCREEN, "Full-screen alerts",
        "Left-behind alerts, AI agents' calls and call confirmations over the lock screen. Without it, a plain notification.", R.drawable.ic_bell),
    PermText(PermFeatures.DND, "Do Not Disturb access",
        "Do Not Disturb follows your PCs, and AI agents' priority calls ring through it. Without it, neither works here.", R.drawable.ic_bell_off),
    PermText(PermFeatures.LOCATION, "Location", "Where you left your earbuds, Locate, and how far away your devices are. Without it, none of these.", R.drawable.ic_map_pin),
    PermText(PermFeatures.BG_LOCATION, "Location all the time",
        "Left-behind alerts and Locate with Orbithread closed (choose “Allow all the time”). Without it, only while Orbithread is open.", R.drawable.ic_radar),
    PermText(PermFeatures.BLUETOOTH, "Nearby devices",
        "Earbud and watch battery, left-behind alerts, Bluetooth tags. Without it, none of these.", R.drawable.ic_bluetooth),
    PermText(PermFeatures.MIC, "Microphone",
        "Use this phone as a PC's microphone, speak your answers to AI agents, and talk in live calls with them. Without it, none of these.", R.drawable.ic_mic),
    PermText(PermFeatures.CAMERA, "Camera",
        "Scan the pairing code, and use this phone as a PC's camera or webcam when you say yes. Without it, neither.", R.drawable.ic_camera),
    PermText(PermFeatures.PHOTOS, "Photos", "Your new screenshots and your photos on your PCs. Without it, neither shows there.", R.drawable.ic_file),
    // PROTOCOL 45: videos too
    PermText(PermFeatures.VIDEOS, "Videos", "Browse your videos from a PC. Without it, photos only.", R.drawable.ic_file),
    PermText(PermFeatures.CONTACTS, "Contacts", "Caller names, and calling a contact from a PC. Without it, numbers only.", R.drawable.ic_phone),
    PermText(PermFeatures.CALENDAR, "Calendar", "Your next meetings on your PCs. Without it, they can't show.", R.drawable.ic_bell),
    // CTRL-CONTRACT: the Accessibility service; its disclosure first (Disclosure.CONTROL)
    PermText(PermFeatures.CONTROL, "Control from your PC",
        "Your PC's mouse, keyboard and Phone screen work on this phone. Without it, they don't.", R.drawable.ic_pc),
)

/** First run's one line per basic: what it is for, nothing about what's missing (nothing is yet). */
private val FIRST_RUN_WHY = mapOf(
    PermFeatures.NOTIFICATIONS to "Shows your PC's alerts, and AI agents' questions and calls.",
    PermFeatures.BATTERY to "Keeps Orbithread connected to your PC while the phone sleeps.",
)

/**
 * Every permission / special access Orbit uses on Android [sdk] (on a phone with [telephony]), in page order. Android
 * 8–12: notifications are on unless turned off in Android's settings (no prompt); 8–9: location covers the background
 * too; 8–11: Bluetooth needs no prompt; 13+: photos and videos are separate; 14+: full-screen alerts can be turned off.
 */
internal fun permissionCatalog(sdk: Int, telephony: Boolean): List<PermSpec> =
    PERM_TEXTS.filter { PermFeatures.applies(it.id, sdk, telephony) }.map { t ->
        PermSpec(
            t.id, t.title, t.why, t.icon, PermFeatures.runtime(t.id, sdk),
            after = if (t.id == PermFeatures.BG_LOCATION) PermFeatures.LOCATION else null,
            dialog = t.id == PermFeatures.BATTERY,
        )
    }

/** Rows Android 13+ restricts for sideloaded apps ("Allow restricted settings"). */
private val RESTRICTED = setOf("sms", "call_log", "listener")

/** Flags of the older one-off asks (Bluetooth and notifications on Home), read as "asked" so they don't show as new. */
private val LEGACY_ASKED = mapOf("bluetooth" to "bt_asked", "notifications" to "notif_asked")

private fun isGranted(context: Context, id: String, perms: List<String>): Boolean = when (id) {
    "notifications" -> Notifier.canPost(context)
    "battery" -> context.getSystemService(PowerManager::class.java)?.isIgnoringBatteryOptimizations(context.packageName) == true
    "listener" -> OrbitNotificationListener.isEnabled(context)
    "full_screen" -> LeftBehindHealth.fullScreenAllowed(context)
    "dnd" -> PhoneControls.dndAccess(context)
    "location" -> Locator.hasPermission(context)
    "bg_location" -> Locator.hasBackground(context)
    "bluetooth" -> BluetoothCollector.hasPermission(context)
    "photos" -> ScreenshotWatcher.hasPermission(context)
    "calendar" -> PhoneCalendar.hasPermission(context)
    "control" -> dev.orbit.app.control.ControlState.isOn(context)
    else -> perms.all { granted(context, it) }
}

/** Every permission / special access that applies on this phone and Android version, with its current state. */
internal fun permissionEntries(context: Context): List<PermEntry> {
    val prefs = UiPrefs.get(context)
    return permissionCatalog(Build.VERSION.SDK_INT, Tel.hasFeature(context)).map { s ->
        val asked = prefs.flag("perm_asked:${s.id}") || LEGACY_ASKED[s.id]?.let(prefs::flag) == true
        PermEntry(s, isGranted(context, s.id, s.perms), asked, s.perms.isNotEmpty() && prefs.flag("perm_blocked:${s.id}"))
    }
}

/**
 * A Bluetooth feature is set up on this phone: Bluetooth devices picked to show (Add a device), a plain Bluetooth tag,
 * or an accessory remembered for left-behind alerts. Home's Nearby devices notice and the Permissions page go by it.
 */
internal fun bluetoothInUse(context: Context, s: SettingsData): Boolean =
    s.shownBluetooth.isNotEmpty() || s.memos.isNotEmpty() ||
        runCatching { TagStore.all(context).any { !it.findHub } }.getOrDefault(false)

/**
 * The PermFeatures owners that are on now. [off]: the features turned off (FeatureTable.offIds); [granted]: the rows
 * allowed now. Earbuds and tags count as on once Nearby devices is allowed (Orbit then shows connected earbuds by
 * itself); Control from your PC is its own switch, so it is on exactly when it is allowed.
 */
internal fun featuresOn(context: Context, s: SettingsData, off: Set<String>, shareLocation: Boolean, granted: Set<String>): Set<String> =
    buildSet {
        fun on(feature: String) = feature !in off
        if (on(Features.CALLS)) add(PermFeatures.CALLS)
        if (on(Features.NOTIFICATIONS)) add(PermFeatures.NOTIFICATION_MIRROR)
        if (on(Features.SCREENSHOTS) && (s.shotsEverywhere || s.shotTargets.isNotEmpty())) add(PermFeatures.SCREENSHOTS)
        if (on(Features.SCREENSHOTS) && s.photoPcs.isNotEmpty()) add(PermFeatures.SHARE_PHOTOS)
        if (on(Features.MEDIA) && s.syncMedia) add(PermFeatures.SYNC_MEDIA)
        val accessories = PermFeatures.BLUETOOTH in granted || bluetoothInUse(context, s)
        if (accessories) add(PermFeatures.ACCESSORIES)
        if (on(Features.ALERTS) && s.leftBehindAll && accessories) add(PermFeatures.LEFT_BEHIND)
        if (Features.isOn(Features.SYNC) && s.syncDnd) // its own switch, not Media's part (FeatureTable)
            add(PermFeatures.SYNC_DND)
        if (on(Features.CALENDAR)) add(PermFeatures.CALENDAR_SYNC)
        if (on(Features.AGENTS)) add(PermFeatures.AGENTS)
        if (on(Features.PHONE_MIC)) add(PermFeatures.PHONE_MIC)
        if (s.showSsid) add(PermFeatures.WIFI_NAME)
        if (shareLocation) add(PermFeatures.SHARE_LOCATION)
        if (PermFeatures.CONTROL in granted) add(PermFeatures.CONTROL_FROM_PC)
    }

/** The Permissions page now: every row's live state, and how PermFeatures groups them. */
internal class PermPageState(val entries: List<PermEntry>, val page: PermFeatures.Page)

/** The page for the current settings and features; null until the settings are read. [tick]: re-read after a request. */
@Composable
internal fun rememberPermissionPage(vm: MainViewModel, focus: String? = null, tick: Int = 0): PermPageState? {
    val context = LocalContext.current
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val newOff by FeatureSwitches.off.collectAsStateWithLifecycle()
    val phones by vm.phoneStore.data.collectAsStateWithLifecycle()
    val resume = rememberResumeTick()
    val s = settings ?: return null
    return remember(s, newOff, phones.shareLocation, focus, tick, resume) {
        val entries = permissionEntries(context)
        val granted = entries.filter { it.granted }.mapTo(mutableSetOf()) { it.id }
        val on = featuresOn(context, s, FeatureTable.offIds(s, newOff), phones.shareLocation, granted)
        PermPageState(entries, PermFeatures.page(entries.map { it.plan }, on, focus))
    }
}

/** Opens the system page of special access [id]. */
private fun openSpecial(context: Context, id: String) {
    fun open(i: Intent) = runCatching { context.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess
    when (id) {
        "notifications" -> openNotificationSettings(context)
        "battery" -> requestUnrestricted(context)
        "listener" -> openListenerSettings(context)
        "full_screen" -> LeftBehindHealth.open(context, LeftBehindHealth.Fix.FULL_SCREEN)
        "dnd" -> if (!open(Intent(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS))) openAppInfo(context)
        "control" -> if (!dev.orbit.app.control.ControlState.openSettings(context)) openAppInfo(context)
        else -> openAppInfo(context)
    }
}

/**
 * Asking for one permission row, shared by the Permissions page, first run and in-context asks (adding a Bluetooth
 * device, a feature's own row). Special access opens its system page; a runtime permission Android no longer prompts
 * for opens Android's settings for Orbit (notifications: Orbit's notification settings, the rest: App info → Permissions).
 *
 * "Blocked" (Android no longer shows its prompt) is only known from a request's result: denied with no rationale
 * after a denial that had one (the second "Don't allow"), or twice in a row (the first may be a dismissed prompt).
 * Persisted per permission: perm_asked:<id> = asked (or its page opened) at least once, perm_denied:<id> = one such
 * result, perm_blocked:<id> = send to Android's settings.
 */
internal class PermAsker(
    private val context: Context, private val activity: Activity?, private val prefs: UiPrefs,
    /** Location, notification access, SMS and calls show their prominent disclosure first (Disclosure.kt). */
    val gate: DisclosureGate,
) {
    /** id → rationale shown before asking. */
    private var asking by mutableStateOf(mapOf<String, Boolean>())

    fun rationale(e: PermEntry) = activity != null &&
        e.perms.any { !granted(context, it) && ActivityCompat.shouldShowRequestPermissionRationale(activity, it) }

    fun ask(list: List<PermEntry>) {
        list.forEach { prefs.setFlag("perm_asked:${it.id}") }
        asking = asking + list.associate { it.id to rationale(it) }
    }

    /** After a request came back: record refusals (see the class comment). */
    fun noteResults() {
        if (activity == null) { asking = emptyMap(); return }
        val now = permissionEntries(context).associateBy { it.id }
        asking.forEach { (id, before) ->
            val e = now[id] ?: return@forEach
            when {
                e.granted || rationale(e) -> { prefs.clearFlag("perm_denied:$id"); prefs.clearFlag("perm_blocked:$id") }
                before || prefs.flag("perm_denied:$id") -> prefs.setFlag("perm_blocked:$id")
                else -> prefs.setFlag("perm_denied:$id")
            }
        }
        asking = emptyMap()
    }

    /** The row's one button; runtime permissions go through [launch] (a RequestMultiplePermissions launcher). */
    fun grant(e: PermEntry, launch: (Array<String>) -> Unit) {
        if (e.kind == PermPlan.Kind.SPECIAL) return openPage(e.id)
        // Android stopped prompting ("Don't ask again", or a restricted setting): its settings, where it can still be allowed.
        // Background location on Android 11+ always goes to a settings page, so it is simply asked again.
        if (e.blocked && !rationale(e) && e.id != "bg_location") return openBlocked(e.id)
        gate.request(e.perms.toTypedArray()) { ok ->
            if (ok.isEmpty()) return@request // "Not now" on the disclosure: nothing asked, nothing recorded
            ask(listOf(e)); launch(ok)
        }
    }

    /** Android's settings for a runtime permission it no longer prompts for. */
    private fun openBlocked(id: String) = if (id == "notifications") openNotificationSettings(context) else openAppInfo(context)

    /** The system page of special access [id], noted as asked; notification access after its disclosure ([declined] on "Not now"). */
    fun openPage(id: String, declined: () -> Unit = {}) {
        when (id) {
            "listener" -> gate.openNotificationAccess(declined) { prefs.setFlag("perm_asked:$id") }
            "control" -> gate.openControl(declined) { prefs.setFlag("perm_asked:$id") }
            "battery" -> gate.openBattery(declined) { prefs.setFlag("perm_asked:$id") }
            else -> { prefs.setFlag("perm_asked:$id"); openSpecial(context, id) }
        }
    }
}

@Composable
internal fun rememberPermAsker(): PermAsker {
    val context = LocalContext.current
    val activity = LocalActivity.current
    val gate = rememberDisclosureGate()
    return remember(activity) { PermAsker(context, activity, UiPrefs.get(context), gate) }
}

/**
 * One row asked for in place, from a feature's own page or switch: [ask] runs [PermAsker.grant] for row [id] (its
 * disclosure, Android's prompt, or Android's settings once it stopped asking); [onResult] runs after the prompt.
 */
@Composable
internal fun rememberRowAsker(onResult: () -> Unit = {}): (String) -> Unit {
    val context = LocalContext.current
    val asker = rememberPermAsker()
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        asker.noteResults()
        onResult()
    }
    return { id -> permissionEntries(context).firstOrNull { it.id == id }?.let { e -> asker.grant(e) { launcher.launch(it) } } }
}

/** A permission changed: report it and (re)start what depends on it. */
internal fun permissionsChanged(context: Context, vm: MainViewModel) {
    vm.refresh() // report Bluetooth, telephony …
    OrbitService.ensureRunning(context) // the call watcher
    ScreenshotWatcher.permissionChanged(context)
    PhoneCalendar.permissionChanged(context)
}

/** "4 of 6 allowed" style summary for the Settings row: Basics and the features that are on. */
@Composable
internal fun rememberPermissionSummary(vm: MainViewModel): Pair<Int, Int> =
    rememberPermissionPage(vm)?.page?.let { it.allowed to it.rows.size } ?: (0 to 0)

/** Full-screen Permissions over whatever opened it (Quick start before setup is done). */
@Composable
fun PermissionsDialog(vm: MainViewModel, onDismiss: () -> Unit) {
    Dialog(onDismiss, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        PermissionsScreen(vm, onBack = onDismiss)
    }
}

/**
 * Settings → Permissions, Lock Orbit on it; [focus]: a row id (or [LOCK_FOCUS]) to scroll to and highlight;
 * [onOpenSetting]: opens a Settings page by id, for the features that are off (null: they aren't links).
 */
@Composable
fun PermissionsScreen(vm: MainViewModel, focus: String? = null, onOpenSetting: ((String) -> Unit)? = null, onBack: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val toast by vm.toast.collectAsStateWithLifecycle()
    val (allowed, total) = rememberPermissionSummary(vm)
    BackHandler(onBack = onBack)
    Box(Modifier.fillMaxSize().background(c.bg)) {
        Column(Modifier.fillMaxSize()) {
            ScreenHeader("Permissions", "$allowed of $total allowed", onBack = onBack)
            Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp)) {
                PermissionsBody(vm, focus, onOpenSetting)
                if (onOpenSetting != null) LockSection(vm, focus == LOCK_FOCUS)
                DevicePermissions(vm)
                Spacer(Modifier.height(8.dp))
                Panel { SettingRow("App info", "Everything Android lists for Orbithread", { openAppInfo(context) }, icon = R.drawable.ic_settings) }
                Spacer(Modifier.height(48.dp))
                Spacer(Modifier.navigationBarsPadding())
            }
        }
        ToastHost(toast, Modifier.align(Alignment.BottomCenter).navigationBarsPadding())
    }
}

/** Lock Orbit (PROTOCOL 15) on the Permissions page; [lit]: scrolled to and tinted, as a search's pick. */
@Composable
private fun LockSection(vm: MainViewModel, lit: Boolean) {
    val context = LocalContext.current
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val s = settings ?: return
    val target = remember(lit) { if (lit) SettingTarget(LOCK_ROW, 1) else null }
    CompositionLocalProvider(LocalSettingTarget provides target) {
        SectionLabel("Privacy")
        Panel { LockPanel(vm, s) }
    }
}

/** What a feature needs from Android, asked on its own page while missing (PermFeatures rows). */
private val FEATURE_NEEDS: Map<String, List<String>> = mapOf(
    Features.CALLS to listOf(PermFeatures.PHONE, PermFeatures.ANSWER, PermFeatures.CALL_LOG, PermFeatures.SMS, PermFeatures.CONTACTS),
    Features.NOTIFICATIONS to listOf(PermFeatures.LISTENER),
    Features.MEDIA to listOf(PermFeatures.LISTENER),
    Features.SCREENSHOTS to listOf(PermFeatures.PHOTOS, PermFeatures.VIDEOS),
)

/**
 * On a feature's page: each permission its parts ([features], the ones that are on) still miss, once, with Allow. True
 * when it says something.
 */
@Composable
internal fun missingPermissions(vm: MainViewModel, features: List<String>): Boolean {
    val c = Orbit.colors
    val context = LocalContext.current
    var tick by remember { mutableIntStateOf(0) }
    val resume = rememberResumeTick()
    val ask = rememberRowAsker { tick++; permissionsChanged(context, vm) }
    val ids = features.flatMap { FEATURE_NEEDS[it].orEmpty() }.distinct()
    val noPhone = Features.CALLS in features && remember { !Tel.hasFeature(context) }
    val missing = remember(ids, tick, resume) { if (ids.isEmpty()) emptyList() else permissionEntries(context).filter { it.id in ids && !it.granted } }
    if (missing.isEmpty() && !noPhone) return false
    SectionLabel("Needs")
    Panel {
        if (noPhone) SettingRow("No phone service", "This device can't send texts or make calls", icon = R.drawable.ic_phone)
        missing.forEachIndexed { i, e ->
            if (i > 0 || noPhone) Divider()
            SettingRow(e.title, e.spec.why, icon = e.spec.icon, subtitleColor = c.warn) { TextBtn("Allow", { ask(e.id) }) }
        }
        if (Build.VERSION.SDK_INT >= 33 && missing.any { it.id in RESTRICTED && it.asked }) {
            Row(Modifier.padding(start = 14.dp, end = 4.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically) {
                Text("Refused without asking? Open App info → ⋮ → Allow restricted settings, then Allow here again.",
                    style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.weight(1f))
                TextBtn("App info", { openAppInfo(context) }, c.muted)
            }
        }
    }
    return true
}

/** The page's content (the caller scrolls it): the privacy card, Basics, a group per feature that is on, the rest. */
@Composable
private fun PermissionsBody(vm: MainViewModel, focus: String?, onOpenSetting: ((String) -> Unit)?) {
    val c = Orbit.colors
    val context = LocalContext.current
    val prefs = remember { UiPrefs.get(context) }
    var tick by remember { mutableIntStateOf(0) }
    var leaves by rememberSaveable { mutableStateOf(false) }
    var showOff by rememberSaveable { mutableStateOf(false) }
    val asker = rememberPermAsker()
    val single = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        asker.noteResults()
        tick++
        permissionsChanged(context, vm)
    }
    val now = rememberPermissionPage(vm, focus, tick) ?: return
    val entries = now.entries
    val byId = remember(entries) { entries.associateBy { it.id } }
    // Allowed in Android's settings since: Android prompts again if it is ever turned off, so forget the refusals.
    LaunchedEffect(entries) {
        entries.filter { it.granted && it.blocked }.forEach { prefs.clearFlag("perm_denied:${it.id}"); prefs.clearFlag("perm_blocked:${it.id}") }
    }
    val shown = now.page.groups.flatMap { it.rows }.mapTo(mutableSetOf()) { it.id }

    val target = remember(focus, entries) { focus?.let { id -> byId[id]?.let { SettingTarget(it.title, 1) } } }
    CompositionLocalProvider(LocalSettingTarget provides target) {
        Column(Modifier.fillMaxWidth()) {
            PrivacyCard { leaves = true }
            // Android 13+ greys these out for sideloaded apps until "Allow restricted settings": said once one was refused.
            if (Build.VERSION.SDK_INT >= 33 && entries.any { it.id in RESTRICTED && it.id in shown && it.asked && !it.granted }) {
                Hint("SMS, call log or notification access refused without asking? Sideloaded apps need App info → ⋮ → Allow restricted settings first.")
            }
            // CTRL-CONTRACT: the same restriction greys out "Control from your PC"; how to allow it, with App info.
            if (entries.any { it.id == "control" && it.id in shown && it.asked && !it.granted }) ControlRestrictedHelp()
            now.page.groups.forEach { g ->
                SectionLabel(g.owner.name)
                Panel {
                    g.rows.forEachIndexed { i, r ->
                        if (i > 0) Divider()
                        byId[r.id]?.let { e -> PermRow(e, r, byId) { asker.grant(e) { single.launch(it) } } }
                    }
                }
            }
            if (now.page.off.isNotEmpty()) {
                SectionLabel("Features that are off")
                Panel {
                    val n = now.page.off.size
                    SettingRow(
                        if (n == 1) "1 feature is off" else "$n features are off",
                        "Each one asks for what it needs when you turn it on.",
                        { showOff = !showOff }, icon = R.drawable.ic_sparkles,
                    ) { Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp, Modifier.rotate(if (showOff) -90f else 90f)) }
                    if (showOff) now.page.off.forEach { o ->
                        Divider()
                        val asks = "Asks for " + o.asks.mapNotNull { byId[it]?.title }.joinToString(", ")
                        val open = onOpenSetting?.let { f -> { f(o.owner.page) } }
                        SettingRow(o.owner.name, asks, open) { if (open != null) Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp) }
                    }
                }
            }
        }
    }
    if (leaves) LeavesScreen { leaves = false }
}

/** One permission: what it's for, its state ([row], from PermFeatures), and its one button. */
@Composable
private fun PermRow(e: PermEntry, row: PermFeatures.Row, all: Map<String, PermEntry>, onAction: () -> Unit) {
    val c = Orbit.colors
    val (label, color) = when {
        row.action == PermPlan.Action.WAIT -> "Allow ${all[e.spec.after]?.title ?: "the one above"} first" to c.muted
        row.state == PermPlan.State.ALLOWED -> row.state.label to c.live
        row.state == PermPlan.State.NOT_ALLOWED -> row.state.label to c.warn
        else -> row.state.label to c.muted
    }
    Row(Modifier.fillMaxWidth().then(settingHighlight(e.title)).padding(start = 16.dp, end = 8.dp, top = 12.dp)) {
        Glyph(e.spec.icon, c.muted, 20.dp, Modifier.padding(top = 2.dp))
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(e.title, style = MaterialTheme.typography.titleSmall, color = c.text, modifier = Modifier.padding(end = 8.dp))
            Text(e.spec.why, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(end = 8.dp))
            if (row.usedBy.isNotEmpty()) Text("Used by " + row.usedBy.joinToString(", "), style = MaterialTheme.typography.bodySmall,
                color = c.muted, modifier = Modifier.padding(end = 8.dp))
            Row(Modifier.fillMaxWidth().heightIn(min = if (row.action.label != null) 48.dp else 36.dp), verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(8.dp).clip(CircleShape).background(color))
                Spacer(Modifier.width(8.dp))
                Text(label, style = MaterialTheme.typography.labelMedium, color = color, modifier = Modifier.weight(1f))
                row.action.label?.let { TextBtn(it, onAction) }
            }
        }
    }
}

/**
 * First run's permissions (PermFeatures.firstRun): notifications (Android 13+) and staying connected in the background,
 * each with its own Allow and a tick once allowed. Both can be skipped; everything else is asked when its feature is
 * turned on.
 */
@Composable
internal fun BasicsRows(vm: MainViewModel) {
    val c = Orbit.colors
    val context = LocalContext.current
    var tick by remember { mutableIntStateOf(0) }
    val resume = rememberResumeTick()
    val ids = remember { PermFeatures.firstRun(Build.VERSION.SDK_INT) }
    val entries = remember(tick, resume) { permissionEntries(context).filter { it.id in ids } }
    val asker = rememberPermAsker()
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        asker.noteResults()
        tick++
        permissionsChanged(context, vm)
        // One guided flow: the battery exemption follows the notifications prompt, behind its "Before you allow" screen.
        val battery = permissionEntries(context).firstOrNull { e -> e.id == PermFeatures.BATTERY }
        if (battery != null && !battery.granted && PermFeatures.BATTERY in ids) asker.grant(battery) {}
    }
    Panel {
        entries.forEachIndexed { i, e ->
            if (i > 0) Divider()
            Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).padding(start = 16.dp, end = 8.dp, top = 10.dp, bottom = 10.dp),
                verticalAlignment = Alignment.CenterVertically) {
                Glyph(e.spec.icon, c.muted, 20.dp)
                Spacer(Modifier.width(14.dp))
                Column(Modifier.weight(1f).padding(end = 8.dp)) {
                    Text(e.title, style = MaterialTheme.typography.titleSmall, color = c.text)
                    if (e.id == PermFeatures.BATTERY) Box(Modifier.padding(vertical = 2.dp)) { Tag("Recommended") }
                    Text(FIRST_RUN_WHY[e.id] ?: e.spec.why, style = MaterialTheme.typography.bodySmall, color = c.muted)
                }
                if (e.granted) Glyph(R.drawable.ic_check, c.live, 22.dp, Modifier.padding(horizontal = 14.dp), description = "Allowed")
                else TextBtn(PermPlan.action(e.plan, entries.map { it.plan }).label ?: "Allow", { asker.grant(e) { launcher.launch(it) } })
            }
        }
    }
}

/** The privacy line (the same words on Orbit for Android, iPhone and Mac), its one exception sentence and the details link. */
@Composable
internal fun PrivacyCard(onDetails: () -> Unit) {
    val c = Orbit.colors
    Panel {
        Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 14.dp)) {
            Glyph(R.drawable.tour_shield, c.live, 22.dp, Modifier.padding(top = 2.dp))
            Spacer(Modifier.width(14.dp))
            Column(Modifier.weight(1f)) {
                Text(PRIVACY_LINE, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold, color = c.text)
                Spacer(Modifier.height(6.dp))
                Text(PRIVACY_EXCEPTIONS, style = MaterialTheme.typography.bodySmall, color = c.muted)
            }
        }
        Row(Modifier.padding(start = 40.dp, bottom = 4.dp)) { TextBtn("What leaves this device", onDetails) }
    }
}

internal const val PRIVACY_LINE =
    "Your data stays on your own devices: on your home Wi-Fi, over Tailscale if you add it for away from home, or over Bluetooth between them. " +
        "Nothing is sent to us or shared with anyone else."
internal const val PRIVACY_EXCEPTIONS =
    "The exceptions: this phone's location comes from Android's location service (Google's, on phones with Google services), " +
        "Android sends crash reports if you allowed it, " +
        "and what you send to an AI agent on your PC goes wherever that agent sends it."

/** "What leaves this device": the short list from docs/TRANSPARENCY.md (Android app). */
internal val LEAVES: List<Triple<Int, String, String>> = listOf(
    Triple(R.drawable.ic_pc, "Your own devices",
        "Notifications, texts, calls, files, clipboard, battery and (if you allow it) location go only to the PCs and " +
            "phones you paired: over your home Wi-Fi (TLS with a key pinned at pairing), Tailscale if you use it away " +
            "from home (encrypted by WireGuard) or Bluetooth between them. On your home Wi-Fi, Orbithread announces itself so your devices find each other. " +
            "Orbithread has no servers, no analytics, no ads and no tracking."),
    Triple(R.drawable.ic_globe, "Tailscale (optional)",
        "Only if you add it for away from home: Tailscale's service connects your devices and relays traffic it can't send directly. That traffic stays " +
            "end-to-end encrypted: Tailscale can't read it. Tailscale's own privacy policy applies to your account."),
    Triple(R.drawable.ic_map_pin, "Location",
        "Locate and left-behind alerts ask Android for this phone's location. On phones with Google services, Android's " +
            "location service is Google's and follows Google's own terms. Orbithread sends nothing to Google itself, and " +
            "the QR scanner works on this phone alone."),
    Triple(R.drawable.ic_sparkles, "AI agents on your PC",
        "Answers and messages you send to an AI agent on your PC (Claude Code, Codex …) go to that agent, which may " +
            "send them to its provider (for Claude, Anthropic). Without an agent, nothing goes anywhere."),
    Triple(R.drawable.ic_mic, "Live calls with an AI agent",
        "The microphone is on only in a call you answered by voice, also with the screen off; a notification shows it, " +
            "with Mute and Hang up. This phone writes your words down itself if it can; otherwise the sound goes to your PC " +
            "for that. It is never stored, and never goes to a cloud recognizer."),
    Triple(R.drawable.ic_pc, "Control from your PC",
        "Only if you turn it on, and only while a PC you paired controls this phone (a notification names it, with " +
            "Stop): text you copy there goes to that PC, and this screen only after Android's own prompt. Nothing else " +
            "on the screen is read, and nothing is recorded."),
    Triple(R.drawable.ic_alert, "Crash reports",
        "Orbithread has none of its own. If you let Android share usage & diagnostics, Android reports any app's crashes " +
            "to Google, and for the Google Play version Google shows the developer the crash (where in the code, " +
            "phone model, Android version), not your data."),
    Triple(R.drawable.ic_external, "Links you open",
        "The Play Store, Tailscale's download page, a map of a location or Find Hub open in their own app or your " +
            "browser, only when you tap them."),
    Triple(R.drawable.ic_refresh, "Updates",
        "Orbithread never checks for updates and downloads nothing from the internet. Google Play updates the Play " +
            "version; the GitHub version you update by hand."),
)

/** The full-screen details behind "What leaves this device". */
@Composable
internal fun LeavesScreen(onClose: () -> Unit) {
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        val c = Orbit.colors
        BackHandler(onBack = onClose)
        Column(Modifier.fillMaxSize().background(c.bg).statusBarsPadding().navigationBarsPadding()) {
            Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 24.dp)) {
                Text("What leaves this device", style = MaterialTheme.typography.headlineSmall, color = c.text, modifier = Modifier.semantics { heading() })
                Spacer(Modifier.height(8.dp))
                Text(PRIVACY_LINE, style = MaterialTheme.typography.bodyMedium, color = c.muted)
                Spacer(Modifier.height(20.dp))
                Panel {
                    LEAVES.forEachIndexed { i, (icon, title, text) ->
                        if (i > 0) Divider()
                        Fact(icon, title, text)
                    }
                }
                Spacer(Modifier.height(12.dp))
                Text(
                    "The full list, for Orbithread on every device: docs/TRANSPARENCY.md in Orbithread's source code.",
                    style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 4.dp),
                )
            }
            Row(Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 16.dp)) {
                PrimaryButton("Done", onClose, Modifier.fillMaxWidth())
            }
        }
    }
}

/**
 * "PC and phone permissions": per paired PC what it lets this phone do there (PROTOCOL 19.5 `mic`, `listen`, `media`:
 * allow / ask / deny, read from `GET /api/phone/link`, changed in Orbit on that PC) and the mic / camera "Always allow"
 * this phone gave it (revocable); per paired phone its trust level here.
 */
@Composable
private fun DevicePermissions(vm: MainViewModel) {
    val c = Orbit.colors
    val context = LocalContext.current
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val phones by vm.phoneStore.data.collectAsStateWithLifecycle()
    val state by vm.state.collectAsStateWithLifecycle()
    val repo = remember { OrbitRepository.get(context) }
    val caps = remember { mutableStateMapOf<String, PhoneLinkCaps?>() }
    // PCs whose answer failed (an older agent without the endpoint, or gone offline mid-call): said, not "Checking…".
    val failed = remember { mutableStateMapOf<String, Boolean>() }
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    val s = settings ?: return
    if (s.agents.isEmpty() && phones.phones.isEmpty()) return
    val online = s.agents.filter { state.device(it.id)?.online == true }.map { it.id }
    LaunchedEffect(online) {
        online.forEach { id ->
            if (caps[id] != null) return@forEach
            when (val r = repo.callAgentById(id, 4000) { phoneLink() }) {
                is ApiResult.Ok -> { caps[id] = r.value; failed.remove(id) }
                is ApiResult.Err -> failed[id] = true
            }
        }
    }
    Column {
        SectionLabel("PC and phone permissions")
        Panel {
            s.agents.forEachIndexed { i, a ->
                if (i > 0) Divider()
                val k = caps[a.id]
                val there = if (k == null) {
                    when {
                        a.id !in online -> "Offline · open it to see what ${a.name} allows"
                        failed[a.id] == true -> "Couldn't read · ${a.name} may need an Orbithread update"
                        else -> "Checking…"
                    }
                } else listOf("mic" to "Microphone or camera", "listen" to "Listen", "media" to "Media & speakers")
                    .joinToString(" · ") { (p, label) -> "$label: " + PermPlan.pcPermLabel(k.perms[p]).lowercase() }
                SettingRow(a.name, "On ${a.name}: $there", icon = R.drawable.ic_pc)
                listOf(MediaLinks.MIC, MediaLinks.CAMERA).forEach { kind ->
                    val key = MediaLinks.allowKey(a.id, kind)
                    if (key in s.mediaAllow) {
                        SettingRow("Your ${MediaLinks.label(kind)} · always allowed", "${a.name} starts it without asking while Orbithread is open",
                            icon = if (kind == MediaLinks.CAMERA) R.drawable.ic_camera else R.drawable.ic_mic) {
                            TextBtn("Revoke", { scope.launch { OrbitSettings.get(context).setMediaAllow(key, false) } })
                        }
                    }
                }
            }
            if (s.agents.isNotEmpty()) Hint("What a PC allows this phone is set on that PC: Orbithread → Settings → Paired devices → this phone. Each PC asks before starting your mic or camera unless you chose Always allow.")
            phones.phones.forEachIndexed { i, p ->
                if (i > 0 || s.agents.isNotEmpty()) Divider()
                SettingRow(p.name, "What ${p.name} may do on this phone", icon = R.drawable.ic_phone)
                FlowRow(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 8.dp), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    PhoneTrust.LEVELS.forEach { t -> TextChip(trustLabel(t), selected = p.trust == t) { vm.setPhoneTrust(p.id, t) } }
                }
            }
        }
    }
}
