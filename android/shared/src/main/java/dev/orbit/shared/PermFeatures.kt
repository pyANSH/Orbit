// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

// Who asks for what on Android (docs/ONBOARDING.md 4): the one table of which feature needs which permission. First run
// asks only for the basics; everything else is asked when the user turns on the feature that needs it, and the
// Permissions page lists the permissions by feature. Pure, so the rules are unit-tested; the app's ui/Permissions.kt
// adds titles, icons and live states, and its tests check the table against AndroidManifest.xml.

object PermFeatures {
    // Rows: one per permission or special access, by the ids the Permissions page and its deep links use.
    const val NOTIFICATIONS = "notifications"
    const val BATTERY = "battery"
    const val SMS = "sms"
    const val PHONE = "phone"
    const val ANSWER = "answer"
    const val CALL_LOG = "call_log"
    const val CONTACTS = "contacts"
    const val LISTENER = "listener"
    const val FULL_SCREEN = "full_screen"
    const val DND = "dnd"
    const val LOCATION = "location"
    const val BG_LOCATION = "bg_location"
    const val BLUETOOTH = "bluetooth"
    const val MIC = "mic"
    const val CAMERA = "camera"
    const val PHOTOS = "photos"
    const val VIDEOS = "videos"
    const val CALENDAR = "calendar"
    const val CONTROL = "control"

    private const val P = "android.permission."

    /**
     * The manifest permissions behind each row, on any Android version. A special access is listed by the permission
     * that puts Orbit on its system page; notification access and Control from your PC have none (their services
     * declare a BIND_ permission instead).
     */
    val MANIFEST: Map<String, List<String>> = mapOf(
        NOTIFICATIONS to listOf(P + "POST_NOTIFICATIONS"),
        BATTERY to listOf(P + "REQUEST_IGNORE_BATTERY_OPTIMIZATIONS"),
        SMS to listOf(P + "RECEIVE_SMS", P + "READ_SMS", P + "SEND_SMS"),
        PHONE to listOf(P + "READ_PHONE_STATE", P + "CALL_PHONE"),
        ANSWER to listOf(P + "ANSWER_PHONE_CALLS"),
        CALL_LOG to listOf(P + "READ_CALL_LOG"),
        CONTACTS to listOf(P + "READ_CONTACTS"),
        LISTENER to emptyList(),
        FULL_SCREEN to listOf(P + "USE_FULL_SCREEN_INTENT"),
        DND to listOf(P + "ACCESS_NOTIFICATION_POLICY"),
        LOCATION to listOf(P + "ACCESS_FINE_LOCATION", P + "ACCESS_COARSE_LOCATION"),
        BG_LOCATION to listOf(P + "ACCESS_BACKGROUND_LOCATION"),
        BLUETOOTH to listOf(P + "BLUETOOTH_CONNECT", P + "BLUETOOTH"),
        MIC to listOf(P + "RECORD_AUDIO"),
        CAMERA to listOf(P + "CAMERA"),
        PHOTOS to listOf(P + "READ_MEDIA_IMAGES", P + "READ_EXTERNAL_STORAGE"),
        VIDEOS to listOf(P + "READ_MEDIA_VIDEO"),
        CALENDAR to listOf(P + "READ_CALENDAR"),
        CONTROL to emptyList(),
    )

    /** Whether row [id] exists on Android [sdk], on a phone with phone service when [telephony]. */
    fun applies(id: String, sdk: Int, telephony: Boolean): Boolean = when (id) {
        SMS, PHONE, ANSWER, CALL_LOG -> telephony
        BG_LOCATION -> sdk >= 29 // 8–9: location covers the background too
        BLUETOOTH -> sdk >= 31 // 8–11: no prompt
        VIDEOS -> sdk >= 33 // 13+: photos and videos are separate
        FULL_SCREEN -> sdk >= 34 // 14+: can be turned off
        else -> id in MANIFEST
    }

