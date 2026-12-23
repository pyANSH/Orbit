// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.shared.Away
import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.compose.LocalActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.app.find.Locator
import dev.orbit.app.lock.AppLock
import dev.orbit.app.notify.Notifier
import dev.orbit.app.sync.BluetoothCollector
import dev.orbit.app.sync.NetworkCollector
import dev.orbit.app.sync.granted
import dev.orbit.shared.Features
import dev.orbit.shared.Kinds
import dev.orbit.shared.PermFeatures
import dev.orbit.shared.Tailnet
import dev.orbit.shared.Transport

// Settings for PROTOCOL 11/12/14: background, notification sync, calls & SMS, location, alerts. System states (permissions, battery
// optimisation, notification access) are re-read whenever the screen resumes.

/** Re-read system state on every resume (the user comes back from a settings page). */
@Composable
internal fun rememberResumeTick(): Int {
    var tick by remember { mutableIntStateOf(0) }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { tick++ }
    return tick
}

@Composable
fun BackgroundPanel(vm: MainViewModel, settings: SettingsData) {
    val c = Orbit.colors
    val context = LocalContext.current
    val tick = rememberResumeTick()
    val unrestricted = remember(tick) {
        context.getSystemService(PowerManager::class.java)?.isIgnoringBatteryOptimizations(context.packageName) == true
    }
    val notifOk = remember(tick) { Notifier.canPost(context) }
    val notifLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
        if (!ok) openNotificationSettings(context)
    }
    Column {
        SettingRow("Run in background", "Receive rings, clipboard and files when Orbithread is closed",
            { vm.setRunInBackground(!settings.runInBackground) }) { OrbitSwitch(settings.runInBackground, vm::setRunInBackground) }
        Divider()
        SettingRow(
            "Battery", if (unrestricted) "Unrestricted" else "Optimised · Android may pause Orbithread",
            subtitleColor = if (unrestricted) c.muted else c.warn,
        ) { if (!unrestricted) TextBtn("Allow", { requestUnrestricted(context) }) }
        Divider()
        SettingRow("Notifications", if (notifOk) "Allowed" else "Off · rings and files can't show",
            subtitleColor = if (notifOk) c.muted else c.warn) {
            if (!notifOk) TextBtn("Allow", {
                if (Build.VERSION.SDK_INT >= 33 && !granted(context, NOTIFICATIONS)) notifLauncher.launch(NOTIFICATIONS)
                else openNotificationSettings(context)
            })
        }
        Hint("Xiaomi, OPPO, realme, vivo: also turn on Autostart for Orbithread in the phone's app settings.")
    }
}

/** Phone notifications: what else there is to choose (notification access is asked by missingPermissions while missing). */
@Composable
fun NotificationSyncPanel(vm: MainViewModel, settings: SettingsData) {
    SettingRow("Sync codes", if (settings.forwardOtp) "One-time codes reach your PCs too" else "Off · codes in sent notifications and texts are hidden (••••••)",
        { vm.setForwardOtp(!settings.forwardOtp) }) { OrbitSwitch(settings.forwardOtp, vm::setForwardOtp) }
}

/**
 * Miscellaneous: Do Not Disturb, shared by every device (docs/SYNC.md §1: flipping it here flips it on your PCs and
 * phones too), and the access it needs here. Quiet hours belong to the PC.
 */
