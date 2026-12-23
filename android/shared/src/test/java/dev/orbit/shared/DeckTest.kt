// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import java.time.Instant
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

class DeckTest {
    private val now = Instant.parse("2026-12-16T10:00:00Z")
    private val pairing = "tok-" + "3f9c".repeat(8) // a made-up paired-PC token
    private val mac = "F8:DF:15:A1:B2:C3"

    private val desk = Device(
        id = "pc-desk-9a44", name = "Desk PC", kind = "pc", source = "agent", agent = true, online = true,
        host = "100.64.12.7", dns = "desk.tail1234.ts.net", port = 17800,
        network = NetInfo(type = "wifi", ssid = "HomeNet", lanIp = "192.168.1.20", tailscaleIp = "100.64.12.7"),
        wake = WakeInfo("24:00:00:00:9A:44", "192.168.1.255"), location = Location(52.5201, 13.4049),
        actions = listOf(Actions.LOCK, Actions.SHUTDOWN, Actions.LOGOFF, Actions.RING, Actions.VOLUME_SET, Actions.SLEEP),
        volume = Volume(42), media = Media(app = "Spotify", title = "Strobe", artist = "deadmau5", state = MediaControl.PLAYING,
            positionMs = 61_000, durationMs = 600_000, at = "2026-12-16T09:59:50Z", canPrev = true, canNext = true,
            art = MediaControl.ART_PREFIX + "QUJD"),
    )
    private val laptop = Device(id = "pc-laptop", name = "Laptop", kind = "laptop", source = "agent", agent = true, online = false, host = "100.64.12.9")
    private val self = Device(id = "android-77aa", name = "Pixel", kind = "phone", source = "self", online = true,
        media = Media(app = "YouTube Music", title = "Paused song", state = MediaControl.PAUSED))
    private val otherPhone = Device(id = "android-other", name = "Tablet", kind = "tablet", source = "report", online = true,
        media = Media(app = "VLC", title = "Film", state = MediaControl.PLAYING))
    private val buds = Device(id = "acc:bt:$mac", name = "Buds", kind = "earbuds", source = "accessory", parentId = desk.id, online = true,
        actions = listOf(Actions.RING))
    private val devices = listOf(desk, laptop, self, otherPhone, buds)

    private val night = Scene("scn-77", "Goodnight", "moon", listOf(SceneStep(deviceId = desk.id, action = Actions.SLEEP)))
    private val pins = listOf(
        QuickAction.AllPcs(Actions.LOCK), QuickAction.OnDevice(desk.id, Actions.SHUTDOWN), QuickAction.OnDevice(desk.id, Actions.LOGOFF),
        QuickAction.RunScene("scn-77"), QuickAction.OnDevice(buds.id, Actions.RING), QuickAction.SendClipboard,
    )

    private fun question(id: String, title: String = "Deploy to production?", expires: String? = "2026-12-16T10:05:00Z", options: List<String> = listOf("Yes", "No")) =
        AgentItem(desk.id, "Desk PC", AgentMsg(id, AgentMsg.QUESTION, "Claude", title, body = "The **tests** pass.\n\nShip it?", options = options,
            state = AgentMsg.OPEN, expires = expires, created = "2026-12-16T09:59:00Z", device = "desk.tail1234.ts.net"))

    private val home = HomeView(on = true, running = true, pc = "Desk PC", devices = listOf(
        HomeDevice("tuya-1", "Desk lamp", kind = SmartHome.LIGHT, state = HomeDeviceState(online = true, on = true, brightness = 60)),
        HomeDevice("tuya-2", "Heater plug", kind = SmartHome.PLUG, state = HomeDeviceState(online = true, on = false, power = 0.0)),
        HomeDevice("tuya-3", "Door", kind = SmartHome.SENSOR, state = HomeDeviceState(online = true, sensor = "closed")),
        HomeDevice("ha-1", "Reading", kind = SmartHome.SWITCH, readOnly = true, state = HomeDeviceState(online = true, on = true)),
        HomeDevice("tuya-4", "Hidden", kind = SmartHome.LIGHT, hidden = true),
    ), scenes = listOf(HomeScene("s1", "Movie")), cameras = listOf(HomeCamera("cam-1", "Porch")))

