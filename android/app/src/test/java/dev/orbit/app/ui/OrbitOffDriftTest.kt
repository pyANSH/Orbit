// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// Turn Orbit off (OrbitPower.kt): every way in from outside the app's screens (a receiver, a service, a tile, a
// worker, a widget, a content provider) must ask whether Orbit is off. A new one without the check fails here until it has it, or is
// listed below with the reason it can't act on its own.
class OrbitOffDriftTest {
    private val root = File("src/main/java/dev/orbit/app")
    private val entry = Regex(""":\s*(BroadcastReceiver|Service|TileService|CoroutineWorker|Worker|NotificationListenerService|GlanceAppWidgetReceiver|LifecycleService|InCallService|AppWidgetProvider|ContentProvider)\(""")

    /** Files with an entry point that needn't check, and why. */
    private val exempt = mapOf(
        "medialink/LinkService.kt" to "started only through PcMedia, which checks (PcMedia.allowed); a foreground start must reach startForeground, and OrbitPower stops every link",
        "tel/Calls.kt" to "a receiver registered by the call watcher, which runs inside OrbitService and stops with it",
    )

    @Test fun everyEntryPointChecksOrbitOff() {
        assertTrue("sources not found at ${root.absolutePath}", root.isDirectory)
        val missing = root.walk().filter { it.extension == "kt" }.mapNotNull { f ->
            val rel = f.relativeTo(root).invariantSeparatorsPath
            val text = f.readText()
            if (!entry.containsMatchIn(text) || rel in exempt) null
            else rel.takeUnless { "OrbitOff" in text || "OrbitPower" in text }
        }.toList()
        assertEquals("entry points without the Turn Orbithread off check", emptyList<String>(), missing)
    }

    @Test fun theExemptionsStillExist() {
        exempt.keys.forEach { assertTrue(it, File(root, it).exists()) }
    }

    @Test fun theOneRequestGateIsInTheOnlyPlaceThatConnects() {
        val api = File("../shared/src/main/java/dev/orbit/shared/OrbitApi.kt").readText()
        assertTrue(api.contains("OrbitOff.allows(coroutineContext)"))
    }
}
