// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNull
import kotlin.test.assertTrue

class AgentMsgTest {
    private val now = Instant.parse("2026-11-14T10:00:00Z")
    private fun q(id: String, created: String, expires: String? = "2026-11-14T10:05:00Z", state: String = "open", urgent: Boolean = false, title: String = "Deploy?") =
        AgentMsg(id, "question", "Claude", title, options = listOf("Yes", "No"), state = state, expires = expires, created = created, urgent = urgent)
    private fun alert(id: String, created: String, urgent: Boolean = false, title: String = "Build broke") =
        AgentMsg(id, "alert", "Claude", title, level = "error", created = created, urgent = urgent)

    @Test fun decodesThePcsJson() {
        val list = decodeJsonOrNull<AgentMsgList>(
            """{"messages":[
              {"id":"a1b2","kind":"question","agent":"Claude","title":"Ship it?","body":"**Details**","options":["Yes","No"],"allowText":true,"urgent":true,
               "state":"open","expires":"2026-11-14T15:40:00.123456789+05:30","device":"Desk","created":"2026-11-14T15:30:00+05:30","read":false,"future":1},
              {"id":"c3","kind":"report","agent":"Codex","title":"Done","level":"success","state":"done","note":"Agents/Reports/2026-11-14 1530 Done.md",
               "device":"Desk","created":"2026-11-14T09:00:00Z","read":true},
              {"id":"d4","kind":"question","agent":"Claude","title":"Old","state":"answered","answer":"Yes","answeredBy":"Pixel","answeredAt":"2026-11-14T09:01:00Z",
               "device":"Desk","created":"2026-11-14T09:00:30Z","read":true}],"unread":1}""",
        )!!
        assertEquals(3, list.messages.size)
        assertEquals(1, list.unread)
        val m = list.messages[0]
        assertTrue(m.isQuestion && m.allowText && m.urgent)
        assertEquals(Instant.parse("2026-11-14T10:10:00.123456789Z"), m.expiresAt)
        assertEquals(Instant.parse("2026-11-14T10:00:00Z"), m.createdAt)
        assertEquals("Agents/Reports/2026-11-14 1530 Done.md", list.messages[1].note)
        assertNull(list.messages[1].expiresAt)
        assertEquals("Answered “Yes” on Pixel", AgentMsgs.stateLabel(list.messages[2], now))
    }

    // A form (PROTOCOL 67): its questions and answers decode; every question needs an answer it allows.
    @Test fun formsDecodeAndCheckTheirAnswers() {
        val m = decodeJsonOrNull<AgentMsg>(
            """{"id":"f1","kind":"question","title":"Release plan","body":"for old apps","details":"Two things.","options":["Ship it","Wait"],
               "questions":[{"question":"Deploy?","options":["Ship it","Wait"]},{"question":"Region?","details":"EU is quieter.","allowText":true}],
               "state":"open","expires":"2026-11-14T10:05:00Z","created":"2026-11-14T09:59:00Z"}""",
        )!!
        assertTrue(m.isForm)
        assertEquals("Two things.", m.details)
        assertFalse(m.questions[0].takesText)
        assertTrue(m.questions[1].takesText)
        assertNull(AgentMsgs.formProblem(m, listOf("Ship it", "Asia"), now))
        assertEquals("Answer question 2 first", AgentMsgs.formProblem(m, listOf("Ship it", " "), now))
        assertEquals("Question 1: choose one of its answers", AgentMsgs.formProblem(m, listOf("Maybe", "EU"), now))
        assertEquals("Answer every question", AgentMsgs.formProblem(m, listOf("Ship it"), now))
        val done = m.copy(state = "answered", answers = listOf("Ship it", ""), answeredBy = "Pixel")
        assertEquals("Answered 2 questions on Pixel", AgentMsgs.stateLabel(done, now))
        assertFalse(q("plain", "2026-11-14T09:59:00Z").isForm)
    }

    @Test fun deleteAllKeepsTheOpenQuestions() {
        val items = AgentMsgs.merge(mapOf("pc1" to ("Desk" to listOf(
            q("1", "2026-11-14T09:59:00Z"), q("2", "2026-11-14T09:00:00Z", state = "answered"), alert("3", "2026-11-14T08:00:00Z").copy(state = "done"),
        ))))
        assertEquals(setOf("2", "3"), AgentMsgs.deletable(items).map { it.msg.id }.toSet())
        // An older PC has no such route: its messages go one by one. A refusal or an unreachable PC is neither.
        assertEquals(listOf(404, 405), listOf(0, 200, 401, 403, 404, 405, 500).filter(AgentMsgs::noDeleteAll))
    }