    private fun input(locked: Boolean = false, agents: List<AgentItem>? = listOf(question("m1")), auth: (QuickAction) -> Boolean = { false }) = DeckInput(
        devices = devices, scenes = listOf(night), pins = pins, locked = locked, needsAuth = auth, iconName = { "ic_$it" },
        agents = agents, homes = listOf(desk.id to home), accent = 0xFF60A5FA to 0xFF2563EB, now = now,
    )

    @Test fun offAndUnpairedSayOnlyThat() {
        val off = DeckBuild.snapshot(input().copy(off = true))
        assertEquals(DeckSnapshot(state = Deck.OFF, message = "Orbithread is off."), off)
        val none = DeckBuild.snapshot(input().copy(paired = false))
        assertEquals(Deck.UNPAIRED, none.state)
        assertTrue(none.shortcuts.isEmpty() && none.media.isEmpty() && none.agents.isEmpty() && none.home == null)
    }

    @Test fun noPcInReachSaysWhich() {
        val s = DeckBuild.snapshot(input().copy(devices = listOf(desk.copy(online = false), self)))
        assertEquals(Deck.UNREACHABLE, s.state)
        assertEquals("Desk PC isn't in reach.", s.message)
        assertTrue(s.shortcuts.isEmpty() && s.agents.isEmpty())
        val two = DeckBuild.snapshot(input().copy(devices = listOf(desk.copy(online = false), laptop, self)))
        assertEquals("None of your PCs is in reach.", two.message)
    }

    @Test fun buildsWhatTheDeckDraws() {
        val s = DeckBuild.snapshot(input())
        assertTrue(s.ok)
        assertEquals("", s.message)
        // accessories don't count; this phone isn't named
        assertEquals(DeckDevices(3, 4, listOf("Desk PC", "Tablet")), s.devices)

        assertEquals(listOf("Lock all PCs", "Shut down", "Sign out", "Goodnight", "Ring", "Send clipboard"), s.shortcuts.map { it.title })
        val (lock, shutdown, logoff, scene) = s.shortcuts
        assertTrue(!lock.hold && !lock.undoable && !lock.destructive && lock.available && !lock.needsOrbit)
        assertTrue(shutdown.destructive && shutdown.undoable && !shutdown.hold)
        assertTrue(logoff.destructive && logoff.hold && !logoff.undoable)
        assertFalse(scene.hold) // sleep isn't destructive
        assertTrue(s.shortcuts.last().needsOrbit) // the clipboard needs a window
        assertTrue(s.shortcuts.all { it.icon.startsWith("ic_") })

        // this phone and the PCs, playing first; never another phone's
        assertEquals(listOf("Desk PC", "Pixel"), s.media.map { it.device })
        val m = s.media[0]
        assertEquals(listOf("pc", "Strobe", "deadmau5"), listOf(m.kind, m.title, m.artist))
        assertTrue(m.playing && m.canNext && m.canPrev)
        assertEquals(Instant.parse("2026-12-16T09:59:50Z").toEpochMilli(), m.at)
        assertNotNull(m.art)
        assertNull(s.media[1].art)
        assertEquals("phone", s.media[1].kind)
        assertEquals(listOf(DeckVolume(Deck.handle(DeckBuild.K_DEVICE, desk.id), "Desk PC", 42, false)), s.volumes)

        // only what a deck switches: no sensor, read-only or hidden device, no camera
        assertEquals(listOf("Desk lamp", "Heater plug"), s.home!!.devices.map { it.name })
        assertEquals(60, s.home!!.devices[0].brightness)
        assertNull(s.home!!.devices[1].brightness)
        assertEquals("On · 60%", s.home!!.devices[0].line)
        assertEquals(listOf("Movie"), s.home!!.scenes.map { it.name })

        assertEquals(1, s.agentsWaiting)
        val a = s.agents.single()
        assertEquals(listOf("Claude", "Desk PC", "Deploy to production?", "The **tests** pass. Ship it?"), listOf(a.agent, a.pc, a.title, a.body))
        assertEquals(listOf("Yes", "No"), a.options)
        assertEquals(Instant.parse("2026-12-16T10:05:00Z").toEpochMilli(), a.expiresAt)
    }

