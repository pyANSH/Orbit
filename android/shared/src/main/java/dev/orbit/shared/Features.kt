// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// Features: one switch per thing Orbit does, on the Features page at the top of Settings. The names and lines are the
// dashboard's file agent/web/ui/src/lib/shared/features.json (bundled as an app asset); a phone reads
// the entries whose `on` lists it, with its own words where it has them. Off means the feature does nothing, asks for
// nothing and shows nothing; its settings are kept. A feature with a master switch already (calls, notifications,
// remote, clipboard, calendar, other devices' notifications) is that switch; the others get one here, per device and
// never synced. The app's table (app ui/FeatureTable.kt) says what each one reads, writes and hides.
// What people see is fewer, bigger features ("shownFeatures", each made of one or more of those switches, its parts)
// in seven groups ("featureGroups"), the same file and the same rules as the dashboard (lib/featuregroups.ts): a shown
// feature is on while any of its parts here is on; its switch turns on its main parts and turns off all of them.

/** The words a device shows for one feature; null = the common ones. */
@Serializable
data class FeatureText(val name: String? = null, val line: String? = null)

/** A raw features.json entry. [on] = the devices that have it: "win", "mac", "linux", "android", "ios". */
@Serializable
data class FeatureEntry(
    val id: String, val name: String, val line: String, val on: List<String> = emptyList(),
    val android: FeatureText? = null, val ios: FeatureText? = null,
)

@Serializable
private data class FeatureFile(val features: List<FeatureEntry> = emptyList())

/** One feature as a phone shows it. */
data class Feature(val id: String, val name: String, val line: String)

/**
 * A raw "shownFeatures" entry: what people see (Settings → Features), made of one or more [parts] (the ids of
 * "features", which stay the switches every device keeps). [main] = the parts its switch turns on from off. [name] and
 * [line] may be left out only by a shown feature of one part: it then uses that part's words. Per-device words as the
 * "features" entries have them (the PCs' are read by the dashboard, not here).
 */
@Serializable
data class ShownFeatureEntry(
    val id: String, val parts: List<String>, val main: List<String>, val name: String? = null, val line: String? = null,
    val android: FeatureText? = null, val ios: FeatureText? = null,
)

/**
 * A raw "featureGroups" entry: a heading on the Features page and the shown features under it, in order. A phone's
 * own words ([android], [ios]) are optional; without them the phone shows only the group's name (its line is the
 * dashboard's, written for a PC).
 */
@Serializable
data class FeatureGroupEntry(
    val id: String, val name: String, val line: String, val features: List<String>,
    val android: FeatureText? = null, val ios: FeatureText? = null,
)

@Serializable
private data class ShownFile(
    val shownFeatures: List<ShownFeatureEntry>, val featureGroups: List<FeatureGroupEntry>,
    /** Switches with no row anywhere: always on (Downloads); never listed, never counted. */
    val alwaysOn: List<String> = emptyList(),
)

/**
 * A shown feature as a phone shows it: [parts] = its parts this phone has (the file's order), [main] = what its switch
 * turns on here (its main parts this phone has; when it has none of them, all its parts here).
 */
data class ShownFeature(val id: String, val name: String, val line: String, val parts: List<String>, val main: List<String>) {
    /** More than one part here: its page has the settings of each. */
    val several: Boolean get() = parts.size > 1
}

/** A group as a phone shows it: [line] only when the file gives this phone words of its own (else null). */
data class FeatureGroup(val id: String, val name: String, val line: String?, val features: List<ShownFeature>)

object Features {
    const val ANDROID = "android"
    const val IOS = "ios"
    const val MAX_NAME = 28
    const val MAX_LINE = 90

