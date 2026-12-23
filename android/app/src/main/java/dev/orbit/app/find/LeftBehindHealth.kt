// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.find

import android.annotation.SuppressLint
import android.app.NotificationManager
import android.companion.CompanionDeviceManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.core.content.edit
import androidx.core.net.toUri
import dev.orbit.app.notify.Notifier
import dev.orbit.app.sync.BluetoothCollector
import dev.orbit.shared.Format
import dev.orbit.shared.LeftBehindSignals
import java.time.Instant

/**
 * Why a left-behind alert might not show full screen (or be late), for Settings → Automations: notifications
 * off, the channel blocked or not allowed to pop up, full-screen alerts not allowed (Android 14+), Do Not Disturb
 * without the channel's override, battery optimisation. Each [Issue] has the system screen that fixes it.
 */
object LeftBehindHealth {
    enum class Fix { NOTIFICATIONS, CHANNEL, FULL_SCREEN, BATTERY }

    /** [fix] null: nothing on this phone changes it, it is only said. */
    data class Issue(val text: String, val fix: Fix?)

    /** Full-screen intents allowed (always before Android 14; afterwards the user's "Full-screen notifications"). */
    fun fullScreenAllowed(ctx: Context): Boolean =
        Build.VERSION.SDK_INT < 34 || ctx.getSystemService(NotificationManager::class.java)?.canUseFullScreenIntent() != false

    /**
     * Whether Orbit may open the alert screen itself while another app is in front. Android 10+ blocks background
     * activity starts unless the app is exempt; the exemption Orbit can have is a companion device (a tag added
     * through Orbit). Without it, a phone in use gets the heads-up pop-up, not the screen.
     */
    fun screenWhileInUse(ctx: Context): Boolean {
        if (Build.VERSION.SDK_INT < 29) return true
        val cdm = runCatching { ctx.getSystemService(CompanionDeviceManager::class.java) }.getOrNull() ?: return false
        return runCatching {
            if (Build.VERSION.SDK_INT >= 33) cdm.myAssociations.isNotEmpty() else @Suppress("DEPRECATION") cdm.associations.isNotEmpty()
        }.getOrDefault(false)
    }

    /**
     * Problems now, most serious first; empty = the full screen shows when locked and, while another app is in use,
     * the screen itself opens. The last, fix-less one says when only the pop-up can show while in use.
     */
    fun issues(ctx: Context): List<Issue> {
        val nm = ctx.getSystemService(NotificationManager::class.java)
        val out = mutableListOf<Issue>()
        if (!Notifier.canPost(ctx)) return listOf(Issue("Notifications are off for Orbithread · no alert can show", Fix.NOTIFICATIONS))
        val ch = runCatching { nm?.getNotificationChannel(Notifier.CH_LEFT_BEHIND) }.getOrNull()
        when {
            ch != null && ch.importance == NotificationManager.IMPORTANCE_NONE ->
                out += Issue("The Left-behind alerts category is turned off", Fix.CHANNEL)
            ch != null && ch.importance < NotificationManager.IMPORTANCE_HIGH ->
                out += Issue("Left-behind alerts can't pop up · set them to Alert / Pop on screen", Fix.CHANNEL)
        }
        if (!fullScreenAllowed(ctx)) out += Issue("Full-screen alerts not allowed · a pop-up shows instead", Fix.FULL_SCREEN)
        val dnd = nm != null && nm.currentInterruptionFilter > NotificationManager.INTERRUPTION_FILTER_ALL
        if (dnd && ch?.canBypassDnd() != true) out += Issue("Do Not Disturb is on · allow Left-behind alerts to override it", Fix.CHANNEL)
        val unrestricted = ctx.getSystemService(PowerManager::class.java)?.isIgnoringBatteryOptimizations(ctx.packageName) == true
        if (!unrestricted) out += Issue("Battery optimised · Android may delay the checks", Fix.BATTERY)
        if (!screenWhileInUse(ctx)) out += Issue("While you use another app, a pop-up shows instead of the full screen", null)
        return out
    }

