// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.Manifest
import dev.orbit.shared.PermFeatures
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/** The Permissions page's rows on each Android version Orbit supports (minSdk 26 … 36), and who owns each permission. */
class PermCatalogTest {
    private val base = listOf("notifications", "battery", "sms", "phone", "answer", "call_log", "listener", "dnd", "location",
        "mic", "camera", "photos", "contacts", "calendar", "control")

    private fun ids(sdk: Int, telephony: Boolean = true) = permissionCatalog(sdk, telephony).map { it.id }

    private val manifest = File("src/main/AndroidManifest.xml").readText()

    /** Every `<uses-permission android:name="…">` of the main manifest. */
    private val declared = Regex("""<uses-permission\s+android:name="([^"]+)"""").findAll(manifest).map { it.groupValues[1] }.toList()

    /**
     * Declared permissions Android grants at install, without a prompt or a settings page: nothing to ask, so no
     * feature owns them. Add a permission here only if it really is one of these.
     */
    private val noAsk = setOf("INTERNET", "ACCESS_NETWORK_STATE", "ACCESS_WIFI_STATE", "FOREGROUND_SERVICE",
        "FOREGROUND_SERVICE_SPECIAL_USE", "FOREGROUND_SERVICE_MICROPHONE", "FOREGROUND_SERVICE_MEDIA_PLAYBACK",
        "FOREGROUND_SERVICE_MEDIA_PROJECTION", "FOREGROUND_SERVICE_CAMERA", "FOREGROUND_SERVICE_DATA_SYNC", "RECEIVE_BOOT_COMPLETED", "VIBRATE", "WAKE_LOCK",
        "MODIFY_AUDIO_SETTINGS",
        "REQUEST_COMPANION_RUN_IN_BACKGROUND", "REQUEST_OBSERVE_COMPANION_DEVICE_PRESENCE").map { "android.permission.$it" }

    /** Never asked on the phone: the user's PC grants it over adb for its shared mouse's pointer (the manifest says so). */
    private val fromPc = setOf("android.permission.SYSTEM_ALERT_WINDOW")

    @Test fun rowsPerAndroidVersion() {
        assertEquals(base, ids(26))
        assertEquals(base, ids(28))
        assertEquals(base.withAfter("location", "bg_location"), ids(29))
        assertEquals(ids(29), ids(30))
        val s31 = base.withAfter("location", "bg_location").withAfter("bg_location", "bluetooth")
        assertEquals(s31, ids(31))
        assertEquals(s31, ids(32))
        val s33 = s31.withAfter("photos", "videos")
        assertEquals(s33, ids(33))
        val s34 = s33.withAfter("listener", "full_screen")
        assertEquals(s34, ids(34))
        assertEquals(s34, ids(35))
        assertEquals(s34, ids(36))
    }

    @Test fun noPhoneServiceNoCallRows() {
        assertFalse(ids(34, telephony = false).any { it in setOf("sms", "phone", "answer", "call_log") })
        assertTrue("contacts" in ids(34, telephony = false))
    }

    @Test fun permissionsPerAndroidVersion() {
        fun perms(sdk: Int, id: String) = permissionCatalog(sdk, true).first { it.id == id }.perms
        // Android 8–12: notifications are a settings page, 13+: a prompt
        assertEquals(emptyList<String>(), perms(32, "notifications"))
        assertEquals(listOf(Manifest.permission.POST_NOTIFICATIONS), perms(33, "notifications"))
        assertEquals(listOf(Manifest.permission.READ_EXTERNAL_STORAGE), perms(32, "photos"))
        assertEquals(listOf(Manifest.permission.READ_MEDIA_IMAGES), perms(33, "photos"))
        assertTrue(permissionCatalog(26, true).first { it.id == "battery" }.dialog)
        assertEquals("location", permissionCatalog(29, true).first { it.id == "bg_location" }.after)
    }

    @Test fun everyRuntimePermissionIsDeclared() {
        (26..36).flatMap { permissionCatalog(it, true) }.flatMap { it.perms }.distinct().forEach {
            assertTrue("$it not in the manifest", it in declared)
        }
        PermFeatures.MANIFEST.values.flatten().forEach { assertTrue("$it not in the manifest", it in declared) }
    }

    /** A permission can't be added to the manifest without a feature (or Basics) that asks for it. */
    @Test fun everyDeclaredPermissionHasAnOwner() {
        assertTrue(declared.size > 20)
        declared.filter { it !in noAsk && it !in fromPc }.forEach { perm ->
            val rows = PermFeatures.MANIFEST.filterValues { perm in it }.keys
            assertTrue("$perm: no Permissions row (PermFeatures.MANIFEST)", rows.isNotEmpty())
            rows.forEach { row -> assertTrue("$perm ($row): no feature asks for it", PermFeatures.ownersOf(row).isNotEmpty()) }
        }
        // the two lists above name only what is declared
        (noAsk + fromPc).forEach { assertTrue("$it isn't declared any more", it in declared) }
    }

    @Test fun everyRowHasWordsAndEveryWordsRowIsAPermission() {
        assertEquals(PermFeatures.MANIFEST.keys, permissionCatalog(36, true).map { it.id }.toSet())
        permissionCatalog(36, true).forEach { assertTrue(it.id, it.title.isNotBlank() && it.why.isNotBlank()) }
    }

    @Test fun sensitiveRowsShowTheirDisclosure() {
        val sensitive = setOf("sms", "phone", "answer", "call_log", "contacts", "location", "bg_location")
        permissionCatalog(36, true).filter { it.id in sensitive }.forEach { row ->
            assertNotNull(row.id, row.perms.firstNotNullOfOrNull { Disclosure.of(it) })
        }
    }

    @Test fun firstRunAsksOnlyTheBasics() {
        // Nothing else on first run: pairing and the device list need none of it.
        assertEquals(listOf("notifications", "battery"), PermFeatures.firstRun(36))
        assertEquals(listOf("battery"), PermFeatures.firstRun(32))
        PermFeatures.firstRun(36).forEach { id -> assertTrue(id, id in ids(36)) }
    }

    @Test fun everyFeatureLinksToASettingsPage() {
        PermFeatures.OWNERS.forEach { o -> assertEquals(o.id, o.page, SettingsCats.catOf(o.page)) }
    }

    @Test fun privacyLineIsTheAgreedWording() {
        assertTrue(PRIVACY_LINE.startsWith("Your data stays on your own devices: on your home Wi-Fi"))
        assertTrue(PRIVACY_LINE.endsWith("Nothing is sent to us or shared with anyone else."))
        assertTrue(PRIVACY_EXCEPTIONS.startsWith("The exceptions:"))
        assertFalse(LEAVES.any { (_, title, _) -> title.isBlank() })
    }

    private fun List<String>.withAfter(after: String, id: String) = toMutableList().also { it.add(it.indexOf(after) + 1, id) }
}