    const val CALLS = "calls"
    const val NOTIFICATIONS = "notifications"
    const val REMOTE = "remote"
    const val SCREEN = "screen"
    const val CLIPBOARD = "clipboard"
    const val SCREENSHOTS = "screenshots"
    const val FILES = "files"
    const val FIND = "find"
    const val MEDIA = "media"
    const val ALERTS = "alerts"
    const val SYNC = "sync"
    const val CALENDAR = "calendar"
    const val NOTES = "notes"
    /** Meetings (MEET): the meetings a PC recorded, read here from Orbit Notes; a screen, nothing in the background. */
    const val MEETINGS = "meetings"
    const val AGENTS = "agents"
    /** Home (PROTOCOL 54): a PC's smart devices, cameras and clips, reached through that PC; a screen, nothing in the background. */
    const val HOME = "home"
    const val OTHER_NOTIFICATIONS = "other-notifications"
    const val PHONE_MIC = "phone-mic"
    const val PUSH = "push"

    /** Android's features that had no switch before: they get one of their own (on unless turned off). */
    val NEW_ON_ANDROID = setOf(SCREEN, SCREENSHOTS, FILES, FIND, MEDIA, ALERTS, SYNC, NOTES, MEETINGS, AGENTS, HOME, PHONE_MIC)

    /**
     * The new switches turned off, from what this phone stored: only ids that are still a new switch. An id Orbit no
     * longer has ("focus" from Focus and timers, removed) is dropped, so it can't hide anything or crash a page.
     */
    fun storedOff(stored: Collection<String>?): Set<String> = stored.orEmpty().filterTo(mutableSetOf()) { it in NEW_ON_ANDROID }

    /** What search says about a setting of a feature that is off, with a way to Features. */
    const val TURNED_OFF = "Turned off in Features"

    /**
     * The features turned off with a switch of their own ([NEW_ON_ANDROID]; the app keeps it current). Everything that
     * runs without a screen asks [isOn] before doing anything: a message, a receiver, a collector. A feature that is an
     * existing master switch isn't here: that switch keeps stopping exactly what it stopped before.
     */
    @Volatile var off: Set<String> = emptySet()

    fun isOn(id: String): Boolean = id !in off

    /** Every entry of features.json; empty on a missing or bad file (then there's no Features page, never a crash). */
    fun entries(json: String?): List<FeatureEntry> =
        if (json.isNullOrBlank()) emptyList()
        else runCatching { OrbitJson.decodeFromString<FeatureFile>(json).features }.getOrDefault(emptyList())

    /** The features of [platform], in the file's order, with its own words. */
    fun parse(json: String?, platform: String = ANDROID): List<Feature> =
        entries(json).filter { platform in it.on }.map { e ->
            val own = if (platform == IOS) e.ios else e.android
            Feature(e.id, own?.name ?: e.name, own?.line ?: e.line)
        }

    private fun shownFile(json: String?): ShownFile? =
        if (json.isNullOrBlank()) null else runCatching { OrbitJson.decodeFromString<ShownFile>(json) }.getOrNull()

    /**
     * The shown features [platform] has (any of its parts there), in the file's order and the platform's words, as the
     * dashboard reads them (lib/featuregroups.ts shownHere): its own words, else the common ones, else those of its
     * first part. Empty on a missing or bad file (then [groups] falls back to one feature per part).
     */
    fun shown(json: String?, platform: String = ANDROID): List<ShownFeature> {
        val file = shownFile(json) ?: return emptyList()
        val here = parse(json, platform).filter { it.id !in file.alwaysOn }.associateBy { it.id }
        return file.shownFeatures.distinctBy { it.id }.mapNotNull { s ->
            val parts = s.parts.distinct().filter { it in here }
            if (parts.isEmpty()) return@mapNotNull null
            val own = if (platform == IOS) s.ios else s.android
            val first = here[s.parts.first()] ?: here.getValue(parts.first())
            val main = s.main.filter { it in parts }
            ShownFeature(s.id, own?.name ?: s.name ?: first.name, own?.line ?: s.line ?: first.line, parts, main.ifEmpty { parts })
        }
    }