    /**
     * What decides "left behind" on this phone right now: "Bluetooth · Wi-Fi · location · your other devices", with
     * what is missing ("no background location").
     */
    fun signals(ctx: Context): Pair<String, String?> {
        val used = mutableListOf<String>()
        val missing = mutableListOf<String>()
        if (BluetoothCollector.hasPermission(ctx)) used += "Bluetooth link" else missing += "Nearby devices"
        used += "Wi-Fi network"
        when {
            !Locator.hasPermission(ctx) -> missing += "location"
            !Locator.hasBackground(ctx) -> { used += "distance"; missing += "background location (checks every 5 min instead)" }
            else -> used += "distance (geofence)"
        }
        used += "your other devices"
        return used.joinToString(" · ") to missing.takeIf { it.isNotEmpty() }?.joinToString(", ")?.let { "Off: $it" }
    }

    // --- the last real check, for "why did (or didn't) it alert" ---

    private const val CHECK_PREFS = "orbit_left_behind_check"

    /** Outcome of one real check (accessory or other phone); never a test alert. */
    enum class Outcome(val label: String) { ALERT("alert"), WAIT("wait"), TOGETHER("together") }

    fun outcomeOf(d: LeftBehindSignals.Decision): Outcome = when (d) {
        LeftBehindSignals.Decision.LEFT_BEHIND -> Outcome.ALERT
        LeftBehindSignals.Decision.UNSURE -> Outcome.WAIT
        LeftBehindSignals.Decision.TOGETHER -> Outcome.TOGETHER
    }

    /** Remembers the newest check (one small prefs file, overwritten each time): what, how it came out, and why. */
    fun recordCheck(ctx: Context, item: String, outcome: Outcome, reason: String?) {
        runCatching {
            ctx.applicationContext.getSharedPreferences(CHECK_PREFS, Context.MODE_PRIVATE).edit {
                putLong("at", System.currentTimeMillis()); putString("outcome", outcome.name)
                putString("item", item); putString("reason", reason?.takeIf { it.isNotBlank() })
            }
        }
    }

    /** "Last check: 14:05 · wait · Pixel: Left home Wi-Fi without Pixel"; null before the first one. */
    fun lastCheck(ctx: Context): String? {
        val p = ctx.applicationContext.getSharedPreferences(CHECK_PREFS, Context.MODE_PRIVATE)
        val at = p.getLong("at", 0L).takeIf { it > 0 } ?: return null
        val outcome = runCatching { Outcome.valueOf(p.getString("outcome", null)!!) }.getOrNull() ?: return null
        val why = listOfNotNull(p.getString("item", null), p.getString("reason", null)).joinToString(": ")
        return "Last check: ${Format.clock(Instant.ofEpochMilli(at))} · ${outcome.label}" + (if (why.isNotEmpty()) " · $why" else "")
    }

    fun open(ctx: Context, fix: Fix) {
        val pkg = ctx.packageName
        val i = when (fix) {
            Fix.NOTIFICATIONS -> Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, pkg)
            Fix.CHANNEL -> Intent(Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
                .putExtra(Settings.EXTRA_APP_PACKAGE, pkg).putExtra(Settings.EXTRA_CHANNEL_ID, Notifier.CH_LEFT_BEHIND)
            Fix.FULL_SCREEN -> if (Build.VERSION.SDK_INT >= 34) Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT, "package:$pkg".toUri())
                else Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, pkg)
            Fix.BATTERY -> batteryIntent(pkg)
        }
        if (!start(ctx, i)) start(ctx, Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", pkg, null)))
    }

    @SuppressLint("BatteryLife") // a background alert app is the documented use case
    private fun batteryIntent(pkg: String) = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, "package:$pkg".toUri())

    private fun start(ctx: Context, i: Intent): Boolean =
        runCatching { ctx.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }.isSuccess
}
