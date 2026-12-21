// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import dev.orbit.shared.OrbitJson
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.put

// Home is one scrolling page of sections ("blocks"). A look is a named starting arrangement with its own way of
// drawing them; the user can then reorder, hide and restyle each section and pick an accent. All of it is stored as
// one JSON value (UiPrefs `home_layout`) and read here, as plain functions the iPhone app mirrors
// (out/mobhome-spec.md). Reading never fails: unknown sections or styles are dropped, missing ones come back at their
// place in the look, a broken value gives the default.

/** A section of Home. [styles]: the ways it can be drawn, the first being nobody's special default. */
enum class HomeBlock(val id: String, val label: String, val styles: List<String>) {
    Header("header", "Greeting", listOf(HomeStyle.GREETING, HomeStyle.TITLE, HomeStyle.COMPACT)),
    Needs("needs", "Needs you", listOf(HomeStyle.CARDS)),
    Summary("summary", "At a glance", listOf(HomeStyle.TILES, HomeStyle.ROW)),
    Pc("pc", "Main PC", listOf(HomeStyle.CARD, HomeStyle.COMPACT)),
    Shortcuts("shortcuts", "Shortcuts", listOf(HomeStyle.CHIPS, HomeStyle.GRID, HomeStyle.LIST)),
    Devices("devices", "Devices", listOf(HomeStyle.LIST, HomeStyle.CARDS, HomeStyle.RINGS, HomeStyle.BATTERIES, HomeStyle.LINE)),
    /** What the PCs' routines did lately, home / away and the next one (RoutineLog); near the devices in every look. */
    Routines("routines", "Routines", listOf(HomeStyle.CARD)),
    /** The commands saved on the PCs that this phone may run (PROTOCOL 57); right after the shortcuts in every look. */
    Commands("commands", "Commands", listOf(HomeStyle.CARD)),
    Agents("agents", "Agents", listOf(HomeStyle.CARD)),
    Notes("notes", "Notes", listOf(HomeStyle.CARD));

    companion object {
        fun of(id: String?): HomeBlock? = entries.firstOrNull { it.id == id }
    }
}

/** Style ids as stored, and the words on their chips. */
object HomeStyle {
    const val GREETING = "greeting"
    const val TITLE = "title"
    const val COMPACT = "compact"
    const val CARDS = "cards"
    const val TILES = "tiles"
    const val ROW = "row"
    const val CARD = "card"
    const val CHIPS = "chips"
    const val GRID = "grid"
    const val LIST = "list"
    const val RINGS = "rings"
    const val BATTERIES = "batteries"
    const val LINE = "line"

    fun label(style: String): String = when (style) {
        GREETING -> "Large"
        TITLE -> "Title"
        COMPACT -> "Compact"
        CARDS -> "Cards"
        TILES -> "Tiles"
        ROW -> "Row"
        CARD -> "Card"
        CHIPS -> "Chips"
        GRID -> "Grid"
        LIST -> "List"
        RINGS -> "Rings"
        BATTERIES -> "Batteries"
        LINE -> "One line"
        else -> style
    }
}

/** How a look draws its sections: filled panels, outlined panels, or flat on the page with hairlines. */
enum class HomeSurface { Filled, Outlined, Flat }

/** One section's place in an arrangement. */
data class BlockSetting(val block: HomeBlock, val on: Boolean, val style: String)

private fun b(block: HomeBlock, style: String, on: Boolean = true) = BlockSetting(block, on, style)

/**
 * The six looks. Each sets the order and styles ([blocks], every section listed, the ones it leaves out with on =
 * false), and how it draws: [surface], corner [radius] (dp), [compact] density, and [board] (a two-column board: the
 * glance numbers four across, square shortcut tiles, Agents and Notes side by side as half tiles).
 */