    /**
     * The groups of [platform], each with its shown features there in the group's order; a group left with none isn't
     * here, nor is a shown feature no group lists. A file without groups (an older one, or a bad one) gives one group
     * without a name, each feature on its own, so the page still lists every switch.
     */
    fun groups(json: String?, platform: String = ANDROID): List<FeatureGroup> {
        val shown = shown(json, platform).associateBy { it.id }
        val file = shownFile(json)
        if (file == null || shown.isEmpty()) {
            val always = file?.alwaysOn.orEmpty()
            val all = parse(json, platform).filter { it.id !in always }.map { ShownFeature(it.id, it.name, it.line, listOf(it.id), listOf(it.id)) }
            return if (all.isEmpty()) emptyList() else listOf(FeatureGroup("", "", null, all))
        }
        val seen = HashSet<String>()
        return file.featureGroups.distinctBy { it.id }.mapNotNull { g ->
            val fs = g.features.mapNotNull { id -> shown[id]?.takeIf { seen.add(id) } }
            if (fs.isEmpty()) return@mapNotNull null
            val own = if (platform == IOS) g.ios else g.android
            FeatureGroup(g.id, own?.name ?: g.name, own?.line, fs)
        }
    }

    /**
     * How many of a PC's shown features are on, as (on, total): [on] and [off] are the feature ids that PC listed
     * (its live config's `onFeatures` / `offFeatures`, every id it has). A shown feature counts when a group lists it and
     * the PC has any of its parts; it is on while any of them is on there. Null when the PC listed nothing or the file
     * has no shown features (then the phone shows no count for it).
     */
    fun pcCount(json: String?, on: Set<String>?, off: Set<String>?): Pair<Int, Int>? {
        if (on == null || off == null) return null
        val file = shownFile(json) ?: return null
        val grouped = file.featureGroups.flatMapTo(HashSet()) { it.features }
        var n = 0
        var total = 0
        file.shownFeatures.distinctBy { it.id }.filter { it.id in grouped }.forEach { s ->
            val parts = s.parts.filter { (it in on || it in off) && it !in file.alwaysOn }
            if (parts.isEmpty()) return@forEach
            total++
            if (parts.any { it in on }) n++
        }
        return if (total == 0) null else n to total
    }

    /** The switches that are always on and have no row (features.json "alwaysOn"). */
    fun alwaysOn(json: String?): Set<String> = shownFile(json)?.alwaysOn.orEmpty().toSet()

    /** A shown feature is on while any of its parts here is on ([off]: the parts that are off). */
    fun isOn(f: ShownFeature, off: Set<String>): Boolean = f.parts.any { it !in off }

    /**
     * The part switches a shown feature's switch makes: on, its main parts that are off; off, every part that is on
     * (the dashboard's shownChanges). In order, so a part that asks for something asks once.
     */
    fun changes(f: ShownFeature, off: Set<String>, on: Boolean): List<String> =
        if (on) f.main.filter { it in off } else f.parts.filter { it !in off }

    /**
     * The main parts of [f] that are off while it is on (turned off one by one by an earlier version, or never turned on):
     * its page offers to turn each on. Empty while it is off: its switch turns them all on.
     */
    fun missing(f: ShownFeature, off: Set<String>): List<String> = if (isOn(f, off)) f.main.filter { it in off } else emptyList()

    /** The shown feature part [id] belongs to (or that is [id] itself), or null. */
    fun shownOf(id: String, shown: List<ShownFeature>): ShownFeature? =
        shown.firstOrNull { it.id == id } ?: shown.firstOrNull { id in it.parts }

    /** Why [s] breaks the words rules, or empty: no straight quotes, no names Orbit never uses. */
    fun wordProblems(s: String): List<String> = buildList {
        if ('\'' in s || '"' in s) add("straight quote")
        listOf("Dynamic Island", "Pomodoro", "the app").forEach { if (s.contains(it, ignoreCase = true)) add(it) }
        if (s.isNotEmpty() && !s.first().isUpperCase()) add("not sentence case")
    }

    /** Why a feature's words don't fit, or empty: too long or breaking [wordProblems]. */
    fun problems(f: Feature): List<String> = buildList {
        if (f.name.isBlank() || f.name.length > MAX_NAME) add("${f.id}: name ${f.name.length} characters")
        if (f.line.isBlank() || f.line.length > MAX_LINE) add("${f.id}: line ${f.line.length} characters")
        (wordProblems(f.name) + wordProblems(f.line)).forEach { add("${f.id}: $it") }
    }

