// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Stable
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import dev.orbit.app.R
import dev.orbit.app.notify.OrbitNotificationListener
import dev.orbit.app.sync.granted

// Prominent disclosure (Google Play User Data policy): before Android's own prompt (or the system page) for location,
// background location, notification access, SMS or calls / call log / contacts, Orbit says in its own full screen what
// it reads, that it goes only to the user's own paired devices, why, and that it is optional — with "Continue" and
// "Not now". It is shown every time one of these is asked for and isn't allowed yet, so a "Not now" or a refusal in
// Android's prompt means the user sees it again next time (no remembered "seen" flag can skip it).

/** One disclosure screen per sensitive permission group. Texts: docs/PLAY_DECLARATION.md quotes them. */
internal enum class Disclosure(
    val title: String,
    val icon: Int,
    /** What Orbit reads on this phone. */
    val data: String,
    /** The feature(s) it powers. */
    val why: String,
    /** Where it is turned off again. */
    val off: String,
) {
    LOCATION(
        "Location",
        R.drawable.ic_map_pin,
        "This phone's location (precise or approximate, as you choose) and the name of the Wi-Fi network it's on, " +
            "which Android counts as location.",
        "Shows the Wi-Fi name on your PCs, remembers where you last had your earbuds, watch or tag, and puts this " +
            "phone's last position on your PCs' Find page and, if you turn on sharing, on your other phones. While Find my " +
            "devices is open, it tells how far away your other devices are and which way.",
        "Settings → Permissions → Location, or Android's Settings → Apps → Orbithread → Permissions.",
    ),
    BACKGROUND_LOCATION(
        "Location all the time",
        R.drawable.ic_radar,
        "This phone's location even when Orbithread is closed or not in use (Android's “Allow all the time”).",
        "Orbithread collects location data to enable left-behind alerts and Find (where this phone and your accessories " +
            "were last seen) even when the app is closed or not in use: when an accessory disconnects, Orbithread notes " +
            "where, and warns you if you walk away without it.",
        "Settings → Permissions → Location all the time, or Android's Settings → Apps → Orbithread → Permissions → " +
            "Location → “Allow only while using the app”.",
    ),
    NOTIFICATION_ACCESS(
        "Notification access",
        R.drawable.ic_key,
        "The notifications that appear on this phone (app name, title and text) and what's playing in media apps.",
        "Shows this phone's notifications on your PCs (and lets you dismiss them there), shows and controls what's " +
            "playing, and pauses media during calls. Only apps you haven't excluded are sent.",
        "Settings → Features → Notifications, or Android's Settings → Notification access → Orbithread.",
    ),
    SMS(
        "SMS",
        R.drawable.ic_send,
        "Your text messages: Orbithread reads your SMS conversations, is told when a new SMS arrives, and sends the texts " +
            "you write on your PCs (a text asked for from anywhere but that PC's own screen is confirmed here first).",
        "Lets you read, get notified about and reply to your texts from your PCs: cross-device SMS sync.",
        "Settings → Features → Calls and texts, or Android's Settings → Apps → " +
            "Orbithread → Permissions → SMS.",
    ),
    CALLS(
        "Calls, call log & contacts",
        R.drawable.ic_phone,
        "Your phone's call state (ringing, in a call), the caller's number from the call log, recent calls, your " +
            "contacts' names and numbers, and the ability to answer, decline, end and place calls.",
        "Shows who's calling on your PCs with the caller's name, lets you answer, decline or hang up from a PC, " +
            "place a call from a PC (“call mom”), and lists recent calls there.",
        "Settings → Features → Calls and texts, or Android's Settings → Apps → Orbithread → Permissions (Phone, Call logs, Contacts).",
    ),
    /** CTRL-CONTRACT: Orbit's Accessibility service, which isn't an accessibility tool (Google Play's prominent disclosure). */
    CONTROL(
        "Control from your PC",
        R.drawable.ic_pc,
        "Only the text field you're typing in, and only when your PC types, pastes or copies there: its text and what's " +
            "selected. Nothing else on the screen is read, and nothing is recorded or logged.",
        "Orbithread uses Android's Accessibility service so a PC you paired can use this phone with its mouse and keyboard: " +
            "Orbithread draws the PC's pointer here, taps, drags and scrolls where you click, types, copies and pastes, and Phone " +
            "screen works. It does nothing unless a paired PC is controlling this phone, " +
            "and a notification then shows which one, with Stop.",
        "Android's Settings → Accessibility → Control from your PC, or Orbithread's Settings → Permissions → Control from your PC.",
    ),
    /** Not sensitive data: the battery exemption ("Unrestricted"), explained the same way in first-run setup. */
    BATTERY(
        "Stay connected in the background",
        R.drawable.ic_settings,
        "Nothing new: no data is read. This only asks Android not to put Orbithread to sleep (battery usage “Unrestricted”).",
        "Without it, Android may pause Orbithread when the screen is off, so calls from your PC or an agent, " +
            "notifications and files can arrive late or not at all. Orbithread stays light on battery: it only keeps its " +
            "connection to your own devices open.",
        "Android's Settings → Apps → Orbithread → Battery, or Orbithread's Settings → Permissions.",
    );

    companion object {
        /** Not an Android permission: the system "Notification access" page, gated like one. Never passed to a launcher. */
        const val NOTIFICATION_ACCESS_PAGE = "dev.orbit.disclosure.NOTIFICATION_ACCESS"
        /** Not an Android permission: Android's Accessibility page for "Control from your PC", gated like one. */
        const val CONTROL_PAGE = "dev.orbit.disclosure.CONTROL"
        /** Not an Android permission: the battery exemption page ("Unrestricted"), explained like one. */
        const val BATTERY_PAGE = "dev.orbit.disclosure.BATTERY"

        @SuppressLint("InlinedApi")
        fun of(permission: String): Disclosure? = when (permission) {
            Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION -> LOCATION
            Manifest.permission.ACCESS_BACKGROUND_LOCATION -> BACKGROUND_LOCATION
            Manifest.permission.READ_SMS, Manifest.permission.SEND_SMS, Manifest.permission.RECEIVE_SMS -> SMS
            Manifest.permission.READ_CALL_LOG, Manifest.permission.READ_PHONE_STATE, Manifest.permission.CALL_PHONE,
            Manifest.permission.ANSWER_PHONE_CALLS, Manifest.permission.READ_CONTACTS -> CALLS
            NOTIFICATION_ACCESS_PAGE -> NOTIFICATION_ACCESS
            CONTROL_PAGE -> CONTROL
            BATTERY_PAGE -> BATTERY
            else -> null
        }

        fun allowed(context: Context, permission: String): Boolean = when (permission) {
            NOTIFICATION_ACCESS_PAGE -> OrbitNotificationListener.isEnabled(context)
            CONTROL_PAGE -> dev.orbit.app.control.ControlState.isOn(context)
            BATTERY_PAGE -> context.getSystemService(android.os.PowerManager::class.java)
                ?.isIgnoringBatteryOptimizations(context.packageName) == true
            else -> granted(context, permission)
        }

        /** The disclosures [perms] need, in order: one per group with something not allowed yet. */
        fun needed(context: Context, perms: Collection<String>): List<Disclosure> =
            perms.filterNot { allowed(context, it) }.mapNotNull(::of).distinct()
    }
}