@Composable
fun MiscPanel(vm: MainViewModel, settings: SettingsData) {
    val c = Orbit.colors
    val context = LocalContext.current
    val tick = rememberResumeTick()
    val access = remember(tick) { dev.orbit.app.phonelink.PhoneControls.dndAccess(context) }
    val off by dev.orbit.app.data.FeatureSwitches.off.collectAsStateWithLifecycle()
    val on = settings.syncDnd && Features.SYNC !in off
    val ask = rememberRowAsker()
    val set: (Boolean) -> Unit = { want ->
        // An earlier version's "Sync and automation" switch, turned off, kept it off here alone.
        if (want) dev.orbit.app.data.FeatureSwitches.set(context, Features.SYNC, true)
        vm.setSyncDnd(want)
        if (want && !access) ask(PermFeatures.DND)
    }
    Panel {
        SettingRow("Do Not Disturb on every device", "Turn it on or off anywhere and the others follow", { set(!on) }, icon = R.drawable.ic_bell_off) {
            OrbitSwitch(on, set)
        }
        if (on && !access) {
            SettingRow("Allow Do Not Disturb access", "Without it this phone can't follow your other devices", subtitleColor = c.warn, icon = R.drawable.ic_key) {
                TextBtn("Allow", { ask(PermFeatures.DND) })
            }
        }
        Hint("This switch is the same on all your devices. Quiet hours are set in Orbithread on your PC: Settings → Miscellaneous.")
    }
}

/** PROTOCOL 20.4 warning text (HOMEFIRST: the home network is the default, so it says what keeps it safe). */
const val LAN_WARNING = "Encrypted and paired-only: Orbithread answers only your paired devices, with a key checked on both " +
    "ends, and only on networks you called home. Never forward its port on your router."

/**
 * Connections (PROTOCOL 20.4, HOMEFIRST): Home network (on by default; which networks are home), then Away from home
 * (Tailscale, optional: the only place that says what it adds). The Bluetooth data link is parked.
 */
@Composable
fun ConnectionsPanel(vm: MainViewModel, state: OrbitState, settings: SettingsData) {
    val c = Orbit.colors
    val context = LocalContext.current
    val tick = rememberResumeTick()
    // On = the Tailscale VPN network is up (an IPv6-only tailnet has no IPv4 to show).
    val ts = remember(tick, state.lastSyncAt) { NetworkCollector.tailnetNetwork(context) }
    val away = Away.available(ts != null)
    val tsIp = ts?.let { Tailnet.ownIpv4(it) ?: it.addresses.firstOrNull(Tailnet::isTailnet)?.hostAddress?.substringBefore('%') }
    val installed = remember(tick) { context.packageManager.getLaunchIntentForPackage(TAILSCALE_PKG) != null }
    var how by rememberSaveable { mutableStateOf(false) }
    fun names(ready: (dev.orbit.app.data.AgentEntry) -> Boolean): String =
        settings.agents.filter(ready).joinToString(", ") { it.name }
    val inUse = { t: Transport -> settings.agents.filter { state.via[it.id] == t }.joinToString(", ") { it.name } }
    Column {
        val lanReady = names { it.links.lanUsable }
        SettingRow(
            "Home network",
            when {
                !settings.lanEnabled -> "Off"
                inUse(Transport.LAN).isNotEmpty() -> "On · in use for ${inUse(Transport.LAN)}"
                lanReady.isNotEmpty() -> "On · ready for $lanReady"
                else -> "On · pair a PC on this Wi-Fi to use it"
            },
            { vm.setLanEnabled(!settings.lanEnabled) }, icon = R.drawable.ic_wifi,
        ) { OrbitSwitch(settings.lanEnabled, vm::setLanEnabled) }
        Divider()
        // the phone's list of home networks (also home / away for smart triggers); the PC keeps its own list
        HomeWifiRow(settings, "Your home networks. Added when a PC answers over one, or by you")
        Divider()
        SettingRow(
            "Away from home", Away.rowText(away, installed) + (tsIp?.takeIf { away }?.let { " · $it" } ?: ""),
            { how = !how }, icon = R.drawable.ic_globe,
        ) { if (!away) TextBtn(if (installed) "Open" else "Get", { openTailscale(context) }) }
        if (how || away) {
            val inTs = inUse(Transport.TAILSCALE)
            Hint(if (away) "Used by itself when a device isn't at home" + (if (inTs.isNotEmpty()) " · in use for $inTs" else "") + "." else Away.HOW)
        }
        Hint(LAN_WARNING)
    }
}

/**
 * This phone's own page, while Wireless debugging is on (PROTOCOL 24: a PC can show and control this screen over adb):
 * the address to type on the PC, the way to Android's Developer options, and to turn it off after. Nothing while it is
 * off, or on a phone that doesn't say.
 */
