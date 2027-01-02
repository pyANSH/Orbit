// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.util.Locale

// An agent's call read aloud (docs/PROTOCOL.md 40.1): once the user answers the call, the phone says the question and
// its answers with Android's own text-to-speech, and a spoken answer may be sent by saying "yes, send". What is read,
// which voice reads it, where it sounds and what counts as a yes are decided here; the sound itself is the app's.
object AgentCallVoice {
    /** The longest part of a question's details that is read; the rest is on the screen. */
    const val MAX_BODY = 700
    /** One piece handed to the text-to-speech at a time. */
    const val MAX_PIECE = 300

    const val ONLINE_ONLY = "Not read aloud: this phone’s voices for this language need the internet. Install an offline voice in Android’s text-to-speech settings."
    const val NO_VOICE = "Not read aloud: this phone has no text-to-speech voice for this language."
    const val IN_CALL = "Not read aloud: the phone is in a call."
    const val NO_EARPIECE = "This device has no earpiece. Tap Speaker to hear the question."
    const val FAILED = "This phone couldn’t read the question aloud."

    // ---- what is read ----

    /**
     * What is said for [shown], the call exactly as the screen shows it ([AgentCalls.onLockScreen] on a locked phone, so
     * nothing hidden there is ever said). Commands and code are named, not read. [more]: something waits for the unlock.
     */
    fun script(shown: AgentCallBody, more: Boolean = false): List<String> {
        val out = mutableListOf<String>()
        out += sentence("${shown.agent.ifBlank { "An agent" }} asks: ${plain(shown.title)}")
        val body = bodyText(shown.body)
        val cut = clip(body, MAX_BODY)
        if (cut.isNotEmpty()) out += pieces(cut)
        if (cut.length < body.length) out += "The rest is on the screen."
        if (shown.command.isNotBlank()) out += "The command is on the screen."
        if (more) out += "Unlock the phone for the details."
        if (shown.options.isNotEmpty()) {
            out += "The answers are:"
            shown.options.forEach { o -> plain(o).takeIf { it.isNotEmpty() }?.let { out += pieces(sentence(it)) } }
        }
        return out.flatMap { pieces(it) }.filter { p -> p.any { it.isLetterOrDigit() } }
    }

    /**
     * What is said for one line of a live call: its words (Markdown read as plain text, code named, not read), then the
     * answers it offers unless the line names them all already. Nothing to say = empty.
     */
    fun line(text: String, options: List<String> = emptyList()): List<String> {
        val said = bodyText(text)
        val out = mutableListOf<String>()
        if (said.isNotEmpty()) out += pieces(said)
        val heard = " ${AgentSpeech.phrase(said)} "
        val names = options.map { plain(it) }.filter { it.isNotEmpty() }
        if (names.isNotEmpty() && names.any { " ${AgentSpeech.phrase(it)} " !in heard }) out += pieces(sentence("You can say: ${names.joinToString(", ")}"))
        return out.filter { p -> p.any { it.isLetterOrDigit() } }
    }

    private fun bodyText(md: String): String = Markdown.parse(md).mapNotNull { b ->
        when (b) {
            is MdBlock.Heading -> sentence(spans(b.spans))
            is MdBlock.Paragraph -> sentence(spans(b.spans))
            is MdBlock.Item -> sentence(spans(b.spans))
            is MdBlock.Quote -> sentence(spans(b.spans))
            is MdBlock.Code -> "The code is on the screen."
            is MdBlock.Table -> "The table is on the screen."
            is MdBlock.Image, MdBlock.Rule -> null
        }
    }.filter { it.isNotEmpty() }.joinToString(" ")

    private fun spans(s: List<MdSpan>): String = plain(s.joinToString("") { it.text })

    private val url = Regex("""\bhttps?://\S+""", RegexOption.IGNORE_CASE)
    private val space = Regex("""\s+""")
    private fun plain(s: String): String = s.replace(url, "a link").replace("`", "").replace(space, " ").trim()
    private fun sentence(s: String): String = if (s.isEmpty() || s.last() in ".!?:;।…") s else "$s."

    /** [s] up to [max] characters, ending at a sentence or at least a word. */
    private fun clip(s: String, max: Int): String {
        if (s.length <= max) return s
        val head = s.take(max)
        val end = head.indexOfLast { it in ".!?।" }
        if (end >= max / 2) return head.take(end + 1)
        return head.substringBeforeLast(' ').trimEnd(',', ' ') + "."
    }

