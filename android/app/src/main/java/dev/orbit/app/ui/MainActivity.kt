// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalSharedTransitionApi::class)

package dev.orbit.app.ui

import android.Manifest
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.LocalActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.EnterExitState
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.SharedTransitionLayout
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.core.content.ContextCompat
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import dev.orbit.app.lock.AppLock
import dev.orbit.app.media.PhoneMedia
import dev.orbit.app.service.OrbitService
import dev.orbit.app.sync.BluetoothCollector
import dev.orbit.app.sync.granted
import dev.orbit.app.tel.TelConsent
import dev.orbit.shared.Actions
import dev.orbit.shared.Command
import dev.orbit.shared.Device
import dev.orbit.shared.MediaControl
import dev.orbit.shared.Quick
import dev.orbit.shared.QuickAction
import dev.orbit.shared.Releases
import dev.orbit.shared.Scene
import dev.orbit.shared.Suggestion
import kotlinx.coroutines.launch

/** FragmentActivity (a ComponentActivity) so BiometricPrompt can attach for "Lock Orbit". */
class MainActivity : FragmentActivity() {
    private val vm: MainViewModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge()
        super.onCreate(savedInstanceState)
        if (savedInstanceState == null) handle(intent)
        OrbitService.ensureRunning(this) // PROTOCOL 11: started on app launch (when "Run in background" is on)
        lifecycleScope.launch { repeatOnLifecycle(Lifecycle.State.STARTED) { vm.repo.refreshLoop() } }
        setContent { OrbitTheme { SystemBarIcons(window); LockGate { OrbitRoot(vm) } } }
    }

    /** V3-API 1: the live event stream runs while Orbit is visible. */
    override fun onStart() {
        super.onStart()
        vm.repo.startLive()
    }

    override fun onStop() {
        vm.repo.stopLive()
        super.onStop()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handle(intent)
    }

    /** orbit://pair links, widget / notification taps (EXTRA_DEVICE). */
    private fun handle(i: Intent?) {
        if (i == null) return
        val data = i.data
        if (i.action == Intent.ACTION_VIEW && data?.scheme == "orbit") vm.pair(data.toString(), external = true)
        i.getStringExtra(EXTRA_DEVICE)?.let { vm.openDevice.value = it }
        // docs/NOTES.md 6: an agent's alert (or a missed call) was tapped.
        i.getStringExtra(EXTRA_AGENT)?.let { key ->
            vm.openDevice.value = ROUTE_AGENT + key
            i.removeExtra(EXTRA_AGENT)
            // PROTOCOL 63: from a PC's Morning card, which hears that it was seen here.
            i.getStringExtra(EXTRA_MORNING)?.let { pc ->
                i.removeExtra(EXTRA_MORNING)
                val app = applicationContext
                lifecycleScope.launch { dev.orbit.app.agent.AgentMorningCard.seen(app, pc, key.substringAfter('/', "").ifEmpty { null }) }
            }
        }
        // A note to open by its vault path (an agent's checklist): Notes on that note; Back goes Home.
        i.getStringExtra(EXTRA_NOTE)?.takeIf { it.isNotBlank() }?.let { path ->
            vm.openDevice.value = ROUTE_NOTE + path
            i.removeExtra(EXTRA_NOTE)
        }
        // A saved command's key on the launcher's deck (PROTOCOL 57): its sheet on Home, with its run and output.
        i.getStringExtra(EXTRA_COMMAND)?.let { id ->
            (dev.orbit.shared.Quick.parse(id) as? QuickAction.SavedCommand)?.let { q ->
                vm.openDevice.value = null
                dev.orbit.app.data.PcCommands.get(this).show(q.pcId, q.commandId)
            }
            i.removeExtra(EXTRA_COMMAND)
        }
        if (i.getStringExtra(EXTRA_TAB) == "Settings") vm.openDevice.value = ROUTE_SETTINGS
        if (i.getStringExtra(EXTRA_TAB) == TAB_MEETINGS) vm.openDevice.value = ROUTE_MEETINGS
        if (i.getStringExtra(EXTRA_TAB) == TAB_CONTROL) vm.openDevice.value = ROUTE_CONTROL
    }

    companion object {
        const val EXTRA_DEVICE = "deviceId"
        /** v2 "open on this tab"; only "Settings" still means something. */
        const val EXTRA_TAB = "tab"
        internal const val ROUTE_SETTINGS = "\u0000settings"
        /** "Control from your PC" (CTRL-CONTRACT 6): the Permissions page at its row. */
        const val TAB_CONTROL = "Control"
        internal const val ROUTE_CONTROL = "\u0000control"
        /** Meetings (a phone recording's notification: recording, sending, notes ready). */
        const val TAB_MEETINGS = "Meetings"
        internal const val ROUTE_MEETINGS = "\u0000meetings"
        /** The agent inbox, on message `pcId/msgId` when one follows ("" = the list). */
        const val EXTRA_AGENT = "agentMsg"
        /** With [EXTRA_AGENT]: the PC whose Morning card was tapped. */
        const val EXTRA_MORNING = "agentMorning"
        /** A saved command's Quick id (`cmd:<commandId>:<pcId>`): Home with that command's sheet open. */
        const val EXTRA_COMMAND = "savedCommand"
        internal const val ROUTE_AGENT = "\u0000agent:"
        /** Open this note of the vault (its path, e.g. `Checklists/Pack for the trip.md`): [openNoteIntent]. */
        const val EXTRA_NOTE = "notePath"
        internal const val ROUTE_NOTE = "\u0000note:"

        /** Opens Orbit on the note at vault [path] (fetched first when the phone doesn't hold it yet). */
        fun openNoteIntent(context: android.content.Context, path: String): Intent =
            Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                .putExtra(EXTRA_NOTE, path)
    }
}