    @Test fun mergesAcrossPcsNewestFirst() {
        val desk = listOf(q("1", "2026-11-14T09:59:00Z"), alert("2", "2026-11-14T08:00:00Z"), alert("2", "2026-11-14T08:00:00Z"))
        val laptop = listOf(alert("1", "2026-11-14T09:59:30+00:00"), alert("9", ""), q("3", "2026-11-14T11:30:00+02:00"))
        val all = AgentMsgs.merge(mapOf("pc-desk" to ("Desk" to desk), "pc-lap" to ("Laptop" to laptop)))
        // Same id on two PCs are two messages; a doubled one counts once; an unreadable time goes last; zones compare as instants.
        assertEquals(listOf("pc-lap/1", "pc-desk/1", "pc-lap/3", "pc-desk/2", "pc-lap/9"), all.map { it.key })
        assertEquals("Laptop", all.first().pcName)
        assertEquals(5, AgentMsgs.unread(all))
        assertEquals(listOf("pc-desk/1", "pc-lap/3"), AgentMsgs.filter(all, AgentFilter.Questions).map { it.key })
        assertEquals(listOf("pc-lap/1", "pc-desk/2", "pc-lap/9"), AgentMsgs.filter(all, AgentFilter.Alerts).map { it.key })
        assertTrue(AgentMsgs.filter(all, AgentFilter.Reports).isEmpty())
        assertEquals(all, AgentMsgs.filter(all, AgentFilter.All))
        assertTrue(AgentMsgs.merge(emptyMap()).isEmpty())
        // Ties (same second) keep a stable order.
        val tie = AgentMsgs.merge(mapOf("b" to ("B" to listOf(alert("x", "2026-11-14T08:00:00Z"))), "a" to ("A" to listOf(alert("y", "2026-11-14T08:00:00Z")))))
        assertEquals(listOf("a/y", "b/x"), tie.map { it.key })
        assertEquals("pc-desk" to "1", AgentMsgs.parseKey("pc-desk/1"))
        assertNull(AgentMsgs.parseKey("nokey"))
        assertNull(AgentMsgs.parseKey("pc/"))
    }

    @Test fun waitingQuestionsSoonestFirst() {
        val items = AgentMsgs.merge(mapOf("p" to ("P" to listOf(
            q("late", "2026-11-14T09:59:00Z", expires = "2026-11-14T12:00:00Z"), q("soon", "2026-11-14T09:00:00Z", expires = "2026-11-14T10:01:00Z"),
            q("over", "2026-11-14T09:00:00Z", expires = "2026-11-14T09:59:59Z"), q("done", "2026-11-14T09:00:00Z", state = "answered"), alert("a", "2026-11-14T09:59:59Z"),
        ))))
        assertEquals(listOf("soon", "late"), AgentMsgs.waiting(items, now).map { it.msg.id })
    }

    @Test fun stateLabels() {
        assertEquals("Waiting for your answer · 5:00 left", AgentMsgs.stateLabel(q("1", "2026-11-14T09:55:00Z"), now))
        assertEquals("Waiting for your answer", AgentMsgs.stateLabel(q("1", "2026-11-14T09:55:00Z", expires = null), now))
        // Past its time but the PC hasn't said so yet: closed here already.
        assertEquals("Expired without an answer", AgentMsgs.stateLabel(q("1", "2026-11-14T09:00:00Z", expires = "2026-11-14T09:59:00Z"), now))
        assertEquals("Expired without an answer", AgentMsgs.stateLabel(q("1", "2026-11-14T09:00:00Z", state = "expired"), now))
        assertEquals("Dismissed on Desk", AgentMsgs.stateLabel(q("1", "2026-11-14T09:00:00Z", state = "dismissed").copy(answeredBy = "Desk"), now))
        assertEquals("Answered “line one”", AgentMsgs.stateLabel(q("1", "2026-11-14T09:00:00Z", state = "answered").copy(answer = "line one\nline two"), now))
        assertEquals("Failed", AgentMsgs.stateLabel(alert("1", "2026-11-14T09:00:00Z"), now))
        assertEquals("Alert", AgentMsgs.stateLabel(alert("1", "").copy(level = ""), now))
        assertEquals("Done", AgentMsgs.stateLabel(AgentMsg("r", "report", level = "success"), now))
        assertEquals("Report", AgentMsgs.stateLabel(AgentMsg("r", "report", level = "info"), now))
        assertEquals("Question", AgentMsgs.kindLabel(q("1", "")))
        assertEquals("Urgent alert", AgentMsgs.kindLabel(alert("1", "", urgent = true)))
        assertEquals("Report", AgentMsgs.kindLabel(AgentMsg("r", "report")))
    }