    /** [s] in pieces of at most [MAX_PIECE], cut after a sentence where there is one, else between words. */
    fun pieces(s: String): List<String> {
        val out = mutableListOf<String>()
        var rest = s.trim()
        while (rest.length > MAX_PIECE) {
            val head = rest.take(MAX_PIECE)
            val stop = head.indices.lastOrNull { head[it] in ".!?।" && (head.getOrNull(it + 1) == ' ') }?.plus(1)
            var at = stop ?: head.lastIndexOf(' ').takeIf { it > 0 } ?: MAX_PIECE
            if (at < rest.length && rest[at].isLowSurrogate()) at--
            out += rest.take(at).trim()
            rest = rest.drop(at).trim()
        }
        if (rest.isNotEmpty()) out += rest
        return out
    }

    // ---- which voice ----

    /** One of the text-to-speech's voices. [network]: it needs the internet. [installed]: its data is on the phone. */
    data class Voice(val name: String, val language: String, val country: String = "", val quality: Int = 0, val network: Boolean = false, val installed: Boolean = true)

    sealed interface Choice {
        data class Use(val voice: Voice) : Choice
        /** Only voices that need the internet: nothing is read, so the question never leaves the phone. */
        data object OnlineOnly : Choice
        data object None : Choice
    }

    /** The languages to read [text] in, best first: Hindi for Devanagari, else the phone's language, then English. */
    fun languages(text: String, phone: String): List<String> {
        val letters = text.count { it.isLetter() }
        val hindi = text.count { it in '\u0900'..'\u097F' && it.isLetter() }
        if (letters > 0 && hindi * 10 >= letters * 3) return listOf("hi")
        return listOf(phone.lowercase(Locale.ROOT), "en").distinct()
    }

    /** The voice for [text] on a phone set to [language] / [country]: only ever one that works without the internet. */
    fun choose(voices: List<Voice>, text: String, language: String, country: String): Choice {
        val langs = languages(text, language)
        for (l in langs) {
            voices.filter { iso2(it.language) == iso2(l) && it.installed && !it.network }
                .sortedWith(compareByDescending<Voice> { it.country.equals(country, ignoreCase = true) }.thenByDescending { it.quality }.thenBy { it.name })
                .firstOrNull()?.let { return Choice.Use(it) }
        }
        return if (voices.any { v -> langs.any { iso2(it) == iso2(v.language) } && v.network }) Choice.OnlineOnly else Choice.None
    }

    /** Some engines name languages with three letters ("eng"). */
    private fun iso2(l: String): String = when (val x = l.lowercase(Locale.ROOT)) {
        "eng" -> "en"; "hin" -> "hi"; "deu", "ger" -> "de"; "fra", "fre" -> "fr"; "spa" -> "es"; "ita" -> "it"; "por" -> "pt"
        else -> x
    }

    // ---- where it sounds ----

    enum class Route { Headset, Earpiece, Speaker }

    /** The speaker only when the user asked for it ([speaker]); else a connected headset, else the earpiece; null = none. */
    fun route(speaker: Boolean, headset: Boolean, earpiece: Boolean): Route? = when {
        speaker -> Route.Speaker
        headset -> Route.Headset
        earpiece -> Route.Earpiece
        else -> null
    }

    // ---- sending by voice ----

    /**
     * Answering this call lets something run (a command, a file edit, stopping a process): only a tap sends it. An
     * older PC doesn't say [AgentCallBody.approve]: a command, or an answer that allows something, tells as much.
     */
    fun tapOnly(call: AgentCallBody): Boolean =
        call.approve || call.command.isNotBlank() || call.options.any { o -> AgentSpeech.words(o).any { it in approvals } }

    private val approvals = setOf("allow", "approve", "approved", "permit", "accept", "run", "execute", "kill")

    private val yesSend = setOf(
        "yes send", "yes send it", "yes please send", "yes please send it", "yes send it please", "yes send please",
        "yeah send it", "yeah send", "yep send it", "yep send",
        "haan bhejo", "haan bhej do", "ha bhejo", "ha bhej do", "हाँ भेजो", "हां भेजो", "हाँ भेज दो", "हां भेज दो",
    )

    /** A clear "yes, send" and nothing else: a longer sentence with those words in it, or only "yes", is not one. */
    fun saysSend(heard: String): Boolean = AgentSpeech.phrase(heard) in yesSend
}