@Composable
fun WirelessDebugging(state: OrbitState) {
    val c = Orbit.colors
    val context = LocalContext.current
    val tick = rememberResumeTick()
    val on = remember(tick, state.lastSyncAt) {
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.R &&
            runCatching { Settings.Global.getInt(context.contentResolver, "adb_wifi_enabled", 0) == 1 }.getOrDefault(false)
    }
    if (!on) return
    val ip = remember(tick, state.lastSyncAt) {
        NetworkCollector.tailscaleIp(context) ?: NetworkCollector.read(context, showSsid = false).lanIp
    }
    Column {
        SectionLabel("Wireless debugging")
        Panel {
            SettingRow(
                "Address for your PC", ip ?: "Join your Wi-Fi first", icon = R.drawable.ic_globe,
                subtitleColor = if (ip != null) c.text else c.warn,
            )
            Divider()
            SettingRow("Developer options", "The port and pairing code, and the switch to turn it off",
                { openDeveloperOptions(context) }, icon = R.drawable.ic_settings) { Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp) }
            Hint("Wireless debugging is on. Turn it off when you're done.")
        }
    }
}

private fun openDeveloperOptions(context: Context) {
    if (!launch(context, Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS))) launch(context, Intent(Settings.ACTION_SETTINGS))
}

@Composable
fun LocationPanel() {
    val c = Orbit.colors
    val context = LocalContext.current
    var tick by remember { mutableIntStateOf(0) }
    val resume = rememberResumeTick()
    val fg = remember(tick, resume) { Locator.hasPermission(context) }
    val bg = remember(tick, resume) { Locator.hasBackground(context) }
    val fgLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { tick++ }
    val bgLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok -> tick++; if (!ok) openAppInfo(context) }
    val disclose = rememberDisclosureGate()
    Column {
        SettingRow("Location", if (fg) "Allowed" else "Off · no last-seen spots or left-behind alerts",
            subtitleColor = if (fg) c.muted else c.warn) {
            if (!fg) TextBtn("Allow", {
                disclose.request(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION)) {
                    if (it.isNotEmpty()) fgLauncher.launch(it)
                }
            })
        }
        if (Build.VERSION.SDK_INT >= 29) {
            Divider()
            SettingRow("Background location", if (bg) "Allowed all the time" else "Needed when an accessory disconnects with Orbithread closed",
                subtitleColor = if (bg || !fg) c.muted else c.warn) {
                if (fg && !bg) TextBtn("Allow", { disclose.request(BACKGROUND_LOCATION) { bgLauncher.launch(BACKGROUND_LOCATION) } })
            }
        }
    }
}

/** Low battery and fully charged (Find my devices' page). */
@Composable
fun BatteryAlertsPanel(vm: MainViewModel, settings: SettingsData) {
    Column {
        SettingRow("Low battery", "Any device at 15% or less",
            { vm.setLowBatteryAlerts(!settings.lowBatteryAlerts) }) { OrbitSwitch(settings.lowBatteryAlerts, vm::setLowBatteryAlerts) }
        Divider()
        SettingRow("Fully charged", "Any device at 100% while plugged in",
            { vm.setFullChargeAlerts(!settings.fullChargeAlerts) }) { OrbitSwitch(settings.fullChargeAlerts, vm::setFullChargeAlerts) }
    }
}

