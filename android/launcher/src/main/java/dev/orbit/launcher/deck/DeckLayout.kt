// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

/**
 * How the deck fills a window, from its size alone: [panes] columns of sections side by side, each scrolling by
 * itself, [tiles] shortcut tiles per row inside a pane, and the room around them. A phone held upright is one column;
 * the same phone on its side, or a tablet on a stand, gets real columns, not a stretched one.
 */
data class DeckLayout(val panes: Int, val tiles: Int, val paddingDp: Int) {
    companion object {
        /** A tile is never narrower than this, so its label fits and a thumb hits it. */
        const val MIN_TILE_DP = 100
        const val MIN_PANE_DP = 300

        fun of(widthDp: Int, heightDp: Int): DeckLayout {
            val padding = when {
                widthDp >= 840 -> 32
                widthDp >= 600 -> 24
                else -> 20
            }
            val wide = widthDp > heightDp
            val panes = when {
                widthDp >= 1100 -> 3
                widthDp >= 840 -> 2
                wide && widthDp >= 2 * MIN_PANE_DP + 2 * padding -> 2
                else -> 1
            }
            val pane = (widthDp - 2 * padding - (panes - 1) * padding) / panes
            val tiles = (pane / MIN_TILE_DP).coerceIn(2, 5)
            return DeckLayout(panes, tiles, padding)
        }

        /**
         * [sections] in their order, dealt into [panes] columns: consecutive runs, the earlier columns taking the
         * extra one, so the first section is always top left and nothing is reordered behind the user's back.
         */
        fun <T> split(sections: List<T>, panes: Int): List<List<T>> {
            if (sections.isEmpty()) return emptyList()
            val n = panes.coerceIn(1, sections.size)
            val base = sections.size / n
            val extra = sections.size % n
            var i = 0
            return (0 until n).map { p -> val size = base + if (p < extra) 1 else 0; sections.subList(i, i + size).also { i += size } }
        }
    }
}