    /**
     * The runtime permissions row [id] asks for on Android [sdk]; empty for a special access (a system page or dialog)
     * and for a row that needs no prompt there (notifications before 13, Bluetooth before 12).
     */
    fun runtime(id: String, sdk: Int): List<String> = when (id) {
        NOTIFICATIONS -> if (sdk >= 33) listOf(P + "POST_NOTIFICATIONS") else emptyList()
        BATTERY, LISTENER, FULL_SCREEN, DND, CONTROL -> emptyList()
        BLUETOOTH -> if (sdk >= 31) listOf(P + "BLUETOOTH_CONNECT") else emptyList()
        PHOTOS -> listOf(if (sdk >= 33) P + "READ_MEDIA_IMAGES" else P + "READ_EXTERNAL_STORAGE")
        VIDEOS -> if (sdk >= 33) listOf(P + "READ_MEDIA_VIDEO") else emptyList()
        else -> MANIFEST[id].orEmpty()
    }

    /**
     * Something the user turns on that needs permissions. [rows]: everything it uses; [asks]: the rows its switch asks
     * for when it is turned on (the others are asked by their own row on its page, or when first used); [page]: the
     * Settings page where it is turned on (a SettingsCats id).
     */
    data class Owner(val id: String, val name: String, val rows: List<String>, val asks: List<String>, val page: String)

    const val BASICS = "basics"
    const val CALLS = "calls"
    const val NOTIFICATION_MIRROR = "notifications"
    const val SYNC_MEDIA = "sync-media"
    const val SYNC_DND = "sync-dnd"
    const val AGENTS = "agents"
    const val LEFT_BEHIND = "left-behind"
    const val ACCESSORIES = "accessories"
    const val WIFI_NAME = "wifi-name"
    const val SHARE_LOCATION = "share-location"
    const val CALENDAR_SYNC = "calendar"
    const val SCREENSHOTS = "screenshots"
    const val SHARE_PHOTOS = "photos"
    const val PHONE_MIC = "phone-mic"
    const val CONTROL_FROM_PC = "control"

    /** Basics first; the rest in the order of Settings → Features, then the settings outside it. */
    val OWNERS: List<Owner> = listOf(
        // What Orbit needs to do its basics: stay connected to the PC, show its alerts, and AI agents' questions and calls.
        Owner(BASICS, "Basics", listOf(NOTIFICATIONS, BATTERY), listOf(NOTIFICATIONS, BATTERY), "general"),
        // Turning Calls on asks only what calls and texts need (and notifications, for the confirmations it shows).
        // Contact names are a row of their own on its page; Bluetooth isn't a calls permission at all.
        Owner(CALLS, "Calls and texts", listOf(PHONE, ANSWER, CALL_LOG, SMS, CONTACTS),
            listOf(PHONE, ANSWER, CALL_LOG, SMS, NOTIFICATIONS), "feature:" + Features.CALLS),
        Owner(NOTIFICATION_MIRROR, "Phone notifications", listOf(LISTENER), listOf(NOTIFICATIONS, LISTENER), "feature:" + Features.NOTIFICATIONS),
        Owner(SCREENSHOTS, "Send screenshots", listOf(PHOTOS), listOf(PHOTOS), "feature:" + Features.SCREENSHOTS),
        Owner(SHARE_PHOTOS, "Photos on your PCs", listOf(PHOTOS, VIDEOS), listOf(PHOTOS, VIDEOS), "feature:" + Features.SCREENSHOTS),
        Owner(SYNC_MEDIA, "Pause the others", listOf(LISTENER), listOf(LISTENER), "feature:" + Features.MEDIA),
        // Background location is its own later step (Android asks it alone, once location is allowed).
        Owner(LEFT_BEHIND, "Left-behind alerts", listOf(BLUETOOTH, LOCATION, BG_LOCATION, FULL_SCREEN), listOf(BLUETOOTH, LOCATION),
            "triggers"),
        Owner(SYNC_DND, "Do Not Disturb on every device", listOf(DND), listOf(DND), "misc"),
        Owner(CALENDAR_SYNC, "Calendar", listOf(CALENDAR), listOf(CALENDAR), "feature:" + Features.CALENDAR),
        // On by default: each is asked when first used (Speak, a full-screen call, a priority call), or on its page.
        Owner(AGENTS, "AI agents", listOf(FULL_SCREEN, DND, MIC), emptyList(), "feature:" + Features.AGENTS),
        // On by default: the mic when a link starts here, the camera when a PC asks and you say yes.
        Owner(PHONE_MIC, "Phone mic and camera", listOf(MIC, CAMERA), emptyList(), "feature:" + Features.PHONE_MIC),
        Owner(ACCESSORIES, "Earbuds, watch and tags", listOf(BLUETOOTH), listOf(BLUETOOTH), "pairing"),
        Owner(WIFI_NAME, "Wi-Fi name", listOf(LOCATION), listOf(LOCATION), "general"),
        Owner(SHARE_LOCATION, "Share location with my phones", listOf(LOCATION), listOf(LOCATION), "paired"),
        Owner(CONTROL_FROM_PC, "Control from your PC", listOf(CONTROL), listOf(CONTROL), "feature:" + Features.SCREEN),
    )