    @Test fun nothingThatReachesAPcCrossesTheBoundary() {
        val agents = listOf(question("m1"), question("m2", title = "Use $pairing on 192.168.1.20?").let { it.copy(msg = it.msg.copy(title = "Second")) })
        val json = Deck.encode(DeckBuild.snapshot(input(agents = agents)))
        val secrets = listOf(
            pairing, desk.id, laptop.id, self.id, otherPhone.id, buds.id, mac, "100.64.12.7", "192.168.1.20", "192.168.1.255", "tail1234",
            "24:00:00:00:9A:44", "17800", "HomeNet", "52.52", "13.40", "tuya-1", "tuya-2", "cam-1", "s1\"", "scn-77", "m1", "m2",
            "host", "token", "tailscale", "lanIp", "ssid", "mac\"",
        )
        secrets.forEach { assertFalse(json.contains(it, ignoreCase = true), "the snapshot holds \"$it\": $json") }
        // the snapshot type has no field that could carry one: every key it writes is on this list
        val keys = Regex("\"([A-Za-z]+)\":").findAll(json).map { it.groupValues[1] }.toSet()
        assertEquals(emptySet(), keys - setOf(
            "v", "state", "message", "locked", "devices", "online", "total", "names", "shortcuts", "id", "title", "subtitle", "icon",
            "destructive", "hold", "undoable", "available", "needsOrbit", "run", "exit", "media", "device", "kind", "artist", "app", "playing",
            "positionMs", "durationMs", "at", "canPrev", "canNext", "art", "volumes", "level", "muted", "home", "pc", "name", "line",
            "on", "brightness", "scenes", "agents", "agent", "body", "options", "allowText", "urgent", "expiresAt", "agentsWaiting", "accentDark", "accentLight",
            // after v5.2: the launcher's home and glance page (names, counts, handles and words only)
            "glance", "lowestName", "lowestLevel", "needs", "unread", "reports", "reportsUnread", "working", "text",
            // the sideways deck: limits in percent (their ids are words like "5h", see limitsMergeAcrossPcs)
            "limits", "agentsWorking",
        ))
        Regex("\"id\":\"([^\"]*)\"").findAll(json).forEach { assertTrue(Deck.isHandle(it.groupValues[1]), it.value) }
    }

    @Test fun appLockKeepsAgentsAndHomeInOrbit() {
        val s = DeckBuild.snapshot(input(locked = true, auth = { it is QuickAction.OnDevice && it.action == Actions.SHUTDOWN }))
        assertTrue(s.locked && s.ok)
        assertTrue(s.agents.isEmpty())
        assertEquals(1, s.agentsWaiting)
        assertNull(s.home)
        assertEquals(listOf(false, true, false), s.shortcuts.take(3).map { it.needsOrbit })
        assertTrue(s.media.isNotEmpty()) // like Orbit's widgets
    }

    @Test fun agentsOffAndClosedQuestionsAreLeftOut() {
        assertEquals(0, DeckBuild.snapshot(input(agents = null)).agentsWaiting)
        val expired = question("old", expires = "2026-12-16T09:59:59Z")
        val s = DeckBuild.snapshot(input(agents = listOf(expired, question("m1"))))
        assertEquals(listOf(Deck.handle(DeckBuild.K_AGENT, "${desk.id}/m1")), s.agents.map { it.id })
    }

