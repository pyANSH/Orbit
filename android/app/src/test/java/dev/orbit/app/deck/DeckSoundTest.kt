// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.deck

import dev.orbit.shared.Device
import dev.orbit.shared.Media
import dev.orbit.shared.MediaControl
import dev.orbit.shared.PcDeck
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** Which PC the launcher's equalizer listens to. */
class DeckSoundTest {
    private fun pc(id: String, playing: Boolean) = Device(id = id, name = id, agent = true, online = true, media = Media(title = "Song", state = if (playing) MediaControl.PLAYING else MediaControl.PAUSED))

    @Test fun onlyAPlayingPcThatOffersLevels() {
        val can = PcDeck(bands = true)
        assertEquals("a", DeckSound.source(listOf(pc("a", true)), mapOf("a" to can)))
        assertNull(DeckSound.source(listOf(pc("a", false)), mapOf("a" to can)))
        assertNull(DeckSound.source(listOf(pc("a", true)), mapOf("a" to PcDeck())))
        assertNull(DeckSound.source(listOf(pc("a", true)), emptyMap()))
        assertNull(DeckSound.source(emptyList(), mapOf("a" to can)))
    }
}