/**
 * Routes permission requests through their [Disclosure]. Get one with [rememberDisclosureGate]; it draws its own screen.
 */
@Stable
internal class DisclosureGate(private val context: Context) {
    private class Pending(val perms: List<String>, val queue: List<Disclosure>, val declined: Set<Disclosure>, val then: (Array<String>) -> Unit)

    private val pending = mutableStateListOf<Pending>()

    internal val showing: Disclosure? get() = pending.firstOrNull()?.queue?.firstOrNull()

    /**
     * Shows the disclosure of every sensitive group in [perms] that isn't allowed yet, one after another, then calls
     * [then] with [perms] minus the groups the user answered "Not now" to (possibly empty: a RequestMultiplePermissions
     * launcher answers an empty request at once, with an empty result). Nothing sensitive missing: [then] right away.
     */
    fun request(perms: Array<String>, then: (Array<String>) -> Unit) {
        val queue = Disclosure.needed(context, perms.toList())
        if (queue.isEmpty()) then(perms) else pending += Pending(perms.toList(), queue, emptySet(), then)
    }

    /** One permission: [then] only when the user continued. */
    fun request(permission: String, then: () -> Unit) = request(arrayOf(permission)) { if (it.isNotEmpty()) then() }

    /** The system "Notification access" page, after its disclosure; [declined] on "Not now", [opened] once it opens. */
    fun openNotificationAccess(declined: () -> Unit = {}, opened: () -> Unit = {}) =
        request(arrayOf(Disclosure.NOTIFICATION_ACCESS_PAGE)) { if (it.isEmpty()) declined() else { opened(); openListenerSettings(context) } }

