// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.SettingsData
import dev.orbit.app.msg.Inbox
import dev.orbit.shared.Format
import dev.orbit.shared.OtherDevicePopups
import java.time.Instant

// Notifications from other devices (PROTOCOL 33): the in-app list where kept notifications live (the Inbox's
// notifications and alerts). Whether they pop up is kept as it was chosen before; an app that stays quiet can be
// allowed from its card.

/** The Inbox kinds the Notifications list shows. */
private val LISTED = setOf(Inbox.NOTIFICATION, Inbox.ALERT)

/** Other devices' notifications: the list of what they sent, its one row. */
@Composable
fun OtherNotificationsPanel(onList: () -> Unit) {
    val context = LocalContext.current
    LaunchedEffect(Unit) { Inbox.load(context) }
    val items by Inbox.items.collectAsStateWithLifecycle()
    val listed = items.count { it.kind in LISTED }
    SettingRow("Notifications in Orbithread", if (listed == 0) "None" else "$listed from your other devices",
        onList, icon = R.drawable.ic_bell, trailing = { Glyph(R.drawable.ic_chevron_right, Orbit.colors.muted, 16.dp) })
}

/**
 * The Notifications list: what other devices sent as notifications and alerts, newest first, with the device, app,
 * time, title and text. Swipe or ✕ dismisses one (here only), Clear all empties it; in In Orbit only an app that
 * stays quiet gets "Allow pop-ups".
 */
@Composable
fun OtherNotificationsSheet(vm: MainViewModel, settings: SettingsData, onDismiss: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    LaunchedEffect(Unit) { Inbox.load(context) }
    val items by Inbox.items.collectAsStateWithLifecycle()
    val list = remember(items) { items.filter { it.kind in LISTED }.sortedByDescending { it.time } }
    val now = remember(items) { Instant.now() }
    OrbitSheet(onDismiss, toast = null) {
        LazyColumn(Modifier.fillMaxWidth().padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            item(key = "head") {
                Row(Modifier.padding(start = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text("Notifications", style = MaterialTheme.typography.titleLarge, color = c.text)
                        Text(if (settings.otherNotificationsInOrbit) "From your other devices · In Orbithread only" else "From your other devices",
                            style = MaterialTheme.typography.bodySmall, color = c.muted)
                    }
                    if (list.isNotEmpty()) TextBtn("Clear all", { Inbox.clear(context, LISTED) }, c.muted)
                }
            }
            if (list.isEmpty()) item(key = "none") {
                Text("You're all caught up.", style = MaterialTheme.typography.bodyMedium, color = c.muted,
                    modifier = Modifier.padding(start = 4.dp, top = 8.dp, bottom = 24.dp))
            }
            items(list, key = { it.id }) { i ->
                val swipe = rememberSwipeToDismissBoxState()
                LaunchedEffect(swipe.currentValue) {
                    if (swipe.currentValue != SwipeToDismissBoxValue.Settled) Inbox.remove(context, i.id)
                }
                SwipeToDismissBox(swipe, backgroundContent = {}) {
                    NotificationCard(i, now, settings, onAllow = { k -> vm.setPopupApp(k, true) }, onDismiss = { Inbox.remove(context, i.id) })
                }
            }
            item(key = "end") { Spacer(Modifier.padding(bottom = 24.dp)) }
        }
    }
}

@Composable
private fun NotificationCard(i: Inbox.Item, now: Instant, settings: SettingsData, onAllow: (String) -> Unit, onDismiss: () -> Unit) {
    val c = Orbit.colors
    val key = i.appKey
    val canAllow = settings.otherNotificationsInOrbit && !key.isNullOrBlank() && key !in settings.popupApps &&
        key !in OtherDevicePopups.SMS_APPS && settings.popupApps.size < OtherDevicePopups.MAX_APPS
    Column(Modifier.fillMaxWidth().background(c.panel, MaterialTheme.shapes.medium).padding(start = 14.dp, top = 4.dp, bottom = 10.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                listOfNotNull(i.from, i.app?.takeIf { it.isNotBlank() }, Format.relativeTime(Instant.ofEpochMilli(i.time), now)).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            IconBtn(R.drawable.ic_close, "Dismiss", onDismiss)
        }
        if (i.title.isNotBlank()) Text(i.title, style = MaterialTheme.typography.titleSmall, color = c.text, modifier = Modifier.padding(end = 14.dp))
        if (i.text.isNotBlank()) Text(i.text, style = MaterialTheme.typography.bodyMedium, color = c.muted, maxLines = 6,
            overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(end = 14.dp))
        if (canAllow) Box(Modifier.padding(top = 2.dp)) { TextBtn("Allow pop-ups from ${i.app ?: key}", { onAllow(key!!) }, c.accent) }
    }
}