    @Test fun capsHoldHoweverMuchThereIs() {
        val long = "word ".repeat(400)
        val manyPins = (1..40).map { QuickAction.RunScene("scene-$it") }
        val manyScenes = (1..40).map { Scene("scene-$it", long) }
        val pcs = (1..12).map { desk.copy(id = "pc-$it", name = long, media = desk.media!!.copy(title = long, artist = long, art = MediaControl.ART_PREFIX + "A".repeat(30_000))) }
        val bigHome = HomeView(on = true, pc = long, scenes = (1..60).map { HomeScene("s$it", long) },
            devices = (1..200).map { HomeDevice("d$it", long, kind = SmartHome.LIGHT, state = HomeDeviceState(online = true, on = true, brightness = 300)) })
        val agents = (1..50).map { question("q$it", title = long, options = (1..30).map { o -> "$long $o" }) }
        val s = DeckBuild.snapshot(DeckInput(devices = pcs + self, scenes = manyScenes, pins = manyPins, agents = agents,
            homes = listOf("pc-1" to bigHome, "pc-2" to bigHome), now = now))
        assertEquals(Deck.MAX_SHORTCUTS, s.shortcuts.size)
        assertEquals(Deck.MAX_MEDIA, s.media.size)
        assertEquals(Deck.MAX_VOLUMES, s.volumes.size)
        assertEquals(Deck.MAX_HOME_DEVICES, s.home!!.devices.size)
        assertEquals(Deck.MAX_HOME_SCENES, s.home!!.scenes.size)
        assertEquals(Deck.MAX_AGENTS, s.agents.size)
        assertEquals(50, s.agentsWaiting)
        assertEquals(Deck.MAX_NAMES, s.devices.names.size)
        assertTrue(s.agents.all { it.options.size == Deck.MAX_OPTIONS && it.body.length <= Deck.BODY && it.title.length <= 120 })
        assertTrue(s.home!!.devices.all { it.brightness == 100 && it.name.length <= 40 })
        assertEquals(1, s.media.count { it.art != null })
        assertTrue(s.media.all { it.title.length <= Deck.TEXT })
        // art that is larger than Orbit ever sends is dropped, not passed on
        val huge = desk.copy(media = desk.media!!.copy(art = MediaControl.ART_PREFIX + "A".repeat(Deck.ART_CHARS)))
        assertNull(DeckBuild.snapshot(DeckInput(devices = listOf(huge), now = now)).media[0].art)
        assertTrue(Deck.encode(s).length < 100_000, "a full snapshot is ${Deck.encode(s).length} characters")
    }

    @Test fun clipKeepsOneLine() {
        assertEquals("a b c", Deck.clip("  a\n\nb\tc "))
        assertEquals("", Deck.clip(null))
        assertEquals("abcd…", Deck.clip("abcdefgh", 5))
        assertEquals(5, Deck.clip("abcdefgh", 5).length)
    }

    @Test fun snapshotAndResultSurviveTheTrip() {
        val s = DeckBuild.snapshot(input())
        assertEquals(s, Deck.snapshot(Deck.encode(s)))
        val r = DeckResult(ok = true, message = "Shutting down in 10 s", undo = listOf(Deck.handle(DeckBuild.K_DEVICE, desk.id)), undoMs = 5000)
        assertEquals(r, Deck.result(Deck.encode(r)))
        assertNull(Deck.snapshot("not json"))
        assertNull(Deck.snapshot(null))
        // a newer writer's extra fields are ignored, missing ones default
        val newer = Deck.snapshot("""{"v":1,"state":"ok","weather":{"t":21},"shortcuts":[{"id":"0123456789abcdef","title":"Lock","glow":true}]}""")!!
        assertEquals("Lock", newer.shortcuts.single().title)
        assertTrue(newer.shortcuts.single().available)
    }

    @Test fun versionRule() {
        assertTrue(Deck.readable(Deck.VERSION))
        assertFalse(Deck.readable(Deck.VERSION + 1))
        assertFalse(Deck.readable(0))
        assertEquals(Deck.VERSION + 1, Deck.snapshot("""{"v":${Deck.VERSION + 1},"state":"ok"}""")!!.v)
    }

    @Test fun actionsAreCheckedBeforeAnythingRuns() {
        val h = Deck.handle(DeckBuild.K_QUICK, "all:lock")
        assertEquals(DeckAction(type = Deck.QUICK, id = h), Deck.action(Deck.encode(DeckAction(type = Deck.QUICK, id = h))))
        assertNotNull(Deck.action("""{"type":"volume","id":"$h","value":100}"""))
        assertNotNull(Deck.action("""{"type":"refresh"}"""))
        assertNull(Deck.action("""{"type":"shell","id":"$h"}"""))
        assertNull(Deck.action("""{"type":"quick","id":"dev:shutdown:pc-desk"}""")) // a real id is not a handle
        assertNull(Deck.action("""{"type":"quick","id":"${h.uppercase()}"}"""))
        assertNull(Deck.action("""{"type":"volume","id":"$h","value":101}"""))
        assertNull(Deck.action("""{"type":"media","id":"$h","arg":"${"x".repeat(65)}"}"""))
        assertNull(Deck.action("""{"type":"undo","ids":["$h","nope"]}"""))
        assertNull(Deck.action("""{"id":"$h"}"""))
        assertNull(Deck.action("{\"type\":\"quick\",\"arg\":\"" + " ".repeat(3000) + "\"}"))
        assertNull(Deck.action(null))
    }