    /**
     * The feature a received message belongs to, or null when it isn't one feature's (pairing, presence, alerts from
     * AI agents' notify go through as before). A file share a PC's screenshot claims is [SCREENSHOTS], decided where
     * it is claimed; a media link ([Msgs.MEDIA_LINK]) is [ofMediaLink] of its kind, decided where it's read.
     */
    fun ofMessage(type: String): String? = when (type) {
        Msgs.RING, Msgs.RING_STOP -> FIND
        AgentCalls.CALL, AgentCalls.CALL_END, PresenceProbeBody.TYPE -> AGENTS
        Msgs.MEDIA_CONTROL, SyncMsgs.MEDIA_SYNC -> MEDIA
        Msgs.PHOTOS_REQ, Msgs.PC_SHOT, Msgs.PHONE_SHOT -> SCREENSHOTS
        SyncMsgs.SYNC_SETTINGS, SyncMsgs.DND_SYNC, SyncMsgs.DND_SET -> SYNC
        LeftBehindAlerts.TYPE, Msgs.LEFT_BEHIND_ALERTS -> ALERTS
        Msgs.CLIPBOARD -> CLIPBOARD
        Msgs.SHARE -> FILES
        Msgs.SMS_REQUEST, Msgs.SMS_SEND, Msgs.CALL_ACTION, Msgs.CALL, Msgs.CONTACTS_REQUEST -> CALLS
        Msgs.NOTIFICATION_DISMISS, Msgs.NOTIFICATION_ACTION -> NOTIFICATIONS
        Msgs.NOTIFICATION, Msgs.NOTIFICATION_REMOVED -> OTHER_NOTIFICATIONS
        else -> null
    }

    /** A media link's feature: this phone's mic or camera for a PC is [PHONE_MIC]; a PC's sound here or on its speakers is [MEDIA]. */
    fun ofMediaLink(kind: String): String = if (kind == MediaLinks.MIC || kind == MediaLinks.CAMERA) PHONE_MIC else MEDIA

    /** The feature a device action (a tile, a shortcut, a widget button) belongs to, or null (power, volume…). */
    fun ofAction(action: String): String? = when (action) {
        Actions.SCREEN -> SCREEN
        Actions.TOUCHPAD -> REMOTE
        Actions.RING, Actions.RING_STOP -> FIND
        Actions.PLAY_PAUSE, Actions.NEXT, Actions.PREVIOUS, Actions.PAUSE_MEDIA -> MEDIA
        else -> null
    }

    /** The feature of a shortcut or Quick search result, or null (a scene, a device, power…). */
    fun ofQuick(q: QuickAction): String? = when (q) {
        is QuickAction.OnDevice -> ofAction(q.action)
        is QuickAction.AllPcs -> ofAction(q.action)
        else -> null
    }

    /** The feature of a Quick search result: an action's or a settings page's ([ofSettings]); a call or text is the phone's own. */
    fun ofCommand(c: Command): String? = when (c) {
        is Command.Run -> ofQuick(c.action)
        is Command.Setting -> ofSettings(c.id)
        else -> null
    }

    /**
     * The feature a whole settings page belongs to (a deep link, a Quick search entry), or null when it's shared: a
     * feature's own page ("feature:calls"), or an old id that now opens one.
     */
    fun ofSettings(id: String): String? = when {
        id.startsWith("feature:") -> id.removePrefix("feature:")
        id == "calendar" -> CALENDAR
        id == "agent-calls" -> AGENTS
        id == "alerts" -> ALERTS
        else -> null
    }

    /**
     * [msgs] without the ones of a feature that is off: they're dropped unread, like everything while Orbit is off. A
     * share stays for [shareKept], which knows whether a PC's screenshot claimed it.
     */
    fun received(msgs: List<Msg>): List<Msg> =
        if (off.isEmpty()) msgs
        else msgs.filter { m -> m.type == Msgs.SHARE || ofMessage(m.type)?.let { it !in off } ?: true }

    /** Whether a received share is handled: a PC's screenshot ([shot]) with Screenshots on, anything else with Files on. */
    fun shareKept(shot: Boolean): Boolean = isOn(if (shot) SCREENSHOTS else FILES)
}