    @Test fun countdown() {
        fun left(s: Long) = AgentMsgs.countdown(now.plusSeconds(s), now)
        assertNull(AgentMsgs.countdown(null, now))
        assertEquals("0:01 left", left(1))
        assertEquals("0:59 left", left(59))
        assertEquals("4:05 left", left(245))
        assertEquals("59:59 left", left(3599))
        assertEquals("1 h 0 min left", left(3600))
        assertEquals("23 h 59 min left", left(86_399))
        assertEquals("1 d left", left(86_400))
        assertEquals("Expired", left(0))
        assertEquals("Expired", left(-30))
        val m = q("1", "2026-11-14T09:55:00Z", expires = "2026-11-14T10:05:00Z")
        assertEquals(0.5f, AgentMsgs.remaining(m, now))
        assertEquals(0f, AgentMsgs.remaining(m, now.plusSeconds(3600)))
        assertEquals(1f, AgentMsgs.remaining(m, now.minusSeconds(3600)))
        assertNull(AgentMsgs.remaining(m.copy(expires = null), now))
        assertTrue(AgentMsgs.isOpen(m, now))
        assertFalse(AgentMsgs.isOpen(m, now.plusSeconds(300)))
        assertFalse(AgentMsgs.isOpen(alert("a", "").copy(state = "open"), now))
    }

    @Test fun matchesAlerts() {
        val msgs = listOf(
            q("old", "2026-11-14T09:00:00Z", title = "Deploy?"), q("new", "2026-11-14T09:59:00Z", title = "Deploy?"),
            alert("a", "2026-11-14T09:59:30Z", title = "Claude finished"), AgentMsg("r", "report", "Codex", "Tests", created = "2026-11-14T09:58:00Z"),
        )
        assertEquals("Claude: asks: Deploy?", AgentMsgs.alertTitle(msgs[0]))
        assertEquals("Claude finished", AgentMsgs.alertTitle(msgs[2])) // already starts with the agent's name
        assertEquals("Codex: report: Tests", AgentMsgs.alertTitle(msgs[3]))
        assertEquals("new", AgentMsgs.forAlert(msgs, "Claude: asks: Deploy?", now)?.id)
        assertEquals("a", AgentMsgs.forAlert(msgs, " Claude finished ", now)?.id)
        assertNull(AgentMsgs.forAlert(msgs, "Battery low", now))
        assertNull(AgentMsgs.forAlert(msgs, "Claude: asks: Deploy?", now.plusSeconds(3600))) // an old one isn't what this alert is about

    }

    @Test fun answersAndErrors() {
        val m = q("1", "2026-11-14T09:59:00Z")
        assertNull(AgentMsgs.answerProblem(m, "Yes", now))
        assertEquals("Choose one of the answers", AgentMsgs.answerProblem(m, "Maybe", now))
        assertNull(AgentMsgs.answerProblem(m.copy(allowText = true), "Maybe", now))
        assertEquals("Write an answer first", AgentMsgs.answerProblem(m.copy(allowText = true), "  ", now))
        assertEquals("This question is closed", AgentMsgs.answerProblem(m.copy(state = "answered"), "Yes", now))
        assertTrue("allow Notifications" in AgentMsgs.errorText(403, "forbidden", "Desk"))
        // 5.1.1: a refusal the PC words itself (approving a tool request) is shown as the PC says it
        assertEquals("Pixel isn't allowed approving what AI agents ask to run on this PC. To change it, on Desk: Orbithread → Settings → Paired devices → this phone.",
            AgentMsgs.errorText(403, "Pixel isn't allowed approving what AI agents ask to run on this PC", "Desk"))
        assertEquals("Desk isn't in reach", AgentMsgs.errorText(0, "timeout", "Desk"))
        assertEquals("This question is answered", AgentMsgs.errorText(409, "this question is answered", "Desk"))
        assertEquals("That message is gone", AgentMsgs.errorText(404, "no such message", "Desk"))
        assertTrue("Update Orbithread on Desk" in AgentMsgs.errorText(404, "404 page not found", "Desk"))
    }