    @Test fun handlesAreStableOpaqueAndLeadBack() {
        val h = Deck.handle(DeckBuild.K_QUICK, pins[1].id)
        assertEquals(h, Deck.handle(DeckBuild.K_QUICK, pins[1].id))
        assertTrue(Deck.isHandle(h))
        assertFalse(h == Deck.handle(DeckBuild.K_DEVICE, pins[1].id))
        assertEquals(pins[1], DeckBuild.pin(h, pins))
        assertNull(DeckBuild.pin(h, pins - pins[1]))
        assertNull(DeckBuild.pin(Deck.handle(DeckBuild.K_QUICK, "dev:shutdown:pc-unknown"), pins))

        assertEquals(desk, DeckBuild.device(Deck.handle(DeckBuild.K_DEVICE, desk.id), devices))
        val homes = listOf(desk.id to home)
        val s = DeckBuild.snapshot(input())
        assertEquals(desk.id to home.devices[0], DeckBuild.homeDevice(s.home!!.devices[0].id, homes))
        assertEquals(desk.id to home.scenes[0], DeckBuild.homeScene(s.home!!.scenes[0].id, homes))
        // a sensor has a handle nobody was given, and it leads nowhere
        assertNull(DeckBuild.homeDevice(Deck.handle(DeckBuild.K_HOME, "${desk.id}/tuya-3"), homes))

        val item = question("m1")
        assertEquals(item, DeckBuild.agent(s.agents[0].id, listOf(item), now))
        assertNull(DeckBuild.agent(s.agents[0].id, listOf(item), now.plusSeconds(600))) // expired meanwhile
        assertEquals("No", DeckBuild.answer(item, 1))
        assertNull(DeckBuild.answer(item, 2))
        assertNull(DeckBuild.answer(item, null))
    }

    // ---- saved commands (PROTOCOL 57) ----

    private val deploy = PhoneCommand("d3pl0y", "Deploy the site", "globe", last = PhoneRun("run-8f2a41c09b7d", RunCommands.FAILED, exit = 3, ms = 2100, startedAt = "2026-12-16T09:58:00Z", mine = true))
    private val backup = PhoneCommand("b4ckup", "Back up photos", "database", oneTap = true, running = true, last = PhoneRun("run-77aa", RunCommands.RUNNING, ms = 9000))
    private val fresh = PhoneCommand("fr3sh", "Free disk space")
    private fun withCommands() = input().copy(
        pins = listOf(QuickAction.SavedCommand(desk.id, "d3pl0y"), QuickAction.SavedCommand(desk.id, "b4ckup"), QuickAction.SavedCommand(desk.id, "fr3sh"), QuickAction.AllPcs(Actions.LOCK)),
        commands = mapOf(desk.id to listOf(deploy, backup, fresh)),
    )

    @Test fun savedCommandsAreKeysWithTheirLastResult() {
        val (d, b, f, lock) = DeckBuild.snapshot(withCommands()).shortcuts
        assertEquals(listOf("Deploy the site", "Desk PC", "ic_${R.drawable.ic_globe}"), listOf(d.title, d.subtitle, d.icon))
        assertTrue(d.hold && d.available && !d.needsOrbit)
        assertEquals(RunCommands.FAILED to 3, d.run to d.exit)
        // marked safe for one tap; while it runs the key stays pressable (the press opens it in Orbit)
        assertTrue(!b.hold && b.available)
        assertEquals(RunCommands.RUNNING to null, b.run to b.exit)
        assertEquals("Desk PC · running", b.subtitle)
        assertEquals("" to null, f.run to f.exit)
        assertEquals("" to null, lock.run to lock.exit) // nothing but a command has a run
        // the way back from a key: the same pin, by its handle only
        assertEquals(QuickAction.SavedCommand(desk.id, "d3pl0y"), DeckBuild.pin(d.id, withCommands().pins))
    }