private const val HOME = "home"
private const val SETTINGS = "settings"
private const val PERMISSIONS = "permissions"
private const val DEVICE = "device:"
private const val AGENTS = "agents:" // the agent inbox (AgentScreen); + `pcId/msgId` to open one message
private const val NOTE = "note:" // Notes on one note (a report opened from the agent inbox)
private const val NOTES = "notes:" // Orbit Notes (NotesScreen); + the PC it was opened from, or nothing from Home
private const val HOME_NOTE = "homenote:" // Notes on one note opened from Home's Notes section
private const val MEETINGS = "meetings:" // Meetings (MEET); + the meeting open, or nothing for the list
private const val FIND = "find:" // Find my devices (FindScreen); + the device to open on, or nothing for the list
private const val MEETING_NOTE = "meetnote:" // Notes on a meeting's note, from Meetings; + `meetingId\npath`

@Composable
private fun OrbitRoot(vm: MainViewModel) {
    val context = LocalContext.current
    val activity = LocalActivity.current
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    val haptics = rememberHaptics()
    val state by vm.state.collectAsStateWithLifecycle()
    val settings by vm.settings.collectAsStateWithLifecycle()
    val toast by vm.toast.collectAsStateWithLifecycle()
    val busy by vm.busy.collectAsStateWithLifecycle()
    val feedback by vm.feedback.collectAsStateWithLifecycle()
    val signals by vm.signals.collectAsStateWithLifecycle()
    val undo by vm.undo.collectAsStateWithLifecycle()
    val retrying by vm.refreshing.collectAsStateWithLifecycle()
    val openRequest by vm.openDevice.collectAsStateWithLifecycle()
    val calls by vm.calls.collectAsStateWithLifecycle()
    // Turn Orbit off (service/OrbitPower.kt): Home becomes "Orbit is off"; Settings can still be read and changed.
    val orbitOff by vm.orbitOff.collectAsStateWithLifecycle()
    val powerBusy by vm.powerBusy.collectAsStateWithLifecycle()
    var askOff by remember { mutableStateOf(false) }
    val consentList by vm.consents.collectAsStateWithLifecycle()
    val ringing by vm.ringing.collectAsStateWithLifecycle()
    val contacts by vm.contacts.collectAsStateWithLifecycle()
    val labsScreen by vm.labsScreen.collectAsStateWithLifecycle()
    val pcOff by vm.repo.pcFeaturesOff.collectAsStateWithLifecycle()
    // Set up Orbit on Home turns features on with the Features page's switch; remembered here, above the routes, so a
    // disclosure or permission prompt it starts outlives a move to another screen.
    val featureSet = rememberFeatureSetter(vm)

    var route by rememberSaveable { mutableStateOf(HOME) }
    var paletteOpen by rememberSaveable { mutableStateOf(false) }
    var addMode by rememberSaveable { mutableStateOf<AddMode?>(null) }
    var pickShortcut by rememberSaveable { mutableStateOf(false) }
    var settingsFocus by rememberSaveable { mutableStateOf<String?>(null) }
    var renaming by rememberSaveable { mutableStateOf<String?>(null) }
    // Permissions (route) opened from Settings goes back there; from anywhere else, Home.
    var permsFromSettings by rememberSaveable { mutableStateOf(false) }
    // The row Permissions opens at (a feature's notice), or null.
    var permsFocus by rememberSaveable { mutableStateOf<String?>(null) }
    // Permissions over onboarding (a dialog: onboarding isn't part of the navigation).
    var onboardingPerms by rememberSaveable { mutableStateOf(false) }
    // The guide opened by itself after an update: the last version seen before it ("" = never recorded).
    var guideSince by rememberSaveable { mutableStateOf<String?>(null) }
    var removing by rememberSaveable { mutableStateOf<String?>(null) }
    val radial = remember { RadialState() }
    // Home's scroll position and opening motion (HomeMemory): here, outside the screen transition, so Back from a device
    // screen returns to where the user left and the opening plays once per start.
    val homeMemory = rememberHomeMemory()

    LaunchedEffect(openRequest) {
        val id = openRequest ?: return@LaunchedEffect
        route = when {
            id == MainActivity.ROUTE_SETTINGS -> SETTINGS
            id == MainActivity.ROUTE_CONTROL -> { permsFromSettings = false; permsFocus = "control"; PERMISSIONS }
            id == MainActivity.ROUTE_MEETINGS -> MEETINGS
            id.startsWith(MainActivity.ROUTE_AGENT) -> AGENTS + id.removePrefix(MainActivity.ROUTE_AGENT)
            id.startsWith(MainActivity.ROUTE_NOTE) -> HOME_NOTE + id.removePrefix(MainActivity.ROUTE_NOTE)
            else -> DEVICE + id
        }
        paletteOpen = false; addMode = null
        vm.openDevice.value = null
    }
    // Agent messages (docs/NOTES.md 6): the unread badge is brought up to date whenever Orbit comes to the front.
    androidx.lifecycle.compose.LifecycleEventEffect(androidx.lifecycle.Lifecycle.Event.ON_RESUME) {
        dev.orbit.app.agent.AgentInbox.get(context).requestRefresh()
    }
    LaunchedEffect(Unit) {
        vm.haptic.collect { if (it == HapticKind.Confirm) haptics.confirm() else haptics.reject() }
    }

    // Permissions are asked when the feature that needs them is turned on, never on their own when Home opens.
    // Nearby devices (Android 12+) missing while a Bluetooth feature is set up (earbuds or a watch picked to show, a
    // Bluetooth tag, a remembered accessory), so it was allowed once and later taken away: one dismissible notice on
    // Home that opens the Permissions page at its row. Nobody who never set one up is asked. Adding a Bluetooth device
    // asks in place (requestBt): that screen can't do anything without it.
    val prefs = remember { UiPrefs.get(context) }
    var btGranted by remember { mutableStateOf(BluetoothCollector.hasPermission(context)) }
    var btNoticeDismissed by remember { mutableStateOf(prefs.flag("bt_notice_dismissed")) }
    val btAsker = rememberPermAsker()
    val btLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        btAsker.noteResults()
        btGranted = BluetoothCollector.hasPermission(context)
        if (btGranted) vm.refresh()
    }
    val requestBt: () -> Unit = {
        permissionEntries(context).firstOrNull { it.id == "bluetooth" }?.let { e -> btAsker.grant(e) { btLauncher.launch(it) } }
    }
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { btGranted = BluetoothCollector.hasPermission(context) }
    val btBanner: (@Composable () -> Unit)? = when {
        Build.VERSION.SDK_INT >= 31 && !btGranted && !btNoticeDismissed && settings?.let { bluetoothInUse(context, it) } == true -> {
            {
                NoticeCard("Allow Nearby devices to show earbud and watch battery.", "Permissions",
                    { permsFromSettings = false; permsFocus = "bluetooth"; route = PERMISSIONS },
                    { prefs.setFlag("bt_notice_dismissed"); btNoticeDismissed = true })
            }
        }
        else -> null
    }

    // Pairing QR scan (QrScanner.kt): Orbit's own scanner needs the camera, asked here when it is missing (also on the
    // Permissions page). Refused: one sentence pointing to the other way to pair.
    var scanning by rememberSaveable { mutableStateOf(false) }
    val camAsker = rememberPermAsker()
    val camLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
        camAsker.noteResults()
        if (granted(context, Manifest.permission.CAMERA)) scanning = true
        else vm.toast("Scanning needs the camera. Or pair with Enter address and code.", false)
    }
    val scan: () -> Unit = {
        if (granted(context, Manifest.permission.CAMERA)) scanning = true
        else permissionEntries(context).firstOrNull { it.id == "camera" }?.let { e ->
            // Android no longer asks once the camera was refused for good: grant() opens its settings page, so say why
            // (a system toast, since Orbit's own is hidden behind that page).
            if (e.blocked) android.widget.Toast.makeText(context, "Allow Camera here to scan a pairing code", android.widget.Toast.LENGTH_LONG).show()
            camAsker.grant(e) { camLauncher.launch(it) }
        }
    }
    val pins = remember(settings, state) { vm.pins(settings, state) }

    // "Lock Orbit → also for power actions & screen control" asks for biometrics first.
    val withAuth: (Boolean, String, () -> Unit) -> Unit = { needed, title, run ->
        val fa = activity as? FragmentActivity
        if (fa != null && needed) AppLock.authenticate(fa, title, "Confirm it's you") { ok -> if (ok) run() } else run()
    }
    val openScreen: (Device, Boolean) -> Unit = { d, touchpad -> context.startActivity(ScreenActivity.intent(context, d.id, touchpad)) }
    val run: (Device, String) -> Unit = { d, action ->
        withAuth(AppLock.needsActionAuth(context, settings, action), Actions.confirmText(action, d.name, d.customActions)) {
            if (Actions.isScreen(action)) openScreen(d, action == Actions.TOUCHPAD) else vm.act(d, action)
        }
    }
    val runQuick: (QuickAction, Int, Boolean) -> Unit = { q, delaySec, alsoToast ->
        when {
            q is QuickAction.SendClipboard -> vm.sendClipboard(context.getSystemService(ClipboardManager::class.java)?.primaryClip, alsoToast = alsoToast)
            q is QuickAction.OnDevice && Actions.isScreen(q.action) -> state.device(q.deviceId)?.let { run(it, q.action) }
            // A saved command (PROTOCOL 57) runs in its sheet, where it can be watched and stopped.
            q is QuickAction.SavedCommand -> {
                val name = Quick.describe(q, state.devices, state.scenes).name
                withAuth(AppLock.needsQuickAuth(context, settings, q, state.scenes), "Run $name?") {
                    dev.orbit.app.data.PcCommands.get(context).startAndShow(q.pcId, q.commandId)
                }
            }
            else -> {
                val name = Quick.describe(q, state.devices, state.scenes).name
                withAuth(AppLock.needsQuickAuth(context, settings, q, state.scenes), "$name?") { vm.runQuick(q, delaySec, alsoToast = alsoToast) }
            }
        }
    }
    val media = remember(vm) {
        MediaCallbacks(
            control = { d, a, pos -> vm.mediaControl(d, a, pos) },
            outputs = { d -> vm.audioOutputs(d) },
            setOutput = vm::setAudioOutput,
            phoneOutput = { d -> if (d.id == vm.state.value.selfId) PhoneMedia.openOutputSwitcher(context) else vm.mediaControl(d, MediaControl.OUTPUT_PICKER) },
        )
    }
    val onScene: (Scene) -> Unit = { scene -> withAuth(AppLock.needsSceneAuth(context, settings, scene), "Run ${scene.label}?") { vm.runScene(scene) } }
    val callNumber: (String, String) -> Unit = { name, number ->
        val from = callPhones(state).firstOrNull { it.id == settings?.lastCallFrom }
        if (from != null) vm.callVia(from.id, from.name, number, name) else callHere(context, number)
    }
    val onCommand: (Suggestion) -> Unit = { sg ->
        when (val cmd = sg.command) {
            is Command.Run -> runQuick(cmd.action, cmd.delaySec, true)
            is Command.Open -> route = DEVICE + cmd.deviceId
            is Command.Call -> callNumber(cmd.name, cmd.number)
            is Command.Text -> textHere(context, cmd.number)
            is Command.Setting -> when (cmd.id) {
                "pair" -> scan()
                "add" -> addMode = AddMode.Menu
                "quick" -> pickShortcut = true
                "permissions" -> { permsFromSettings = false; permsFocus = null; route = PERMISSIONS }
                "find" -> route = FIND
                else -> { route = SETTINGS; settingsFocus = cmd.id }
            }
        }
    }
    LaunchedEffect(paletteOpen) { if (paletteOpen && contacts == null && hasContacts(context)) vm.loadContacts() }

    // Navigation: Home ↔ Device / Settings. Deliberately plain (v3 "back quits / gets stuck" fix):
    //  - one source of truth ([route]); the transition just follows it, nothing else drives an animation;
    //  - Back is a plain BackHandler that is enabled exactly when there is a screen to go back from. Overlays (palette,
    //    radial menu, sheets, dialogs) register their own handlers later, so they win while shown, and a stale overlay
    //    flag can never make Back fall through and quit;
    //  - every navigation is a new [Page], so the screen being navigated TO is always the top layer. With plain route
    //    keys, a transition reversed mid-way (open, then a quick Back) kept the fading-out screen on top, and it
    //    swallowed every tap until its animation ended ("stuck").
    val pageIds = remember { intArrayOf(0) }
    val page = remember(route) { Page(route, pageIds[0]++) }
    LaunchedEffect(route) { radial.close() }
    BackHandler(enabled = route != HOME) { route = if (route == PERMISSIONS && permsFromSettings) SETTINGS else HOME }
    // Meetings (MEET): with its switch or Notes' off there is no screen; a route into it (kept, or from a link) lands on Home.
    val featuresOff by dev.orbit.app.data.FeatureSwitches.off.collectAsStateWithLifecycle()
    val meetingsOpen = dev.orbit.shared.Meetings.canOpen(dev.orbit.shared.Features.MEETINGS !in featuresOff, dev.orbit.shared.Features.NOTES !in featuresOff)
    LaunchedEffect(route, meetingsOpen) { if (!meetingsOpen && (route.startsWith(MEETINGS) || route.startsWith(MEETING_NOTE))) route = HOME }

    // After an update: the guide ("New in X" for every version not seen yet, the tour, Quick start) opens once by itself.
    // Never on a fresh install: onboarding records the running version, so only a later version is new.
    val pendingPairNow by vm.pendingPair.collectAsStateWithLifecycle()
    val pendingPhoneNow by vm.pendingPhone.collectAsStateWithLifecycle()
    val current = remember { appVersion(context) }
    val releases = remember { loadReleases(context) }
    val s0 = settings
    LaunchedEffect(s0?.onboardingDone, pendingPairNow == null && pendingPhoneNow == null) {
        val st = s0 ?: return@LaunchedEffect
        if (!st.onboardingDone) { prefs.setSeenVersion(current); return@LaunchedEffect }
        val seen = prefs.seenVersion()
        val busy = pendingPairNow != null || pendingPhoneNow != null || guideSince != null
        if (Releases.shouldAutoShow(releases, current, seen, onboarded = true, busy = busy)) {
            guideSince = seen
            prefs.setSeenVersion(current) // once: also when the app is closed while it shows
        }
    }

    val s = settings
    if (s != null && !s.onboardingDone) {
        Box(Modifier.fillMaxSize().background(c.bg)) {
            OnboardingScreen(vm, state, s, onScan = scan, onCode = { addMode = AddMode.Code }) { vm.setOnboarding(true) }
            ToastHost(toast, Modifier.align(androidx.compose.ui.Alignment.BottomCenter))
        }
    } else SharedTransitionLayout(Modifier.fillMaxSize().background(c.bg)) {
        CompositionLocalProvider(LocalSharedScope provides this) {
            AnimatedContent(
                targetState = page,
                label = "nav",
                transitionSpec = {
                    when {
                        reduced -> fadeIn(tween(120)) togetherWith fadeOut(tween(120))
                        targetState.route == SETTINGS -> slideInHorizontally(OrbitSprings.smooth()) { it / 4 } + fadeIn() togetherWith fadeOut(tween(160))
                        initialState.route == SETTINGS -> fadeIn(tween(200)) togetherWith slideOutHorizontally(tween(220)) { it / 4 } + fadeOut(tween(180))
                        else -> fadeIn(tween(240)) togetherWith fadeOut(tween(200))
                    }
                },
                contentKey = { it },
            ) { shown ->
                val screen = shown.route
                CompositionLocalProvider(LocalScreenScope provides this) {
                    val device = screen.takeIf { it.startsWith(DEVICE) }?.removePrefix(DEVICE)?.let(state::device)
                    when {
                        orbitOff && screen != SETTINGS && screen != PERMISSIONS ->
                            OrbitOffScreen(powerBusy, onTurnOn = { vm.setOrbitOff(false) }, onSettings = { route = SETTINGS })
                        device != null -> DeviceScreen(
                            device, state, s, signals[device.id], busy, labsScreen, toast, undo,
                            DeviceCallbacks(
                                back = { route = HOME },
                                run = run,
                                runIn = { d, a, sec -> withAuth(AppLock.needsActionAuth(context, settings, a), Actions.confirmText(a, d.name)) { vm.act(d, a, sec) } },
                                volume = { d, v -> vm.act(d, Actions.VOLUME_SET, value = v) },
                                open = { route = DEVICE + it.id },
                                media = media,
                                sendClipboard = { _ -> vm.sendClipboard(context.getSystemService(ClipboardManager::class.java)?.primaryClip) },
                                sendFiles = { d, uris -> vm.shareFiles(d.id, d.name, uris) },
                                sendText = { d, t -> vm.shareText(d.id, d.name, t) },
                                screen = { d, touchpad -> withAuth(AppLock.needsActionAuth(context, settings, Actions.SCREEN), "Control ${d.name}?") { openScreen(d, touchpad) } },
                                rename = if (vm.canRename(device)) { x -> renaming = x.id } else null,
                                hide = { route = HOME; vm.setHidden(it, true) },
                                remove = if (vm.isExtra(device)) { x -> removing = x.id } else null,
                                leftBehind = { id, on -> vm.setLeftBehind(id, on) },
                                withMe = vm::withMe,
                                undo = vm::undoNow,
                                pairedPhone = { d -> vm.phoneLink.isPaired(d.id) },
                                shot = { d -> withAuth(AppLock.needsActionAuth(context, settings, Actions.SCREEN), dev.orbit.app.quick.PcShotRunner.confirmText(d.name)) {
                                    dev.orbit.app.quick.PcShotRunner.grab(context, dev.orbit.shared.PcShots.Pc(d.id, d.name, d.online))
                                } },
                                unavailable = { vm.toast(it, false) },
                                notes = { route = NOTES + it.id },
                                find = { route = FIND + it.id },
                                home = if (dev.orbit.shared.Features.HOME in featuresOff) null else { d -> context.startActivity(SmartHomeActivity.intent(context, d.id)) },
                                homeOffered = { d -> dev.orbit.shared.SmartHome.offered(pcOff[d.id]) },
                                codingOn = { d, min -> vm.act(d, Actions.CODING_ON, value = min) },
                                codingAuto = { d -> vm.codingAuto(d) },
                            ),
                        )
                        screen.startsWith(FIND) -> FindScreen(vm, screen.removePrefix(FIND).ifEmpty { null }) {
                            val from = screen.removePrefix(FIND)
                            route = if (from.isNotEmpty() && state.device(from) != null) DEVICE + from else HOME
                        }
                        screen.startsWith(AGENTS) -> AgentScreen(
                            screen.removePrefix(AGENTS).ifEmpty { null }, onBack = { route = HOME }, onNote = { route = NOTE + it },
                        )
                        screen.startsWith(NOTE) -> NotesScreen(null, openNote = screen.removePrefix(NOTE)) { route = AGENTS }
                        screen.startsWith(HOME_NOTE) -> NotesScreen(null, openNote = screen.removePrefix(HOME_NOTE)) { route = HOME }
                        screen.startsWith(MEETINGS) && meetingsOpen -> MeetingsScreen(
                            screen.removePrefix(MEETINGS).ifEmpty { null }, onBack = { route = HOME },
                            onOpenNote = { id, path -> route = MEETING_NOTE + id + "\n" + path },
                        )
                        screen.startsWith(MEETING_NOTE) && meetingsOpen -> {
                            val (id, path) = screen.removePrefix(MEETING_NOTE).split('\n', limit = 2).let { it[0] to it.getOrElse(1) { "" } }
                            NotesScreen(null, openNote = path) { route = MEETINGS + id }
                        }
                        screen.startsWith(NOTES) -> {
                            val id = screen.removePrefix(NOTES)
                            NotesScreen(id.ifEmpty { null }) { route = if (id.isEmpty()) HOME else DEVICE + id }
                        }
                        screen == SETTINGS && s != null -> SettingsScreen(
                            vm, state, s, onBack = { route = HOME }, onScan = scan, onAdd = { addMode = AddMode.Menu },
                            onRunSetup = { route = HOME; vm.setOnboarding(false) },
                            onTurnOff = { askOff = true },
                            onPermissions = { row -> permsFromSettings = true; permsFocus = row; route = PERMISSIONS },
                            focus = settingsFocus, onFocused = { settingsFocus = null },
                        )
                        screen == PERMISSIONS -> PermissionsScreen(vm, permsFocus, onOpenSetting = { id -> route = SETTINGS; settingsFocus = id }) {
                            route = if (permsFromSettings) SETTINGS else HOME
                        }
                        else -> GlanceScreen(
                            HomeData(state, s, signals, busy, feedback, pins, calls, ringing, consentList.filter { !TelConsent.expired(it.at) }, toast, undo, retrying),
                            HomeCallbacks(
                                tiles = TileCallbacks(
                                    open = { route = DEVICE + it.id },
                                    run = run,
                                    radialOpen = { d, at -> radial.show(d, at, DeviceUi.radialActions(d)) { haptics.tick() } },
                                    radialDrag = radial::drag,
                                    radialRelease = { radial.device?.let { d -> radial.release()?.let { a -> if (a == RADIAL_OPEN) route = DEVICE + d.id else run(d, a) } } },
                                ),
                                shortcuts = ShortcutCallbacks(
                                    runQuick = { q -> runQuick(q, 0, false) }, runScene = onScene,
                                    remove = { vm.toggleQuick(it) }, move = vm::moveQuick, add = { pickShortcut = true },
                                ),
                                island = IslandCallbacks(
                                    act = vm::callAction,
                                    callBack = { ci -> ci.number?.let { n -> vm.callVia(ci.phoneId, ci.phoneName, n, ci.label) } },
                                    text = { ci -> ci.number?.let { textHere(context, it) } },
                                    stopRinging = vm::stopRinging,
                                    consent = { runCatching { context.startActivity(it.intent) } },
                                ),
                                media = media,
                                radialPick = { d, a -> haptics.confirm(); if (a == RADIAL_OPEN) route = DEVICE + d.id else run(d, a) },
                                palette = { paletteOpen = true },
                                settings = { route = SETTINGS },
                                scan = scan,
                                address = { addMode = AddMode.Code },
                                connections = { route = SETTINGS; settingsFocus = "connections" },
                                refresh = vm::retryConnection,
                                cancelPending = { d -> run(d, Actions.CANCEL) },
                                withMe = vm::withMe,
                                undo = vm::undoNow,
                                notes = { route = NOTES },
                                agents = { route = AGENTS },
                                agent = { route = AGENTS + it },
                                note = { route = HOME_NOTE + it },
                                meetings = { route = MEETINGS },
                                turnOff = { askOff = true },
                                features = { page -> route = SETTINGS; settingsFocus = page ?: SettingsCats.FEATURES },
                                featureSet = featureSet,
                            ),
                            radial, btBanner, homeMemory,
                        )
                    }
                }
            }
        }
    }

    AnimatedVisibility(
        paletteOpen,
        enter = if (reduced) fadeIn(tween(120)) else fadeIn(tween(160)) + slideInVertically(OrbitSprings.smooth()) { -it / 6 },
        exit = if (reduced) fadeOut(tween(120)) else fadeOut(tween(140)) + slideOutVertically(tween(160)) { -it / 8 },
    ) {
        PaletteOverlay(
            state, settings, contacts?.contacts.orEmpty(), onRun = onCommand, onClose = { paletteOpen = false },
            active = transition.targetState == EnterExitState.Visible,
        )
    }
    guideSince?.let { since ->
        val news = remember(since) { Releases.unseen(releases, since, current) }
        GuideDialog(news, { guideSince = null }, onPermissions = {
            guideSince = null
            if (s?.onboardingDone == true) { permsFromSettings = false; permsFocus = null; route = PERMISSIONS } else onboardingPerms = true
        })
    }
    if (askOff) TurnOffDialog(onConfirm = { askOff = false; vm.setOrbitOff(true) }, onDismiss = { askOff = false })
    if (onboardingPerms) PermissionsDialog(vm) { onboardingPerms = false }
    if (scanning) QrScannerDialog(
        accept = { dev.orbit.shared.PhonePairUri.isPhone(it) || dev.orbit.shared.PairUri.parse(it) != null },
        onCode = { scanning = false; vm.pair(it) },
        onClose = { scanning = false },
    )
    addMode?.let { m -> AddSheet(vm, settings, m, toast, btGranted, requestBt, scan, onDismiss = { addMode = null }) }
    if (pickShortcut) ShortcutPicker(pins, state, toast, onAdd = { vm.toggleQuick(it) }, onDismiss = { pickShortcut = false })
    renaming?.let(state::device)?.let { d ->
        TextDialog(
            "Rename", "Name", d.name, "Save",
            onConfirm = { vm.rename(d, it); renaming = null }, onDismiss = { renaming = null },
            validate = { if (it.isBlank()) "Enter a name" else null },
        )
    }
    removing?.let(state::device)?.let { d ->
        ConfirmDialog("Remove ${d.name}?", "Remove", onConfirm = {
            removing = null; route = HOME; vm.removeExtraDevice(d)
        }, onDismiss = { removing = null })
    }
    val slowShare by vm.slowShare.collectAsStateWithLifecycle()
    slowShare?.let { sh ->
        ConfirmDialog(
            "Send over Bluetooth?", "Send", onConfirm = { vm.shareFiles(sh.to, sh.toName, sh.uris, confirmed = true) },
            onDismiss = vm::cancelSlowShare, text = sh.text, danger = false,
        )
    }
    // PHONE-LINK 2: a scanned phone code stops here until the user confirms.
    val pendingPhone by vm.pendingPhone.collectAsStateWithLifecycle()
    pendingPhone?.let { p ->
        ConfirmDialog(
            "Pair with ${p.name}?", "Pair", onConfirm = { vm.confirmPhonePair(p) }, onDismiss = vm::cancelPhonePair,
            text = "Only pair if this is your own phone and it shows “Pair a phone” right now. You'll control it from here, and " +
                "${p.name} can control this phone as far as you allow in Settings → Paired devices → Paired phones.\n\n" +
                "${p.address} · key " + p.pin.take(8).chunked(4).joinToString(" ") + "…" + p.pin.takeLast(4),
            danger = false, secure = true,
        )
    }
    // PROTOCOL 19.2: QR, deep link and manual pairing all stop here until the user confirms name + address. A link
    // from another app only fills in the "Pair a device" screen; nothing pairs until its own button is pressed.
    val pendingPair by vm.pendingPair.collectAsStateWithLifecycle()
    pendingPair?.let { pp ->
        val p = pp.info
        val old = pp.old
        if (old == null && pp.fromLink) PairLinkSheet(
            p, settings, toast, onConfirm = { reads -> addMode = null; vm.confirmPair(pp, reads) }, onDismiss = vm::cancelPair,
        ) else if (old == null) PairDialog(
            p, settings, onConfirm = { reads -> addMode = null; vm.confirmPair(pp, reads) }, onDismiss = vm::cancelPair,
        ) else ConfirmDialog(
            "Replace pairing for ${old.name}?", "Replace",
            onConfirm = { addMode = null; vm.confirmPair(pp) }, onDismiss = vm::cancelPair,
            text = "This phone is already paired with ${old.name}. Replacing swaps its saved pairing and key for the ones in this code.\n\n" +
                "Now: " + pairingLine(old.host, old.links.lanIps, old.links.pin) + "\n" +
                "New: " + pairingLine(p.host.ifEmpty { old.host }, p.lanIps.ifEmpty { old.links.lanIps }, p.pin ?: old.links.pin) + "\n\n" +
                "Only continue if you just opened “Add a phone” on that PC.",
            secure = true,
        )
    }
}

/** One visit to a screen: a new [id] per navigation, so AnimatedContent always layers the newest screen on top. */
@Immutable
private data class Page(val route: String, val id: Int)

/** "Tailscale 100.x · home 192.168.1.20 · key AbCd EfGh…" for the replace-pairing dialog. */
private fun pairingLine(host: String, lanIps: List<String>, pin: String?): String = listOfNotNull(
    host.takeIf { it.isNotBlank() }?.let { "Tailscale $it" },
    lanIps.firstOrNull()?.let { "home $it" },
    pin?.let { "key " + it.take(8).chunked(4).joinToString(" ") + "…" + it.takeLast(4) } ?: "no home-network key",
).joinToString(" · ")

private fun hasLocation(context: Context) = listOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION)
    .any { ContextCompat.checkSelfPermission(context, it) == PackageManager.PERMISSION_GRANTED }

private fun hasContacts(context: Context) =
    ContextCompat.checkSelfPermission(context, Manifest.permission.READ_CONTACTS) == PackageManager.PERMISSION_GRANTED