    /** Android's Accessibility page for "Control from your PC", after its disclosure; [declined] on "Not now". */
    fun openControl(declined: () -> Unit = {}, opened: () -> Unit = {}) =
        request(arrayOf(Disclosure.CONTROL_PAGE)) {
            if (it.isEmpty()) declined() else { opened(); dev.orbit.app.control.ControlState.openSettings(context) }
        }

    /** Android's battery exemption ("Unrestricted"), after its explanation; [declined] on "Not now". */
    fun openBattery(declined: () -> Unit = {}, opened: () -> Unit = {}) =
        request(arrayOf(Disclosure.BATTERY_PAGE)) { if (it.isEmpty()) declined() else { opened(); requestUnrestricted(context) } }

    internal fun answer(ok: Boolean) {
        val p = pending.firstOrNull() ?: return
        val head = p.queue.first()
        val declined = if (ok) p.declined else p.declined + head
        if (p.queue.size > 1) {
            pending[0] = Pending(p.perms, p.queue.drop(1), declined, p.then)
            return
        }
        pending.removeAt(0)
        p.then(p.perms.filterNot { Disclosure.of(it) in declined }.toTypedArray())
    }
}

/** A [DisclosureGate] for this screen; its disclosure screen shows while one is waiting for an answer. */
@Composable
internal fun rememberDisclosureGate(): DisclosureGate {
    val context = LocalContext.current
    val gate = remember { DisclosureGate(context) }
    gate.showing?.let { d -> DisclosureScreen(d, onContinue = { gate.answer(true) }, onNotNow = { gate.answer(false) }) }
    return gate
}

/** The full-screen disclosure, in Orbit's own style; back = "Not now". */
@Composable
internal fun DisclosureScreen(d: Disclosure, onContinue: () -> Unit, onNotNow: () -> Unit) {
    Dialog(onNotNow, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false, dismissOnClickOutside = false)) {
        val c = Orbit.colors
        BackHandler(onBack = onNotNow)
        Column(Modifier.fillMaxSize().background(c.bg).statusBarsPadding().navigationBarsPadding()) {
            Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 24.dp)) {
                Box(Modifier.size(56.dp).clip(PillShape).background(c.raised), contentAlignment = Alignment.Center) {
                    Glyph(d.icon, c.text, 26.dp)
                }
                Spacer(Modifier.height(16.dp))
                Text("Before you allow", style = MaterialTheme.typography.labelLarge, color = c.muted)
                Spacer(Modifier.height(4.dp))
                Text(d.title, style = MaterialTheme.typography.headlineSmall, color = c.text, modifier = Modifier.semantics { heading() })
                Spacer(Modifier.height(20.dp))
                Panel {
                    Fact(R.drawable.ic_key, "What Orbithread accesses", d.data)
                    Divider()
                    Fact(R.drawable.tour_shield, "Where it goes",
                        "Only to your own paired devices (your PCs and phones), directly over your home network, or " +
                            "Tailscale if you use it away from home. Orbithread has no servers: nothing is sent to the developer or to any third party, and " +
                            "it isn't used for ads.")
                    Divider()
                    Fact(d.icon, "Why", d.why)
                    Divider()
                    Fact(R.drawable.ic_settings, "Your choice",
                        "Optional: the rest of Orbithread works without it. You can turn it off later in ${d.off}")
                }
                Spacer(Modifier.height(12.dp))
                Text(
                    "Continue opens Android's own prompt or settings page, where you decide.",
                    style = MaterialTheme.typography.bodySmall, color = c.faint, modifier = Modifier.padding(horizontal = 4.dp),
                )
            }
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 16.dp),
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                GhostButton("Not now", onNotNow, Modifier.weight(1f))
                PrimaryButton("Continue", onContinue, Modifier.weight(1f))
            }
        }
    }
}

@Composable
internal fun Fact(icon: Int, title: String, text: String) {
    val c = Orbit.colors
    Row(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
        Glyph(icon, c.muted, 20.dp, Modifier.padding(top = 2.dp))
        Spacer(Modifier.padding(start = 14.dp))
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = c.text)
            Spacer(Modifier.height(2.dp))
            Text(text, style = MaterialTheme.typography.bodyMedium, color = c.muted)
        }
    }
}