    @Test fun aCommandCrossesAsANameAnIconAndAResultOnly() {
        val json = Deck.encode(DeckBuild.snapshot(withCommands()))
        // its id, its PC, its run's id and when it ran stay in Orbit; the snapshot type has no field for its text,
        // shell, folder or output (the key list in nothingThatReachesAPcCrossesTheBoundary is the whole of it)
        listOf("d3pl0y", "b4ckup", "fr3sh", "run-8f2a41c09b7d", "run-77aa", "cmd:", desk.id, "2026-12-16T09:58", "output", "\"text\"", "shell", "\"dir\"")
            .forEach { assertFalse(json.contains(it, ignoreCase = true), "the snapshot holds \"$it\": $json") }
        // one key, whole: these are all the fields a command has outside Orbit
        val key = encodeJson(DeckBuild.snapshot(withCommands()).shortcuts[0])
        assertEquals(setOf("id", "title", "subtitle", "icon", "destructive", "hold", "undoable", "available", "needsOrbit", "run", "exit"),
            Regex("\"([A-Za-z]+)\":").findAll(key).map { it.groupValues[1] }.toSet())
    }

    @Test fun anOldLauncherReadsASnapshotWithCommandResults() {
        // fields it doesn't know are skipped; a new launcher reading an old Orbit gets no run
        val old = Deck.snapshot("""{"v":1,"state":"ok","shortcuts":[{"id":"0123456789abcdef","title":"Lock","hold":false}]}""")!!
        assertEquals("" to null, old.shortcuts[0].run to old.shortcuts[0].exit)
        val newer = Deck.snapshot("""{"v":1,"state":"ok","shortcuts":[{"id":"0123456789abcdef","title":"Deploy","run":"failed","exit":3,"later":"x"}]}""")!!
        assertEquals(RunCommands.FAILED to 3, newer.shortcuts[0].run to newer.shortcuts[0].exit)
    }

    // ---- The sideways deck: limits, work, sound levels ----

    private val at = now.epochSecond
    private fun limit(agent: String, heard: Long, used: Int, name: String = agent, resets: Long = at + 7800) =
        DeckLimit(agent, name, heard, listOf(DeckWindow("5h", "5 hours", used, resets)))

    @Test fun limitsMergeAcrossPcs() {
        val a = PcDeck(listOf(limit("codex", at - 10, 10), limit("claude", at - 100, 62, "Claude Code")), working = 2)
        val b = PcDeck(listOf(limit("claude", at - 5, 64, "Claude Code")), working = 1)
        val s = DeckBuild.snapshot(input().copy(decks = mapOf(desk.id to a, laptop.id to b)))
        assertEquals(listOf("claude" to 64, "codex" to 10), s.limits.map { it.agent to it.windows.single().used }) // the newest word per agent
        assertEquals(3, s.agentsWorking)
        assertEquals(s, Deck.snapshot(Deck.encode(s)))
        val json = Deck.encode(s)
        listOf(desk.id, laptop.id).forEach { assertFalse(json.contains(it)) }
        // nothing known, or an Orbit that doesn't say: no limits
        assertTrue(DeckBuild.snapshot(input()).limits.isEmpty())
        assertEquals(0, Deck.snapshot("""{"v":1,"state":"ok"}""")!!.agentsWorking)
    }

    @Test fun limitsFromAPcAreCheckedAndCut() {
        val odd = DeckLimit("claude", "Claude\n" + "x".repeat(90), at + 99_999, listOf(
            DeckWindow("5h", "", 340, at + 60), DeckWindow("week", "Week", -4, at + 9_999_999_999), DeckWindow("old", "Old", 50, at - 1),
            DeckWindow("<b>", "Markup", 5, at + 60), DeckWindow("open", "No date", 5, 0),
        ))
        val l = DeckLimits.clean(odd, at)!!
        assertEquals(listOf("5h", "week", "open"), l.windows.map { it.id }) // a reset that has passed and a bad id are gone
        assertEquals(listOf(100, 0, 5), l.windows.map { it.used })
        assertEquals(listOf(at + 60, 0L, 0L), l.windows.map { it.resetsAt })
        assertEquals("5h", l.windows[0].label)
        assertTrue(l.name.length <= 24 && '\n' !in l.name)
        assertEquals(at, l.at) // a clock that runs ahead doesn't win for ever
        assertNull(DeckLimits.clean(limit("claude", at, 5, resets = at - 1), at)) // nothing left to show
        assertNull(DeckLimits.clean(limit("../x", at, 5), at))
        assertEquals(Deck.MAX_LIMITS, DeckLimits.merge(listOf(PcDeck((1..9).map { limit("a$it", at, 1) })), at).size)
        assertEquals(DeckLimits.MAX_WORKING, DeckLimits.working(listOf(PcDeck(working = 5000), PcDeck(working = -3))))
    }

