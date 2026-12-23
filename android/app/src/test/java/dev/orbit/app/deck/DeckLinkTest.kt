// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.deck

import android.content.pm.PackageManager
import dev.orbit.shared.Deck
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/** The deck link's door (PROTOCOL 56) stays shut to everything but apps signed with Orbit's key. */
class DeckLinkTest {
    private val manifest = File("src/main/AndroidManifest.xml").readText()
    private val launcher = File("../launcher/src/main/AndroidManifest.xml").readText()

    /** The whole `<tag … android:name="name" …>` element opening, one space between its parts. */
    private fun element(xml: String, tag: String, name: String): String? =
        Regex("""<$tag\b[^>]*android:name="${Regex.escape(name)}"[^>]*>""").find(xml)?.value?.replace(Regex("\\s+"), " ")

    @Test fun onlyTheSameSignatureGetsIn() {
        assertTrue(DeckGuard.allows(sameUid = false, signatures = PackageManager.SIGNATURE_MATCH))
        assertTrue(DeckGuard.allows(sameUid = true, signatures = PackageManager.SIGNATURE_NO_MATCH))
        listOf(PackageManager.SIGNATURE_NO_MATCH, PackageManager.SIGNATURE_NEITHER_SIGNED, PackageManager.SIGNATURE_FIRST_NOT_SIGNED,
            PackageManager.SIGNATURE_SECOND_NOT_SIGNED, PackageManager.SIGNATURE_UNKNOWN_PACKAGE).forEach {
            assertFalse("$it", DeckGuard.allows(sameUid = false, signatures = it))
        }
    }

    @Test fun thePermissionIsSignatureLevelAndTheSameInBothApps() {
        val mine = element(manifest, "permission", Deck.PERMISSION)
        assertNotNull(mine)
        assertTrue(mine!!.contains("""android:protectionLevel="signature""""))
        assertEquals("Orbithread Launcher must declare the permission exactly as Orbithread does", mine, element(launcher, "permission", Deck.PERMISSION))
        // one definition each, and only the launcher asks for it
        assertEquals(1, Regex("<permission\\b").findAll(manifest).count())
        assertEquals(1, Regex("<permission\\b").findAll(launcher).count())
        assertFalse(manifest.contains("""<uses-permission android:name="${Deck.PERMISSION}""""))
        assertTrue(launcher.contains("""<uses-permission android:name="${Deck.PERMISSION}""""))
    }

    @Test fun theProviderAndTheFinishActivityAskForIt() {
        val provider = element(manifest, "provider", ".deck.DeckProvider")!!
        assertTrue(provider.contains("""android:authorities="${Deck.AUTHORITY}""""))
        assertTrue(provider.contains("""android:exported="true""""))
        assertTrue(provider.contains("""android:permission="${Deck.PERMISSION}""""))
        assertFalse(provider.contains("grantUriPermissions"))
        val finish = element(manifest, "activity", ".deck.DeckFinishActivity")!!
        assertTrue(finish.contains("""android:permission="${Deck.PERMISSION}""""))
        assertTrue(manifest.contains("""<action android:name="${Deck.ACTION_FINISH}""""))
        assertEquals(Deck.ORBIT_PACKAGE, Regex("""applicationId = "([^"]+)"""").find(File("build.gradle.kts").readText())!!.groupValues[1])
    }

    /** Nothing else of Orbit's is opened to the launcher: these are the only two components behind the permission. */
    @Test fun nothingElseIsBehindThePermission() {
        assertEquals(2, Regex("""android:permission="${Regex.escape(Deck.PERMISSION)}"""").findAll(manifest).count())
    }
}
