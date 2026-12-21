// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.settings

import dev.orbit.launcher.apps.DrawerMode
import dev.orbit.launcher.apps.History
import dev.orbit.launcher.deck.KeyPictures
import dev.orbit.launcher.deck.PixelLoops
import dev.orbit.launcher.home.Hand
import dev.orbit.launcher.home.SearchTarget
import dev.orbit.launcher.routine.RoutineSettings
import dev.orbit.shared.Deck

/** The deck's sections; [id] is what is stored. */
enum class DeckSection(val id: String, val label: String) {
    Agents("agents", "Agents"),
    Shortcuts("shortcuts", "Shortcuts"),
    Playing("playing", "Now playing"),
    Home("home", "Home"),
}

data class SectionSetting(val section: DeckSection, val on: Boolean = true)

enum class ClockStyle(val id: String, val label: String) {
    System("system", "Like the phone"),
    H12("12", "12-hour"),
    H24("24", "24-hour");

    /** Whether the clock shows 24 hours, [system] being what the phone is set to. */
    fun is24(system: Boolean): Boolean = when (this) {
        System -> system
        H12 -> false
        H24 -> true
    }
}

/** Everything Orbit Launcher remembers. It lives in this app's own storage on this device and goes nowhere else. */
data class LauncherPrefs(
    /** "Use this device as a deck": full screen, and the screen stays awake on a charger. */
    val deckMode: Boolean = false,
    /** "Open the deck when turned sideways": a phone on its side is a full-screen deck, also under rotation lock. */
    val sidewaysDeck: Boolean = true,
    /** The sideways deck, once dark, draws once a second and asks for the slowest screen. */
    val deckOneHz: Boolean = false,
    /** "Keep the screen on while charging", for either deck. */
    val deckAwake: Boolean = true,
    /** What is drawn on a deck key, by the shortcut's handle: a pixel loop's id or a file of [dev.orbit.launcher.deck.KeyPictures]. */
    val keyPictures: Map<String, String> = emptyMap(),
    val sections: List<SectionSetting> = PrefsCodec.DEFAULT_SECTIONS,
    /** App keys ([dev.orbit.launcher.apps.AppEntry.key]) pinned to the home page, in order. */
    val favourites: List<String> = emptyList(),
    val clock: ClockStyle = ClockStyle.System,
    /** The "Set as home app" line was dismissed. */
    val homeHintDismissed: Boolean = false,
    /** "Suggest apps": the free places on home and the app list's first row are filled with likely next apps. Off keeps nothing of what is opened. */
    val suggest: Boolean = true,
    /** "Use notifications for suggestions". Counts only together with Android's notification access. */
    val suggestNotes: Boolean = false,
    /** App keys the user chose "Don't suggest this app" for. */
    val hidden: List<String> = emptyList(),
    /** What the suggestions are worked out from ([dev.orbit.launcher.apps.Suggest]). */
    val history: History = History(),
    /** Routines: the moments, their hours and apps, the marked places ([dev.orbit.launcher.routine.Routine]). The activity log is in its own file. */
    val routine: RoutineSettings = RoutineSettings(),
    /** Random, made on this device, never shown: what a Wi-Fi network's id is hashed with ([dev.orbit.launcher.routine.PlaceId]). Empty until first needed. */
    val placeSalt: String = "",
    /** The hand the phone is held in: home's buttons, the drawer's controls and the letter strip go on its side. */
    val hand: Hand = Hand.Right,
    /** Where the search bar sends what isn't an app here: Google, the phone's assistant or an assistant app. */
    val search: SearchTarget = SearchTarget.Google,
    /** The app drawer as a list or a grid. */
    val drawer: DrawerMode = DrawerMode.List,
    /** "Show my next meeting" under the clock (read from the phone's calendar once READ_CALENDAR is given). */
    val meeting: Boolean = true,
    /** The widgets on the glance page, top to bottom. */
    val widgets: List<dev.orbit.launcher.home.WidgetSlot> = emptyList(),
    /** Read from storage (false = these are still the defaults of a cold start). */
    val loaded: Boolean = false,
) {
    val shownSections: List<DeckSection> get() = sections.filter { it.on }.map { it.section }
}

