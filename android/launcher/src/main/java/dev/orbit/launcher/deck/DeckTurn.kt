// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

/**
 * When the sideways deck is up, and what the window does for it. A phone turned on its side becomes the deck; a
 * tablet, which is on its side half the time anyway, keeps its pages.
 */
object DeckTurn {
    /** Smallest width in dp from which Android calls a device a tablet. */
    const val TABLET_DP = 600

    fun phone(smallestWidthDp: Int): Boolean = smallestWidthDp < TABLET_DP

    /** The full-screen deck shows: a phone on its side, with "Open the deck when turned sideways" on or used as a deck anyway. */
    fun shows(phone: Boolean, landscape: Boolean, setting: Boolean, deckMode: Boolean): Boolean = phone && landscape && (setting || deckMode)

    /** Turn with the sensor, also under Android's rotation lock: without it a locked phone would never get to the deck. */
    fun followsSensor(phone: Boolean, setting: Boolean): Boolean = phone && setting

    /** The system bars go away: in deck mode, and for the sideways deck unless a page with its own controls lies over it. */
    fun hidesBars(deckMode: Boolean, shown: Boolean, covered: Boolean): Boolean = deckMode || (shown && !covered)

    /** The screen stays on only for a deck, only on a charger, and only while that setting is on. */
    fun staysOn(deckMode: Boolean, shown: Boolean, charging: Boolean, setting: Boolean): Boolean = (deckMode || shown) && charging && setting

    /**
     * A quiet minute ends in the resting clock: in deck mode on either deck, and on the sideways deck of a phone in
     * everyday use while it is kept on (otherwise the screen turns off by itself). Never over an open page or sheet.
     */
    fun rests(deckMode: Boolean, onDeckPage: Boolean, shown: Boolean, staysOn: Boolean, covered: Boolean): Boolean =
        !covered && ((deckMode && (onDeckPage || shown)) || (shown && staysOn))
}