/** What left-behind alerts watch: this phone's earbuds and watches, a switch each, and Nearby devices while it's missing. */
@Composable
internal fun LeftBehindAccessories(vm: MainViewModel, state: OrbitState, settings: SettingsData) {
    val c = Orbit.colors
    val context = LocalContext.current
    // This phone's accessories, plus remembered ones that are not in the list right now.
    val own = state.devices.filter { state.selfId.isNotEmpty() && it.parentId == state.selfId }
        .map { Triple(it.id.removePrefix("acc:"), it.name, it.kind) }
    val remembered = settings.memos.filterKeys { id -> own.none { it.first == id } }
        .map { (id, m) -> Triple(id, m.name.ifBlank { id }, m.kind) }
    val accessories = (own + remembered).distinctBy { it.first }
    // Without Nearby devices (Android 12+) this phone can't see its earbuds or watch: said, with the way to allow it.
    val tick = rememberResumeTick()
    var asked by remember { mutableIntStateOf(0) }
    val nearby = remember(tick, asked) { BluetoothCollector.hasPermission(context) }
    val askRow = rememberRowAsker { asked++; vm.refresh() }
    if (!nearby) {
        SettingRow("Allow Nearby devices", "Needed to see your earbuds and watch, and when they disconnect",
            subtitleColor = c.warn, icon = R.drawable.ic_bluetooth) { TextBtn("Allow", { askRow(PermFeatures.BLUETOOTH) }) }
    } else if (accessories.isEmpty()) SettingRow("No earbuds or watch yet", "Connect them once to this phone")
    accessories.forEach { (id, name, kind) ->
        val on = settings.leftBehindOn(id, kind)
        SettingRow(name, Kinds.label(kind), { vm.setLeftBehind(id, !on) }, icon = Kinds.icon(kind)) {
            OrbitSwitch(on) { vm.setLeftBehind(id, it) }
        }
    }
}

/** "Lock Orbit" and its sub-option (PROTOCOL 15). Turning the lock on asks for the fingerprint / PIN once. */
@Composable
fun LockPanel(vm: MainViewModel, settings: SettingsData) {
    val c = Orbit.colors
    val context = LocalContext.current
    val activity = LocalActivity.current as? FragmentActivity
    val tick = rememberResumeTick()
    val available = remember(tick) { AppLock.available(context) }
    val setLock: (Boolean) -> Unit = { on ->
        when {
            !on -> vm.setAppLock(false)
            !available -> vm.toast("Set a screen lock on this phone first", false)
            activity != null -> AppLock.authenticate(activity, "Turn on Orbithread lock") { ok -> if (ok) vm.setAppLock(true) }
        }
    }
    Column {
        SettingRow("Lock Orbithread", if (available) "Fingerprint, face or phone PIN when Orbithread opens" else "Off · set a screen lock on this phone first",
            { setLock(!settings.appLock) }, subtitleColor = if (available || !settings.appLock) c.muted else c.warn) {
            OrbitSwitch(settings.appLock, setLock)
        }
        if (settings.appLock) {
            Divider()
            SettingRow("Also for power actions & screen control", "Shut down, restart, sign out and screen control ask first, also from widgets",
                { vm.setLockActions(!settings.lockActions) }) { OrbitSwitch(settings.lockActions, vm::setLockActions) }
        }
        Hint("Orbithread locks again after a minute in the background.")
    }
}

@Composable
internal fun Hint(text: String) = Text(
    text, style = MaterialTheme.typography.bodySmall, color = Orbit.colors.faint,
    modifier = Modifier.padding(start = 14.dp, end = 14.dp, top = 2.dp, bottom = 12.dp),
)

@SuppressLint("InlinedApi") private const val NOTIFICATIONS = Manifest.permission.POST_NOTIFICATIONS
@SuppressLint("InlinedApi") private const val BACKGROUND_LOCATION = Manifest.permission.ACCESS_BACKGROUND_LOCATION

private fun launch(context: Context, i: Intent): Boolean =
    runCatching { context.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess

/** System dialog "Let Orbit always run in background?" (PROTOCOL 11); falls back to the optimisation list. */
@SuppressLint("BatteryLife") // a background long-poll app is the documented use case
internal fun requestUnrestricted(context: Context) {
    val ok = launch(context, Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, "package:${context.packageName}".toUri()))
    if (!ok) launch(context, Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
}

internal fun openListenerSettings(context: Context) {
    if (!launch(context, Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS))) openAppInfo(context)
}

internal fun openNotificationSettings(context: Context) {
    val i = Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, context.packageName)
    if (!launch(context, i)) openAppInfo(context)
}

fun openAppInfo(context: Context) {
    launch(context, Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", context.packageName, null)))
}
