// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.lock.AppLock

/**
 * Shows [content] unless "Lock Orbit" is on and this process is locked: then a lock screen that prompts at once
 * (and on "Unlock"). Nothing is drawn until the settings have loaded, so locked content never flashes.
 */
@Composable
fun LockGate(content: @Composable () -> Unit) {
    val context = LocalContext.current
    val activity = LocalActivity.current as? FragmentActivity
    val settings by remember { OrbitSettings.get(context).data }.collectAsStateWithLifecycle(null)
    val unlocked by AppLock.unlocked.collectAsStateWithLifecycle()
    val canLock = remember { AppLock.available(context) }
    val s = settings
    when {
        s == null -> Box(Modifier.fillMaxSize().background(Orbit.colors.bg))
        !s.appLock || unlocked || !canLock -> content()
        else -> {
            val unlock: () -> Unit = { activity?.let { AppLock.authenticate(it, "Unlock Orbithread") { } } }
            LaunchedEffect(Unit) { unlock() }
            LockScreen(unlock)
        }
    }
}

@Composable
private fun LockScreen(onUnlock: () -> Unit) {
    val c = Orbit.colors
    Column(
        Modifier.fillMaxSize().background(c.bg),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center,
    ) {
        LogoTile(44.dp)
        Spacer(Modifier.height(16.dp))
        Text("Orbithread is locked", style = MaterialTheme.typography.titleLarge, color = c.text)
        Spacer(Modifier.height(20.dp))
        PrimaryButton("Unlock", onUnlock, Modifier.width(180.dp).height(44.dp), icon = R.drawable.ic_lock)
    }
}