    fun owner(id: String): Owner? = OWNERS.firstOrNull { it.id == id }

    /** The features that use row [row]. */
    fun ownersOf(row: String): List<Owner> = OWNERS.filter { row in it.rows }

    /** First run's only page of permissions: notifications (a prompt from Android 13) and staying connected. */
    fun firstRun(sdk: Int): List<String> = owner(BASICS)!!.rows.filter { it != NOTIFICATIONS || sdk >= 33 }

    /** The runtime permissions turning on [owner] asks for in one step on Android [sdk] (special pages come after it). */
    fun enablePermissions(owner: String, sdk: Int): List<String> =
        owner(owner)?.asks.orEmpty().flatMap { runtime(it, sdk) }.distinct()

    // ---- the Permissions page ----

    /**
     * One permission on the page, with its state and button (PermPlan). [usedBy]: the shown features that use it,
     * when more than one does (it is listed once, under the first of them).
     */
    data class Row(val id: String, val state: PermPlan.State, val action: PermPlan.Action, val usedBy: List<String> = emptyList())

    /** A feature that is on (or Basics) and what it needs. */
    data class Group(val owner: Owner, val rows: List<Row>)

    /** A feature that is off, and the rows it would ask for when turned on here; no buttons for them. */
    data class Off(val owner: Owner, val asks: List<String>)

    data class Page(val groups: List<Group>, val off: List<Off>) {
        /** Every row of [groups] once: what "3 of 5 allowed" counts. */
        val rows: List<Row> get() = groups.flatMap { it.rows }.distinctBy { it.id }
        val allowed: Int get() = rows.count { it.state == PermPlan.State.ALLOWED }
    }

    /**
     * The Permissions page: Basics, then a group for each feature that is on ([on]: owner ids) and uses something this
     * phone has ([items]: the rows of this Android version with their states), then the features that are off. A row
     * opened from elsewhere ([focus]) is shown with its button even when its feature is off: the user was sent there
     * to allow it. A row several shown features use is listed once, under the first, naming them all; a feature left
     * with nothing of its own isn't a group.
     */
    fun page(items: List<PermPlan.Item>, on: Set<String>, focus: String? = null): Page {
        val byId = items.associateBy { it.id }
        val shown = setOf(BASICS) + on
        // A focused row no shown feature has: its first feature is shown too.
        val forFocus = focus?.takeIf { it in byId && ownersOf(it).none { o -> o.id in shown } }?.let { ownersOf(it).firstOrNull()?.id }
        val groups = mutableListOf<Group>()
        val off = mutableListOf<Off>()
        val listed = HashSet<String>()
        val showing = OWNERS.filter { it.id in shown || it.id == forFocus }
        for (o in OWNERS) {
            val here = o.rows.filter { it in byId }
            if (here.isEmpty()) continue
            if (o in showing) {
                val rows = here.filter { listed.add(it) }.map { id ->
                    val item = byId.getValue(id)
                    val users = showing.filter { id in it.rows }.map { it.name }
                    Row(id, PermPlan.state(item), PermPlan.action(item, items), if (users.size > 1) users else emptyList())
                }
                if (rows.isNotEmpty()) groups += Group(o, rows)
            } else off += Off(o, here)
        }
        return Page(groups, off)
    }
}