/**
 * Stored values to settings and back, without Android. Whatever is stored may be old, cut off or edited by hand: an
 * unknown word is dropped, something missing gets its default, and nothing here can throw.
 */
object PrefsCodec {
    const val MAX_FAVOURITES = 6
    const val MAX_HIDDEN = 200
    /** Three decks full of keys; past that the picture set longest ago goes. */
    const val MAX_PICTURES = 36
    val DEFAULT_SECTIONS = DeckSection.entries.map { SectionSetting(it) }

    /** "agents,-shortcuts,playing": the order, a minus marks a hidden one. A section not named comes after, shown. */
    fun sections(raw: String?): List<SectionSetting> {
        val named = raw.orEmpty().split(',').mapNotNull { part ->
            val word = part.trim()
            DeckSection.entries.firstOrNull { it.id == word.removePrefix("-") }?.let { SectionSetting(it, !word.startsWith("-")) }
        }.distinctBy { it.section }
        return named + DEFAULT_SECTIONS.filter { d -> named.none { it.section == d.section } }
    }

    fun sections(list: List<SectionSetting>): String = list.joinToString(",") { (if (it.on) "" else "-") + it.section.id }

    /** One app key per line; no blanks, no repeats, at most [MAX_FAVOURITES]. */
    fun favourites(raw: String?): List<String> =
        raw.orEmpty().lineSequence().map { it.trim() }.filter { it.isNotEmpty() && it.length <= 400 }.distinct().take(MAX_FAVOURITES).toList()

    fun favourites(list: List<String>): String = list.joinToString("\n")

    fun clock(raw: String?): ClockStyle = ClockStyle.entries.firstOrNull { it.id == raw } ?: ClockStyle.System

    /** Apps kept out of the suggestions: one key per line, the latest [MAX_HIDDEN]. */
    fun hidden(raw: String?): List<String> =
        raw.orEmpty().lineSequence().map { it.trim() }.filter { it.isNotEmpty() && it.length <= 400 }.distinct().toList().takeLast(MAX_HIDDEN)

    fun hidden(list: List<String>): String = list.distinct().takeLast(MAX_HIDDEN).joinToString("\n")

    /** "<handle> <picture>" per line, the latest [MAX_PICTURES]: a handle that isn't one, or a picture nobody knows, is dropped. */
    fun keyPictures(raw: String?): Map<String, String> =
        raw.orEmpty().lineSequence().map { it.trim().split(' ') }.filter { it.size == 2 && Deck.isHandle(it[0]) && picture(it[1]) }
            .map { it[0] to it[1] }.toList().toMap(LinkedHashMap()).entries.toList().takeLast(MAX_PICTURES).associate { it.key to it.value }

    fun keyPictures(map: Map<String, String>): String = map.entries.toList().takeLast(MAX_PICTURES).joinToString("\n") { "${it.key} ${it.value}" }

    /** [map] with [picture] on [key], as the latest; null takes it off. */
    fun withPicture(map: Map<String, String>, key: String, picture: String?): Map<String, String> =
        (map - key).let { if (picture == null) it else it + (key to picture) }

    private fun picture(value: String): Boolean = PixelLoops.Loop.of(value) != null || KeyPictures.isName(value)

    /** [list] with the item at [index] moved one place up ([delta] -1) or down (+1); unchanged at an end. */
    fun <T> move(list: List<T>, index: Int, delta: Int): List<T> {
        val to = index + delta
        if (index !in list.indices || to !in list.indices) return list
        return list.toMutableList().apply { add(to, removeAt(index)) }
    }

    /** Pins [key] (at the end) or unpins it. Null when it can't be pinned because the row is full. */
    fun toggleFavourite(list: List<String>, key: String): List<String>? = when {
        key in list -> list - key
        list.size >= MAX_FAVOURITES -> null
        else -> list + key
    }

    /** Favourites whose app is still installed ([installed] keys), in their order. */
    fun present(favourites: List<String>, installed: Set<String>): List<String> = favourites.filter { it in installed }
}
