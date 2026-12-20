// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import dev.orbit.shared.Deck
import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/**
 * What Orbit Launcher may ask Android for is written down here, and the manifest must say exactly that. A new
 * permission fails this test until it is added below, with its reason in the manifest.
 */
class LauncherManifestTest {
    private val manifest = File("src/main/AndroidManifest.xml").readText()
    /** The manifest without its comments (they name what is deliberately absent). */
    private val xml = manifest.replace(Regex("<!--.*?-->", RegexOption.DOT_MATCHES_ALL), "")
    private val asked = Regex("""<uses-permission(?:-sdk-\d+)?\s+android:name="([^"]+)"""").findAll(xml).map { it.groupValues[1] }.toList()

    @Test fun exactlyThesePermissions() {
        assertEquals(
            listOf(
                Deck.PERMISSION,                               // the deck link with the Orbit app (signature level)
                "android.permission.EXPAND_STATUS_BAR",        // pull down for the notification shade
                "android.permission.REQUEST_DELETE_PACKAGES",  // Android's own uninstall question, from an app's menu
                "android.permission.ACCESS_NETWORK_STATE",     // Routines: which marked Wi-Fi this is, as a salted hash (normal, no prompt)
                "android.permission.PACKAGE_USAGE_STATS",      // Routines: "Learn from all app use", off until the user gives usage access
                "android.permission.READ_CALENDAR",            // home's next meeting, asked for only from a tap on its line
            ),
            asked,
        )
    }

    @Test fun itCannotGoOnlineOrSeeEveryPackage() {
        listOf("INTERNET", "QUERY_ALL_PACKAGES", "READ_EXTERNAL_STORAGE", "POST_NOTIFICATIONS", "FOREGROUND_SERVICE", "LOCATION", "ACTIVITY_RECOGNITION",
            "ACCESS_WIFI_STATE", "NEARBY_WIFI_DEVICES", "BODY_SENSORS", "HIGH_SAMPLING_RATE_SENSORS", "BLUETOOTH", "RECEIVE_BOOT_COMPLETED", "WAKE_LOCK")
            .forEach { assertFalse(xml.contains(it), "$it is in the launcher's manifest") }
        assertFalse(xml.contains("usesCleartextTraffic"))
    }

    @Test fun itListsOnlyWhatALauncherLists() {
        val queries = Regex("<queries>(.*?)</queries>", RegexOption.DOT_MATCHES_ALL).find(xml)!!.groupValues[1].replace(Regex("\\s+"), " ").trim()
        assertEquals(
            """<intent> <action android:name="android.intent.action.MAIN" /> <category android:name="android.intent.category.LAUNCHER" /> </intent> <intent> <action android:name="android.appwidget.action.APPWIDGET_UPDATE" /> </intent> <package android:name="${Deck.ORBIT_PACKAGE}" />""",
            queries,
        )
    }

    @Test fun theDeckPermissionIsSignatureLevel() {
        val p = Regex("""<permission\b[^>]*>""").findAll(xml).map { it.value }.toList()
        assertEquals(1, p.size)
        assertTrue(p[0].contains("""android:name="${Deck.PERMISSION}""""))
        assertTrue(p[0].contains("""android:protectionLevel="signature""""))
    }

    @Test fun itIsAHomeAppAndNothingElse() {
        val activity = Regex("""<activity\b[^>]*>""").findAll(xml).map { it.value }.toList()
        assertEquals(1, activity.size)
        assertTrue(activity[0].contains("""android:launchMode="singleTask""""))
        assertTrue(activity[0].contains("""android:stateNotNeeded="true""""))
        listOf("android.intent.category.HOME", "android.intent.category.DEFAULT", "android.intent.action.MAIN").forEach { assertTrue(xml.contains("\"$it\""), it) }
        // no background parts of its own: the one service is the notification listener below, which only Android can connect
        listOf("<receiver", "<provider").forEach { assertFalse(xml.contains(it), "$it in the launcher's manifest") }
        assertTrue(xml.contains("""android:allowBackup="false""""))
        assertEquals("dev.orbit.launcher", Regex("""applicationId = "([^"]+)"""").find(File("build.gradle.kts").readText())!!.groupValues[1])
    }

    /**
     * The one special access: notification access, for "Use notifications for suggestions". It is a service only
     * Android may connect (after the user allowed it in Android's settings), never a permission the launcher asks for,
     * and it asks Android not to send it ongoing or silent notifications.
     */
    @Test fun theOnlyServiceIsTheNotificationListener() {
        val services = Regex("""<service\b[^>]*>""").findAll(xml).map { it.value }.toList()
        assertEquals(1, services.size)
        assertTrue(services[0].contains("""android:name=".apps.NotesListener""""))
        assertTrue(services[0].contains("""android:permission="android.permission.BIND_NOTIFICATION_LISTENER_SERVICE""""))
        assertFalse(asked.any { it.contains("NOTIFICATION") })
        assertEquals(1, Regex("BIND_NOTIFICATION_LISTENER_SERVICE").findAll(xml).count())
        assertTrue(xml.contains("""<meta-data android:name="android.service.notification.disabled_filter_types" android:value="ongoing|silent" />"""))
        assertEquals(listOf("android.service.notification.NotificationListenerService"),
            Regex("""<service\b.*?</service>""", RegexOption.DOT_MATCHES_ALL).find(xml)!!.value.let { Regex("""<action android:name="([^"]+)"""").findAll(it).map { m -> m.groupValues[1] }.toList() })
    }

    /**
     * The listener may look at who posted a notification, when, and what kind it is. This fails when its code starts
     * to read what a notification says, to keep anything on disk, or to start or send anything.
     */
    @Test fun theListenerReadsNoContentAndStoresNothing() {
        val source = File("src/main/java/dev/orbit/launcher/apps/NotesListener.kt").readText()
        val listener = source.substring(source.indexOf("class NotesListener"))
        listOf("extras", "EXTRA_", "tickerText", "getString", "getCharSequence", "contentIntent", ".actions", "largeIcon", "getLargeIcon", "Person", "shortcutId",
            "File", "edit", "write", "openFileOutput", "SharedPreferences", "dataStore", "Log.", "startActivity", "sendBroadcast", "startService", "Socket", "URL")
            .forEach { assertFalse(listener.contains(it), "$it in NotesListener") }
        // and the launcher's settings store has nothing that takes a notification
        assertFalse(File("src/main/java/dev/orbit/launcher/settings/PrefsStore.kt").readText().contains("AppNotes"))
        assertFalse(File("src/main/java/dev/orbit/launcher/settings/Prefs.kt").readText().contains("AppNotes"))
    }

    /** What you open and which apps notify you stays in the launcher: the code that talks to the Orbit app never sees it. */
    @Test fun nothingAboutActivityCrossesTheDeckLink() {
        val deck = File("src/main/java/dev/orbit/launcher/deck").listFiles()!!.filter { it.extension == "kt" }
        assertTrue(deck.any { it.name == "DeckClient.kt" })
        deck.forEach { file ->
            val code = file.readText()
            listOf("Suggest", "History", "NoteSignals", "AppNotes", "NotesListener", "PrefsStore",
                // Routines: the moments, the activity log, "Not now", places, walking, headphones, imported app use
                "launcher.routine", "Routine", "Moment", "ActivityLog", "ActivityCodec", "ActivityState", "Cell(", "NotNow", "PlaceId", "Place(", "Sensing",
                "Walking", "Headphones", "UsageAccess", "UsageFold", "UseEvent").forEach { assertFalse(code.contains(it), "$it in ${file.name}") }
        }
    }
}