enum class HomeLook(
    val id: String, val label: String, val about: String, val surface: HomeSurface, val radius: Int, val compact: Boolean,
    val board: Boolean, val blocks: List<BlockSetting>,
) {
    Overview(
        "overview", "Overview", "Status, actions, every device", HomeSurface.Filled, 16, compact = false, board = false,
        listOf(
            b(HomeBlock.Header, HomeStyle.TITLE), b(HomeBlock.Summary, HomeStyle.TILES), b(HomeBlock.Needs, HomeStyle.CARDS),
            b(HomeBlock.Pc, HomeStyle.CARD), b(HomeBlock.Shortcuts, HomeStyle.GRID), b(HomeBlock.Commands, HomeStyle.CARD), b(HomeBlock.Devices, HomeStyle.LIST),
            b(HomeBlock.Routines, HomeStyle.CARD), b(HomeBlock.Agents, HomeStyle.CARD), b(HomeBlock.Notes, HomeStyle.CARD),
        ),
    ),
    Focus(
        "focus", "Focus", "Only what needs you and your PC", HomeSurface.Filled, 24, compact = false, board = false,
        listOf(
            b(HomeBlock.Header, HomeStyle.GREETING), b(HomeBlock.Needs, HomeStyle.CARDS), b(HomeBlock.Pc, HomeStyle.CARD),
            b(HomeBlock.Shortcuts, HomeStyle.CHIPS), b(HomeBlock.Commands, HomeStyle.CARD), b(HomeBlock.Devices, HomeStyle.LINE),
            b(HomeBlock.Routines, HomeStyle.CARD), b(HomeBlock.Summary, HomeStyle.ROW, on = false), b(HomeBlock.Agents, HomeStyle.CARD, on = false),
            b(HomeBlock.Notes, HomeStyle.CARD, on = false),
        ),
    ),
    Board(
        "board", "Board", "Tiles on a two-column board", HomeSurface.Outlined, 20, compact = false, board = true,
        listOf(
            b(HomeBlock.Header, HomeStyle.TITLE), b(HomeBlock.Summary, HomeStyle.TILES), b(HomeBlock.Needs, HomeStyle.CARDS),
            b(HomeBlock.Pc, HomeStyle.CARD), b(HomeBlock.Agents, HomeStyle.CARD), b(HomeBlock.Notes, HomeStyle.CARD),
            b(HomeBlock.Shortcuts, HomeStyle.GRID), b(HomeBlock.Commands, HomeStyle.CARD), b(HomeBlock.Devices, HomeStyle.CARDS),
            b(HomeBlock.Routines, HomeStyle.CARD),
        ),
    ),
    Console(
        "console", "Console", "Dense lists, exact numbers", HomeSurface.Flat, 8, compact = true, board = false,
        listOf(
            b(HomeBlock.Header, HomeStyle.COMPACT), b(HomeBlock.Summary, HomeStyle.ROW), b(HomeBlock.Needs, HomeStyle.CARDS),
            b(HomeBlock.Pc, HomeStyle.COMPACT), b(HomeBlock.Devices, HomeStyle.LIST), b(HomeBlock.Routines, HomeStyle.CARD),
            b(HomeBlock.Shortcuts, HomeStyle.LIST), b(HomeBlock.Commands, HomeStyle.CARD),
            b(HomeBlock.Agents, HomeStyle.CARD), b(HomeBlock.Notes, HomeStyle.CARD),
        ),
    ),
    Rings(
        "rings", "Rings", "Your devices around Orbithread", HomeSurface.Filled, 20, compact = false, board = false,
        listOf(
            b(HomeBlock.Header, HomeStyle.COMPACT), b(HomeBlock.Devices, HomeStyle.RINGS), b(HomeBlock.Needs, HomeStyle.CARDS),
            b(HomeBlock.Routines, HomeStyle.CARD), b(HomeBlock.Pc, HomeStyle.COMPACT), b(HomeBlock.Shortcuts, HomeStyle.CHIPS), b(HomeBlock.Commands, HomeStyle.CARD),
            b(HomeBlock.Summary, HomeStyle.ROW, on = false), b(HomeBlock.Agents, HomeStyle.CARD, on = false),
            b(HomeBlock.Notes, HomeStyle.CARD, on = false),
        ),
    ),
    Cards(
        "cards", "Cards", "A card per device, as before", HomeSurface.Filled, 12, compact = false, board = false,
        listOf(
            b(HomeBlock.Header, HomeStyle.GREETING), b(HomeBlock.Devices, HomeStyle.CARDS), b(HomeBlock.Needs, HomeStyle.CARDS),
            b(HomeBlock.Routines, HomeStyle.CARD), b(HomeBlock.Pc, HomeStyle.CARD), b(HomeBlock.Shortcuts, HomeStyle.CHIPS), b(HomeBlock.Commands, HomeStyle.CARD), b(HomeBlock.Agents, HomeStyle.CARD),
            b(HomeBlock.Notes, HomeStyle.CARD), b(HomeBlock.Summary, HomeStyle.TILES, on = false),
        ),
    );

    fun setting(block: HomeBlock): BlockSetting = blocks.first { it.block == block }

    companion object {
        fun of(id: String?): HomeLook? = entries.firstOrNull { it.id == id }
    }
}

