// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.double
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.io.File
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class CrmTest {
    /** The cases TypeScript and Kotlin must agree on: agent/web/ui/src/lib/shared/crm-cases.json. */
    private val cases = File("../../agent/web/ui/src/lib/shared/crm-cases.json").let {
        assertTrue(it.exists(), "missing ${it.absolutePath}")
        Json.parseToJsonElement(it.readText()).jsonObject
    }
    private val today = cases.str("today")
    private val stages = cases["stages"]!!.strings()
    private val notes = cases.list("notes").map { n -> CrmNote(n.str("path"), VaultLocal.title(n.str("path"), n.str("content")), Crm.props(n.str("content"))) }
    private val paths = notes.map { it.path }
    private val links = VaultLinks(paths)
    private val resolve: CrmResolve = { t, from -> links.resolve(t, from) }
    private val records = Crm.recordsOf(notes.reversed()) // whatever order the notes come in

    private fun JsonObject.str(k: String) = this[k]!!.jsonPrimitive.content
    private fun JsonObject.list(k: String) = this[k]!!.jsonArray.map { it.jsonObject }.also { assertTrue(it.isNotEmpty(), k) }
    private fun JsonElement.strings() = jsonArray.map { it.jsonPrimitive.content }
    private fun value(e: JsonElement): CrmValue = when (e) {
        is JsonNull -> CrmValue.None
        is JsonArray -> CrmValue.Items(e.map(::value))
        is JsonPrimitive -> if (e.isString) CrmValue.Text(e.content) else e.booleanOrNull?.let(CrmValue::Bool) ?: CrmValue.Num(e.double)
        is JsonObject -> error("no maps in the cases")
    }
    private fun List<CrmRecord>.at() = map { it.path }
    private fun totals(o: JsonObject) = CrmTotals(o["count"]!!.jsonPrimitive.int, o["value"]!!.jsonPrimitive.double, o["noValue"]!!.jsonPrimitive.int)

    @Test fun readsPropertiesAndTitlesAsTheAgent() {
        cases.list("notes").forEachIndexed { i, n ->
            assertEquals(n["props"]!!.jsonObject.mapValues { value(it.value) }, notes[i].props, notes[i].path)
            assertEquals(n.str("title"), notes[i].title)
        }
    }

    @Test fun findsTheRecords() =
        assertEquals(cases.list("records").map { Triple(it.str("path"), it.str("kind"), it.str("title")) }, records.map { Triple(it.path, it.kind.type, it.title) })

    @Test fun resolvesAndWritesLinks() {
        for (c in cases.list("resolve")) assertEquals((c["path"] as JsonPrimitive).takeIf { it !is JsonNull }?.content, resolve(c.str("target"), c.str("from")), c.toString())
        for (c in cases.list("linkTo")) {
            assertEquals(c.str("link"), Crm.linkTo(c.str("path"), paths))
            assertEquals(c.str("path"), resolve(Crm.linkOf(CrmValue.Text(c.str("link")))!!.target, "Notes/Plain.md"))
        }
    }

    @Test fun groupsTheFollowUps() {
        val f = Crm.followUps(records, today)
        val want = cases["followUps"]!!.jsonObject.mapValues { it.value.strings() }
        assertEquals(want, mapOf("overdue" to f.overdue.at(), "today" to f.today.at(), "week" to f.week.at(), "later" to f.later.at(), "undated" to f.undated.at()))
        assertFalse(f.isEmpty)
    }

    @Test fun addsUpThePipeline() {
        val p = Crm.pipeline(records, stages)
        val want = cases["pipeline"]!!.jsonObject
        assertEquals(want.list("columns").map { it.str("stage") to totals(it) }, p.columns.map { it.stage to it.totals })
        assertEquals(totals(want["open"]!!.jsonObject), p.open)
    }

    @Test fun listsPeopleNotContactedLately() = assertEquals(cases["stale"]!!.strings(), Crm.stale(records, today).at())

    @Test fun findsLinkedRecords() {
        for (c in cases.list("linked")) {
            val l = Crm.linked(records.first { it.path == c.str("path") }, records, resolve)
            val got = mapOf("people" to l.people, "companies" to l.companies, "deals" to l.deals, "projects" to l.projects, "followUps" to l.followUps)
            assertEquals((c - "path").mapValues { it.value.strings() }, got.mapValues { it.value.at() }, c.str("path"))
        }
    }

    @Test fun setsOnlyThatProperty() {
        for (c in cases.list("setProp")) assertEquals(c.str("out"), Crm.setProp(c.str("in"), c.str("key"), value(c["value"]!!)), c.str("name"))
    }

    @Test fun writesNewRecords() {
        for (c in cases.list("newRecord")) assertEquals(c.str("out"), Crm.newRecord(Crm.kindOf(c.str("kind"))!!, c["props"]!!.jsonObject.mapValues { value(it.value) }, c.str("body")))
    }

    @Test fun keepsTheContactLog() {
        for (c in cases.list("logContact")) assertEquals(c.str("out"), Crm.logContact(c.str("in"), c.str("day"), c.str("text")), c.str("name"))
        for (c in cases.list("contactLog")) assertEquals(c.list2("entries"), Crm.contactLog(c.str("in")), c.str("name"))
    }
    private fun JsonObject.list2(k: String) = this[k]!!.jsonArray.map { CrmContact(it.jsonObject.str("date"), it.jsonObject.str("text")) }

    // ---- what only the phone has ----

    private fun t(s: String) = CrmValue.Text(s)
    private fun props(vararg p: Pair<String, CrmValue>) = mapOf(*p)
    private fun rec(path: String, props: Map<String, CrmValue>, title: String = path.substringAfterLast('/').removeSuffix(".md")) = Crm.recordsOf(listOf(CrmNote(path, title, props))).single()

    @Test fun readsFrontMatterAsTheAgent() {
        val p = Crm.props("---\n\"a: b\": 1\nlist: ['x, y', \"z\", 3, , true] # two\ncomment: text # said\nquoted: \"a # b\" # said\nphone: +15550100\nzero: 0555\nneg: -5.50\nexp: 1e3\nempty:\nnone: null\nyes: True\nblock: |\n  one\n  two\n- stray\nmaps:\n  - a: 1\nplain:\n- a\n-\nlast: '[[It''s]]'\nlast: again\n---\nbody: no\n")
        assertEquals(CrmValue.Num(1.0), p["a: b"])
        assertEquals(CrmValue.Items(listOf(t("x, y"), t("z"), CrmValue.Num(3.0), CrmValue.Bool(true))), p["list"])
        assertEquals(t("text"), p["comment"])
        assertEquals(t("a # b"), p["quoted"])
        assertEquals(t("+15550100"), p["phone"])
        assertEquals(t("0555"), p["zero"])
        assertEquals(CrmValue.Num(-5.5), p["neg"])
        assertEquals(CrmValue.Num(1000.0), p["exp"])
        assertEquals(CrmValue.None, p["empty"])
        assertEquals(CrmValue.None, p["none"])
        assertEquals(CrmValue.Bool(true), p["yes"])
        assertEquals(t("one\ntwo\n- stray"), p["block"])
        assertEquals(t("- a: 1"), p["maps"])
        assertEquals(CrmValue.Items(listOf(t("a"), CrmValue.None)), p["plain"])
        assertEquals(t("[[It's]]"), p["last"]) // the first one, which an edit changes too
        assertNull(p["body"])
        assertTrue(Crm.props("---\nnever: closed\n").isEmpty())
        assertTrue(Crm.props("").isEmpty())
    }

    @Test fun largeNumbersStayPlain() {
        assertEquals("---\nvalue: 12000000\n---\n", Crm.setProp("", "value", CrmValue.Num(1.2e7)))
        assertEquals("---\nvalue: 0\n---\n", Crm.setProp("", "value", CrmValue.Num(-0.0)))
        assertEquals("12000000", Crm.text(CrmValue.Num(1.2e7)))
        assertEquals("", Crm.text(CrmValue.Num(1.5)))
    }

    // The same cases as the dashboard's (agent/web/ui/test/crm.test.ts).
    private val sam = rec("CRM/People/Sam Lee.md", props("type" to t("person"), "aliases" to CrmValue.Items(listOf(t("Sammy"), t("SL")))))
    private fun notesOf(vararg n: CrmNote, of: CrmRecord = sam): List<String> {
        val l = VaultLinks(n.map { it.path } + of.path)
        return Crm.notesOf(of, n.toList()) { t, from -> l.resolve(t, from) }.map { it.path }
    }
    private fun note(path: String, props: Map<String, CrmValue> = emptyMap(), links: List<String> = emptyList(), mtime: Long = 0) = CrmNote(path, path, props, mtime, links)
    private fun list(vararg s: String) = CrmValue.Items(s.map(::t))

    @Test fun notesNameARecordInWith() {
        fun with(v: CrmValue) = notesOf(note("m.md", props("with" to v))).isNotEmpty()
        assertTrue(with(list("Ann", "Sam Lee")))
        assertTrue(with(list("sammy"))) // an alias
        assertTrue(with(list("SAM LEE ")))
        assertFalse(with(list("Sam"))) // a part of the name
        assertFalse(with(list("Sam Leeds")))
        assertTrue(with(list("[[Sam Lee|Sam]]")))
        assertFalse(with(list("[[Ann]]")))
        assertTrue(with(t("Sam Lee"))) // one text
        assertFalse(with(CrmValue.Num(3.0)))
        assertEquals(emptyList(), notesOf(note("m.md")))
        val shop = rec("x/file.md", props("type" to t("company"), "Aliases" to t("The Shop")), "Acme")
        for (w in listOf("the shop", "acme", "File")) assertEquals(1, notesOf(note("m.md", props("With" to t(w))), of = shop).size, w)
    }

    @Test fun notesThatLinkToARecordNewestFirst() {
        assertEquals(
            listOf("a.md", "d.md"),
            notesOf(
                note("a.md", links = listOf("Sam Lee")), note("b.md", links = listOf("Ann")),
                note("c.md", props("type" to t("deal"), "with" to t("Sam Lee")), listOf("Sam Lee")), // a record: shown with the linked ones
                note("d.md", props("type" to t("meeting")), listOf("CRM/People/Sam Lee")),
            ),
        )
        fun w(date: String? = null) = props("with" to t("Sam Lee")) + listOfNotNull(date?.let { "date" to t(it) })
        assertEquals(
            listOf("new.md", "b.md", "old.md", "u2.md", "u1.md"),
            notesOf(note("old.md", w("2026-01-01"), mtime = 9), note("u1.md", w(), mtime = 1), note("new.md", w("2026-12-01T10:00")), note("u2.md", w("soon"), mtime = 2), note("b.md", w("2026-01-01"))),
        )
    }

    @Test fun movingADueDateKeepsItsTime() {
        assertEquals("2027-01-05T09:30", Crm.movedDue(t("2027-01-04T09:30"), "2027-01-05"))
        assertEquals("2027-01-05", Crm.movedDue(t("2027-01-04"), "2027-01-05"))
        assertEquals("2027-01-05", Crm.movedDue(t("soon"), "2027-01-05"))
        assertEquals("2027-01-05", Crm.movedDue(CrmValue.None, "2027-01-05"))
    }

    @Test fun sortsAColumnByCloseDate() {
        fun deal(p: String, close: String?) = rec(p, props("type" to t("deal"), "stage" to t("lead")) + listOfNotNull(close?.let { "close" to t(it) }))
        assertEquals(listOf("a.md", "c.md", "b.md"), Crm.pipeline(listOf(deal("b.md", null), deal("c.md", "2027-03-01"), deal("a.md", "2027-02-01")), listOf("lead")).columns.single().records.at())
    }

    @Test fun aNewRecordNeverTakesAUsedName() {
        assertEquals("CRM/People/Ada Brook.md", Crm.freePath(CrmKind.PERSON, "_Ada: Brook", emptyList()))
        assertEquals("CRM/People/Ada Brook 3.md", Crm.freePath(CrmKind.PERSON, "Ada Brook", listOf("crm/people/ada brook.md", "CRM/People/Ada Brook 2.md")))
        assertNull(Crm.freePath(CrmKind.PERSON, " :: ", emptyList()))
        assertNotNull(Crm.recordKind(Crm.freePath(CrmKind.PERSON, "__x", emptyList())!!, props("type" to t("person"))))
    }

    @Test fun namesANewRecordByTheSharedCases() {
        for (c in cases.list("create")) {
            val kind = Crm.kindOf(c.str("kind"))!!
            val taken = c["taken"]!!.strings()
            assertEquals((c["path"] as JsonPrimitive).takeIf { it !is JsonNull }?.content, Crm.freePath(kind, c.str("title"), taken), c.str("name"))
            assertEquals(c.str("keep"), Crm.keptTitle(kind, c.str("title"), taken), c.str("name"))
        }
    }

    @Test fun findsATypedNameByTheSharedCases() {
        val found = cases.list("findRecords").map { rec(it.str("path"), props("type" to t(it.str("kind"))), it.str("title")) }
        for (c in cases.list("find")) assertEquals((c["path"] as JsonPrimitive).takeIf { it !is JsonNull }?.content, Crm.findRecord(found, CrmKind.COMPANY, c.str("typed"))?.path, c.str("typed"))
    }

    @Test fun aDealNamedLikeItsCompanyLeavesItsPeople() {
        val acme = rec("CRM/Companies/Acme.md", props("type" to t("company")))
        val ada = rec("CRM/People/Ada.md", props("type" to t("person"), "company" to t("[[Acme]]")))
        val taken = listOf(acme.path, ada.path)
        val path = Crm.freePath(CrmKind.DEAL, "Acme", taken)!!
        val deal = rec(path, props("type" to t("deal"), "company" to t(Crm.linkTo(acme.path, taken + path))), Crm.keptTitle(CrmKind.DEAL, "Acme", taken))
        val links = VaultLinks(taken + path)
        val l = Crm.linked(acme, listOf(acme, ada, deal)) { target, from -> links.resolve(target, from) }
        assertEquals(listOf(ada.path), l.people.at())
        assertEquals(listOf(path), l.deals.at())
    }

    @Test fun anExistingNoteOnlyGetsAType() {
        assertEquals("---\ntype: person\n---\nHi\n", Crm.addType("Hi\n", CrmKind.PERSON).content)
        assertEquals("---\nType: company\nx: 1\n---\n", Crm.addType("---\nType:\nx: 1\n---\n", CrmKind.COMPANY).content)
        Crm.addType("---\ntype: meeting\n---\n", CrmKind.PERSON).let { assertNull(it.content); assertEquals("meeting", it.other) }
        assertEquals("a, b", Crm.addType("---\ntype: [a, b]\n---\n", CrmKind.PERSON).other)
        assertEquals("---\ntype: Person\n---\n", Crm.addType("---\ntype: Person\n---\n", CrmKind.PERSON).content)
    }

    @Test fun formsShowNamesAndWriteLinks() {
        val ada = records.first { it.path == "CRM/People/Ada Brook.md" }
        val start = Crm.valuesOf(ada, records, resolve)
        assertEquals(mapOf("company" to "Acme", "role" to "", "phone" to "+15550100", "email" to "", "last_contact" to "2026-12-05"), start)
        fun change(kind: CrmKind, vararg v: Pair<String, String>, from: Map<String, String> = emptyMap()) = Crm.changeOf(kind, from + v, from, records, paths)
        assertEquals(CrmChange(emptyMap(), emptyList()), change(CrmKind.PERSON, from = start))
        // Only what was changed is written; an emptied field goes.
        assertEquals(props("phone" to CrmValue.None, "role" to t("Owner")), change(CrmKind.PERSON, "phone" to " ", "role" to " Owner ", from = start).props)
        assertEquals(props("company" to t("[[Cal.com]]")), change(CrmKind.PERSON, "company" to "cal.com").props)
        assertEquals(props("company" to t("[[CRM/Companies/Twin|Twin]]")), change(CrmKind.DEAL, "company" to "Twin").props) // another note has that name
        assertEquals(props("value" to CrmValue.Num(1200.5)), change(CrmKind.DEAL, "value" to "1200.5").props)
        // A company or person that isn't there is added first; what is about something must be picked.
        assertEquals(CrmChange(emptyMap(), listOf(Triple("company", CrmKind.COMPANY, "Brand New"))), change(CrmKind.PERSON, "company" to "Brand New"))
        assertEquals("About: pick one from the list", assertFailsWith<CrmInputError> { change(CrmKind.FOLLOW_UP, "about" to "Nobody") }.message)
        val same = records + rec("CRM/Follow-ups/Acme.md", props("type" to t("follow-up"))) // a follow-up of that name is not meant
        assertEquals(props("about" to t("[[Acme]]")), Crm.changeOf(CrmKind.FOLLOW_UP, mapOf("about" to "Acme"), emptyMap(), same, paths).props)
        assertEquals("Value: a plain number, such as 1200", assertFailsWith<CrmInputError> { change(CrmKind.DEAL, "value" to "12,000") }.message)
        assertFailsWith<CrmInputError> { change(CrmKind.PERSON, "company" to "::") }
    }

    @Test fun titlesUsedTwiceArePickedByPath() {
        val a = rec("a/Kim.md", props("type" to t("person")))
        val b = rec("b/Kim.md", props("type" to t("person")))
        assertEquals(listOf("Kim · a/Kim.md", "Kim · b/Kim.md"), Crm.choices(listOf(b, a)).map { it.label })
        assertEquals(b, Crm.findRecord(listOf(a, b), CrmKind.PERSON, "kim · b/kim.md"))
        assertNull(Crm.findRecord(listOf(a, b), CrmKind.COMPANY, "Kim"))
    }

    @Test fun optionsComeFromThePcElseTheUsualOnes() {
        assertEquals(stages, Crm.stages(CrmOptions()))
        val dbs = listOf(VaultDb("crm/deals", fields = listOf(VaultField("Stage", "select", listOf("new", "won")))), VaultDb("CRM/Projects"))
        assertEquals(CrmOptions(listOf("new", "won"), emptyList()), Crm.optionsOf(dbs))
        assertEquals(listOf("new", "won"), Crm.stages(Crm.optionsOf(dbs)))
        assertTrue(Crm.isSetUp(listOf("x.md", "crm/people/people.base")))
        assertFalse(Crm.isSetUp(listOf("CRM/People/Ada.md")))
    }

    @Test fun aKanbanViewIsTheBoard() {
        assertEquals("board", VaultBases.viewType("kanban"))
        assertEquals(listOf("board", "table", "list"), listOf("board", "table", "list").map(VaultBases::viewType))
    }
}