    @Test fun togglesTasksWhereTheReaderShowsThem() {
        val note = "---\ntags: [a]\n---\n# List\n- [ ] one\n- plain\n```\n- [ ] in code\n```\n  * [x] two\r\n> - [ ] quoted\n1. [ ] three\n- [] not a task\n"
        val tasks = Markdown.parse(note).filterIsInstance<MdBlock.Item>().filter { it.checked != null }
        assertEquals(listOf(false, true, false), tasks.map { it.checked })
        assertEquals(note.replace("- [ ] one", "- [x] one"), Markdown.toggleTask(note, 0))
        assertEquals(note.replace("* [x] two", "* [ ] two"), Markdown.toggleTask(note, 1))
        assertEquals(note.replace("1. [ ] three", "1. [x] three"), Markdown.toggleTask(note, 2))
        assertNull(Markdown.toggleTask(note, 3))
        assertNull(Markdown.toggleTask("no tasks", 0))
        // Twice is where it started; the reader agrees with every step.
        val once = Markdown.toggleTask(note, 1)!!
        assertEquals(listOf(false, false, false), Markdown.parse(once).filterIsInstance<MdBlock.Item>().filter { it.checked != null }.map { it.checked })
        assertEquals(note, Markdown.toggleTask(once, 1))
    }

    // ---- PROTOCOL 42.6: back to the agent's app ----

    private fun withOpen(open: String) = decodeJsonOrNull<AgentMsgList>("""{"messages":[{"id":"a1","kind":"question","open":$open}]}""")!!.messages.single()

    @Test fun parsesAKnownOpen() {
        val m = withOpen("""{"kind":"t3code","env":"c20f","thread":"1a11","label":"Open in T3 Code","web":"https://app.t3.codes/threads/c20f/1a11","later":1}""")
        val o = m.openApp!!
        assertEquals("t3code", o.kind)
        assertEquals("Open in T3 Code", o.label)
        assertEquals("https://app.t3.codes/threads/c20f/1a11", o.web)
        assertEquals("1a11", o.thread)
    }

    @Test fun noOpenMeansNoButton() {
        assertNull(decodeJsonOrNull<AgentMsgList>("""{"messages":[{"id":"a1"}]}""")!!.messages.single().openApp)
    }

    @Test fun ignoresAnUnknownKind() {
        val m = withOpen("""{"kind":"cursor","thread":"x","label":"Open in Cursor","web":"https://cursor.example/x"}""")
        assertTrue(m.open != null)
        assertNull(m.openApp)
        assertNull(withOpen("""{"thread":"x","label":"Open"}""").openApp)
    }

    @Test fun dropsAWebLinkThatIsNotHttps() {
        listOf("http://app.t3.codes/x", "javascript:alert(1)", "t3code://threads/a/b", "", "https://", "https://a b").forEach { web ->
            val o = withOpen("""{"kind":"t3code","thread":"x","label":"Open in T3 Code","web":"$web"}""").openApp!!
            assertEquals("", o.web, web)
            assertEquals("Open in T3 Code", o.label)
        }
    }

    @Test fun aMissingLabelGetsTheKindsOwn() {
        assertEquals("Open in T3 Code", withOpen("""{"kind":"t3code","thread":"x"}""").openApp!!.label)
    }

    @Test fun openedTextIsThePcsOwn() {
        assertEquals("Opened in T3 Code", AgentMsgs.openedText(AgentOpenResult(true, text = "Opened in T3 Code"), "Desk", "Open in T3 Code"))
        assertEquals("Opens after you sign in", AgentMsgs.openedText(AgentOpenResult(true, locked = true, text = "Opens after you sign in"), "Desk", "Open in T3 Code"))
        assertEquals("Opens on Desk after you sign in", AgentMsgs.openedText(AgentOpenResult(true, locked = true), "Desk", "Open in T3 Code"))
        assertEquals("Opened in T3 Code", AgentMsgs.openedText(AgentOpenResult(true), "Desk", "Open in T3 Code"))
        assertEquals("T3 Code didn't open: boom", AgentMsgs.openErrorText(500, "T3 Code didn't open: boom", "Desk"))
        assertEquals("That message is gone", AgentMsgs.openErrorText(404, "no such message", "Desk"))
        assertTrue(AgentMsgs.openErrorText(409, "this message has no app to open", "Desk").contains("no app to open"))
    }
}