/**
 * The accent: online rings, charging, the unread badge and selected things. Works on dark and light ([dark] / [light]
 * ARGB). The colours that carry meaning (ok, warn, bad, danger) never change with it.
 */
enum class HomeAccent(val id: String, val label: String, val dark: Long, val light: Long) {
    Mint("mint", "Mint", 0xFF34D399, 0xFF059669),
    Blue("blue", "Blue", 0xFF60A5FA, 0xFF2563EB),
    Violet("violet", "Violet", 0xFFA78BFA, 0xFF7C3AED),
    Pink("pink", "Pink", 0xFFF472B6, 0xFFDB2777),
    Cyan("cyan", "Cyan", 0xFF22D3EE, 0xFF0891B2),
    Mono("mono", "Graphite", 0xFFE4E4E7, 0xFF3F3F46);

    companion object {
        fun of(id: String?): HomeAccent? = entries.firstOrNull { it.id == id }
    }
}

/** What Home shows and how: the [look] it started from, the [accent] and the sections in order. */
data class HomeLayout(val look: HomeLook, val accent: HomeAccent, val blocks: List<BlockSetting>) {

    fun setting(block: HomeBlock): BlockSetting = blocks.first { it.block == block }
    fun on(block: HomeBlock): Boolean = setting(block).on
    fun style(block: HomeBlock): String = setting(block).style

    /** The user changed the order, a switch or a style since picking [look] (the accent doesn't count). */
    val customised: Boolean get() = blocks != look.blocks

    /** Starts over from [next]'s arrangement; the accent stays. */
    fun withLook(next: HomeLook): HomeLayout = HomeLayout(next, accent, next.blocks)

    fun reset(): HomeLayout = withLook(look)

    fun withAccent(next: HomeAccent): HomeLayout = copy(accent = next)

    /** Turns [block] on or off; the greeting always stays. */
    fun toggle(block: HomeBlock, on: Boolean): HomeLayout =
        if (block == HomeBlock.Header) this else copy(blocks = blocks.map { if (it.block == block) it.copy(on = on) else it })

    /** Draws [block] as [style]; a style it doesn't have changes nothing. */
    fun withStyle(block: HomeBlock, style: String): HomeLayout =
        if (style !in block.styles) this else copy(blocks = blocks.map { if (it.block == block) it.copy(style = style) else it })

    /** Moves [block] by [by] places (Move up = -1); nothing passes the greeting, which stays first. */
    fun move(block: HomeBlock, by: Int): HomeLayout {
        val from = blocks.indexOfFirst { it.block == block }
        return if (from < 0) this else moveTo(from, from + by)
    }

    /** Moves the section at index [from] to index [to] (dragging); index 0 is the greeting's. */
    fun moveTo(from: Int, to: Int): HomeLayout {
        if (from !in blocks.indices || blocks[from].block == HomeBlock.Header) return this
        val target = to.coerceIn(1, blocks.lastIndex)
        if (target == from) return this
        val list = blocks.toMutableList()
        list.add(target, list.removeAt(from))
        return copy(blocks = list)
    }