    @Test fun thePcsAnswerAsTheContractWritesIt() {
        val p = decodeJsonOrNull<PcDeck>("""{"limits":[{"agent":"claude","name":"Claude Code","at":1797300000,"windows":[{"id":"5h","label":"5 hours","used":62,"resetsAt":1797307800}],"later":1}],"working":2,"bands":true}""")!!
        assertEquals(62, p.limits.single().windows.single().used)
        assertEquals(2 to true, p.working to p.bands)
    }

    @Test fun bandFrames() {
        val hex = "00ff80" + "00".repeat(13)
        val f = DeckBands.parse(hex)!!
        assertEquals(16, f.size)
        assertEquals(listOf(0f, 1f), f.take(2))
        assertEquals(hex, DeckBands.encode(f))
        listOf(null, "", "00", "FF".repeat(16), "zz".repeat(16), "00".repeat(17), "0".repeat(31)).forEach { assertNull(DeckBands.parse(it), "$it") }
    }

    // ---- After v5.2: the launcher's home and glance page ----

    private fun report(id: String, read: Boolean = false) =
        AgentItem(desk.id, "Desk PC", AgentMsg(id, AgentMsg.REPORT, "Codex", "Tests pass", level = "success", created = "2026-12-16T09:58:00Z", read = read, device = "desk.tail1234.ts.net"))

    @Test fun unreadReportsCrossAsHandlesAndLeadBack() {
        val items = listOf(question("m1"), report("r1"), report("r2", read = true))
        val s = DeckBuild.snapshot(input(agents = items))
        assertEquals(1, s.reportsUnread)
        val r = s.reports.single()
        assertEquals(listOf("Codex", "Desk PC", "Tests pass", "success"), listOf(r.agent, r.pc, r.title, r.level))
        assertEquals("${desk.id}/r1", DeckBuild.report(r.id, items)?.key)
        assertNull(DeckBuild.report(s.agents.single().id, items)) // a question isn't a report
        // the app lock counts them and shows none
        val locked = DeckBuild.snapshot(input(locked = true, agents = items))
        assertTrue(locked.reports.isEmpty())
        assertEquals(1, locked.reportsUnread)
        // capped
        assertEquals(Deck.MAX_REPORTS, DeckBuild.snapshot(input(agents = (1..9).map { report("r$it") })).reports.size)
    }

    @Test fun workingPcsAreTheOnlineOnesInCodingMode() {
        val coding = desk.copy(codingMode = CodingMode(on = true))
        val s = DeckBuild.snapshot(input().copy(devices = listOf(coding, laptop.copy(codingMode = CodingMode(on = true)), self, buds)))
        assertEquals(listOf("Desk PC"), s.working) // the laptop is offline
        assertTrue(DeckBuild.snapshot(input()).working.isEmpty())
    }

    @Test fun glanceAndNeedsAreClippedAndCapped() {
        val g = DeckGlance(online = 2, total = 3, lowestName = "B".repeat(90), lowestLevel = 140, needs = 2, unread = 1)
        val s = DeckBuild.snapshot(input().copy(glance = g, needs = (1..9).map { DeckNeed("battery", "x".repeat(200)) }))
        assertEquals(100, s.glance?.lowestLevel)
        assertTrue(s.glance!!.lowestName.length <= 40)
        assertEquals(Deck.MAX_NEEDS, s.needs.size)
        assertTrue(s.needs.all { it.text.length <= 80 })
        // and an older launcher still reads the snapshot
        assertEquals(s.copy(glance = null, reports = emptyList(), reportsUnread = 0, working = emptyList(), needs = emptyList()).agents, Deck.snapshot(Deck.encode(s))!!.agents)
        assertNull(DeckBuild.snapshot(input().copy(off = true)).glance)
    }
}