    fun toJson(): String = buildJsonObject {
        put("v", VERSION)
        put("look", look.id)
        put("accent", accent.id)
        put("blocks", buildJsonArray {
            blocks.forEach { s -> add(buildJsonObject { put("id", s.block.id); put("on", s.on); put("style", s.style) }) }
        })
    }.toString()

    companion object {
        /** Format version of [toJson]. A newer one is read as far as it is understood. */
        const val VERSION = 1

        /** The 4.x / early 5.0 "Home style" value that meant the ring view. */
        const val LEGACY_RING = "ring"

        val DEFAULT = HomeLayout(HomeLook.Overview, HomeAccent.Mint, HomeLook.Overview.blocks)

        fun of(look: HomeLook, accent: HomeAccent = HomeAccent.Mint) = HomeLayout(look, accent, look.blocks)

        /**
         * Home's layout from the stored [json]. Nothing stored yet: the Rings look for someone who chose the ring view
         * before ([legacyStyle] = "ring"), else Overview. Unreadable: the default. Never throws.
         */
        fun read(json: String?, legacyStyle: String? = null): HomeLayout {
            if (json.isNullOrBlank()) return if (legacyStyle == LEGACY_RING) of(HomeLook.Rings) else DEFAULT
            val o = runCatching { OrbitJson.parseToJsonElement(json) as? JsonObject }.getOrNull() ?: return DEFAULT
            val look = HomeLook.of(o.str("look")) ?: return DEFAULT
            val accent = HomeAccent.of(o.str("accent")) ?: HomeAccent.Mint
            val stored = (o["blocks"] as? JsonArray).orEmpty().mapNotNull { e ->
                val item = e as? JsonObject ?: return@mapNotNull null
                val block = HomeBlock.of(item.str("id")) ?: return@mapNotNull null
                val style = item.str("style")?.takeIf { it in block.styles } ?: look.setting(block).style
                val on = (item["on"] as? JsonPrimitive)?.booleanOrNull ?: look.setting(block).on
                BlockSetting(block, on, style)
            }.distinctBy { it.block }
            return HomeLayout(look, accent, normalise(stored, look))
        }

        /**
         * Puts [stored] in shape: the greeting first and on, every section once, a missing one right after the
         * section it follows in [look] (or after the greeting) with the look's switch and style.
         */
        fun normalise(stored: List<BlockSetting>, look: HomeLook): List<BlockSetting> {
            val header = stored.firstOrNull { it.block == HomeBlock.Header }?.copy(on = true) ?: look.setting(HomeBlock.Header)
            val list = mutableListOf(header)
            list += stored.filter { it.block != HomeBlock.Header }
            look.blocks.forEachIndexed { i, s ->
                if (list.any { it.block == s.block }) return@forEachIndexed
                val before = look.blocks.subList(0, i).lastOrNull { prev -> list.any { it.block == prev.block } }?.block
                val at = before?.let { p -> list.indexOfFirst { it.block == p } + 1 } ?: 1
                list.add(at.coerceIn(1, list.size), s)
            }
            return list
        }

        /**
         * The rows Home draws for the sections [shown] in order: one section per row, except on a [HomeLook.board]
         * look, where Agents and Notes next to each other share a row as half tiles.
         */
        fun rows(shown: List<HomeBlock>, board: Boolean): List<List<HomeBlock>> {
            val half = setOf(HomeBlock.Agents, HomeBlock.Notes)
            val out = mutableListOf<List<HomeBlock>>()
            var i = 0
            while (i < shown.size) {
                val a = shown[i]
                val next = shown.getOrNull(i + 1)
                if (board && a in half && next != null && next in half) {
                    out += listOf(a, next)
                    i += 2
                } else {
                    out += listOf(a)
                    i++
                }
            }
            return out
        }

        private fun JsonObject.str(key: String): String? = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
    }
}
