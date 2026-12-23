// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher

import android.annotation.SuppressLint
import android.app.role.RoleManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ActivityInfo
import android.content.pm.PackageManager
import android.os.BatteryManager
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.view.WindowManager
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.Orientation
import androidx.compose.foundation.gestures.draggable
import androidx.compose.foundation.gestures.rememberDraggableState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.PagerDefaults
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Velocity
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.launcher.apps.AppEntry
import dev.orbit.launcher.apps.AppRepo
import dev.orbit.launcher.apps.AppsPage
import dev.orbit.launcher.deck.DeckClient
import dev.orbit.launcher.deck.DeckPage
import dev.orbit.launcher.deck.DeckTurn
import dev.orbit.launcher.deck.DeckColors
import dev.orbit.launcher.deck.drifting
import dev.orbit.launcher.deck.LocalUnderDeck
import dev.orbit.launcher.deck.SidewaysDeck
import dev.orbit.launcher.deck.rememberDeckPictures
import dev.orbit.launcher.home.Glance
import dev.orbit.launcher.home.GlanceTap
import dev.orbit.launcher.home.HomePage
import dev.orbit.launcher.home.HomeExtras
import dev.orbit.launcher.home.GlancePage
import dev.orbit.launcher.home.GlanceWidgets
import dev.orbit.launcher.home.WidgetCodec
import dev.orbit.launcher.home.WidgetHost
import dev.orbit.launcher.home.WidgetPicker
import dev.orbit.launcher.home.WidgetSlot
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProviderInfo
import dev.orbit.launcher.home.Agents
import dev.orbit.launcher.home.AgentsTap
import dev.orbit.launcher.home.CalendarEvent
import dev.orbit.launcher.home.PhoneCalendar
import dev.orbit.launcher.home.SearchOpener
import dev.orbit.launcher.home.SearchTarget
import dev.orbit.launcher.home.SearchTargets
import dev.orbit.launcher.apps.DrawerExtras
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.compose.foundation.lazy.grid.rememberLazyGridState
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import dev.orbit.launcher.settings.PrefsCodec
import dev.orbit.launcher.settings.PrefsStore
import dev.orbit.launcher.apps.NoteSignals
import dev.orbit.launcher.apps.Suggest
import dev.orbit.launcher.settings.SettingsPage
import dev.orbit.launcher.settings.RoutinesPage
import dev.orbit.launcher.settings.SetupPage
import dev.orbit.launcher.settings.markPlace
import dev.orbit.launcher.home.MomentActions
import dev.orbit.launcher.home.MomentOnHome
import dev.orbit.launcher.home.OrbitLink
import dev.orbit.launcher.routine.Moment
import dev.orbit.launcher.routine.Routine
import dev.orbit.launcher.routine.RoutineApp
import dev.orbit.launcher.routine.RoutineInput
import dev.orbit.launcher.routine.RoutineStore
import dev.orbit.launcher.routine.Sensing
import dev.orbit.launcher.routine.Setup
import dev.orbit.launcher.routine.Shown
import dev.orbit.launcher.routine.UsageAccess
import dev.orbit.launcher.routine.UsageFold
import dev.orbit.shared.ui.Motion
import dev.orbit.ui.DarkColors
import dev.orbit.ui.LightColors
import dev.orbit.ui.Orbit
import dev.orbit.ui.OrbitThemeBase
import dev.orbit.ui.SystemBarIcons
import androidx.compose.ui.zIndex
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.launch
import kotlin.math.abs

/**
 * Orbit Launcher's one screen, and the phone's home: the wallpaper shows through, Home returns to the first page
 * and Back never leaves. Pages side by side (widgets, home, the deck; home always first), all apps in a sheet
 * that follows the finger up from the home page, settings on top. While it is on screen it keeps Orbit's deck live
 * ([DeckClient]); off screen nothing of it runs.
 */
class LauncherActivity : ComponentActivity() {
    private val homePressed = MutableSharedFlow<Unit>(extraBufferCapacity = 1)
    /** The launcher came back after another app: it opens on home again, not on the page it was left on. */
    private val cameBack = MutableSharedFlow<Unit>(extraBufferCapacity = 1)
    private var stopped = false
    private var isHome by mutableStateOf(true)
    private var charging by mutableStateOf(false)
    private var battery by mutableStateOf<Int?>(null)
    /** Counts the times the launcher came back on screen: the suggestions are worked out then, and hold until the next. */
    private var shown by mutableIntStateOf(0)
    private var notesGranted by mutableStateOf(false)
    private var usageGranted by mutableStateOf(false)
    private val askForHome = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { isHome = holdsHome() }
    private val power = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            charging = intent.getIntExtra(BatteryManager.EXTRA_PLUGGED, 0) != 0
            val level = intent.getIntExtra(BatteryManager.EXTRA_LEVEL, -1)
            val scale = intent.getIntExtra(BatteryManager.EXTRA_SCALE, -1)
            battery = if (level >= 0 && scale > 0) level * 100 / scale else null
        }
    }

    // Widgets on the glance page: Android binds a widget to this host (asking the person once per app when it must),
    // then the widget's own setup screen may run; only then is it kept. A cancel anywhere frees the id again.
    private val widgets by lazy { WidgetHost.get(this) }
    private var pendingWidget = -1
    private val bindWidget = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { r ->
        if (r.resultCode == RESULT_OK) configureWidget(pendingWidget) else cancelWidget()
    }

    private fun addWidget(info: AppWidgetProviderInfo) {
        val id = runCatching { widgets.allocate() }.getOrNull() ?: return
        pendingWidget = id
        val bound = runCatching { widgets.manager.bindAppWidgetIdIfAllowed(id, info.profile, info.provider, null) }.getOrDefault(false)
        if (bound) { configureWidget(id); return }
        val ask = Intent(AppWidgetManager.ACTION_APPWIDGET_BIND)
            .putExtra(AppWidgetManager.EXTRA_APPWIDGET_ID, id)
            .putExtra(AppWidgetManager.EXTRA_APPWIDGET_PROVIDER, info.provider)
            .putExtra(AppWidgetManager.EXTRA_APPWIDGET_PROVIDER_PROFILE, info.profile)
        if (runCatching { bindWidget.launch(ask) }.isFailure) cancelWidget()
    }

    private fun configureWidget(id: Int) {
        val info = widgets.info(id) ?: return cancelWidget()
        if (!widgets.needsConfigure(info)) return keepWidget(id, info)
        val started = runCatching { widgets.host.startAppWidgetConfigureActivityForResult(this, id, 0, CONFIGURE_WIDGET, null) }.isSuccess
        if (!started) keepWidget(id, info) // its setup can't be opened from here: show it as it comes
    }

    private fun keepWidget(id: Int, info: AppWidgetProviderInfo) {
        pendingWidget = -1
        val minDp = (info.minHeight / resources.displayMetrics.density).toInt()
        PrefsStore.get(this).setWidgets { it.filter { s -> s.id != id } + WidgetSlot(id, WidgetCodec.startHeight(minDp)) }
    }

    private fun cancelWidget() {
        if (pendingWidget > 0) widgets.delete(pendingWidget)
        pendingWidget = -1
    }

    @Deprecated("The widget host starts the configure screen with startActivityForResult; its answer comes here.")
    @Suppress("DEPRECATION")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        if (requestCode == CONFIGURE_WIDGET) {
            val id = pendingWidget
            val info = if (id > 0) widgets.info(id) else null
            if (resultCode == RESULT_OK && info != null) keepWidget(id, info) else cancelWidget()
            return
        }
        super.onActivityResult(requestCode, resultCode, data)
    }

    override fun onSaveInstanceState(outState: Bundle) {
        super.onSaveInstanceState(outState)
        outState.putInt(PENDING_WIDGET, pendingWidget)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        pendingWidget = savedInstanceState?.getInt(PENDING_WIDGET, -1) ?: -1
        enableEdgeToEdge(SystemBarStyle.dark(android.graphics.Color.TRANSPARENT), SystemBarStyle.dark(android.graphics.Color.TRANSPARENT))
        super.onCreate(savedInstanceState)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) window.isNavigationBarContrastEnforced = false
        setContent {
            Launcher(
                homePressed = homePressed, cameBack = cameBack, isHome = isHome, charging = charging, battery = battery, shown = shown, notesGranted = notesGranted, usageGranted = usageGranted, onSetHome = ::askToBeHome,
                onWindow = ::applyWindow, window = window, onAddWidget = ::addWidget,
            )
        }
    }

    override fun onStart() {
        super.onStart()
        // Back from another app (not from a widget's own setup screen, which answers to the glance page).
        if (stopped && pendingWidget < 0) cameBack.tryEmit(Unit)
        stopped = false
        isHome = holdsHome()
        AppRepo.get(this).start()
        DeckClient.get(this).start()
        widgets.start()
        ContextCompat.registerReceiver(this, power, IntentFilter(Intent.ACTION_BATTERY_CHANGED), ContextCompat.RECEIVER_NOT_EXPORTED)
    }

    override fun onResume() {
        super.onResume()
        notesGranted = NoteSignals.granted(this)
        usageGranted = UsageAccess.granted(this)
        shown++
    }

    override fun onPause() {
        // Routines look at the motion sensor only while the launcher is on screen.
        Sensing.get(this).stop()
        super.onPause()
    }

    override fun onStop() {
        stopped = true
        DeckClient.get(this).stop()
        widgets.stop()
        runCatching { unregisterReceiver(power) }
        super.onStop()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        // The Home button (or gesture): back to the first page, whatever was open.
        if (intent.action == Intent.ACTION_MAIN && intent.hasCategory(Intent.CATEGORY_HOME)) homePressed.tryEmit(Unit)
    }

    /**
     * A deck fills the screen (bars come back with a swipe from the edge); the screen stays on only on a charger. With
     * [followSensor] the launcher turns with the phone also under rotation lock; every other app keeps the lock.
     */
    private fun applyWindow(fullScreen: Boolean, keepOn: Boolean, followSensor: Boolean) {
        val turn = if (followSensor) ActivityInfo.SCREEN_ORIENTATION_SENSOR else ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED
        if (requestedOrientation != turn) requestedOrientation = turn
        val bars = WindowCompat.getInsetsController(window, window.decorView)
        if (fullScreen) {
            bars.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            bars.hide(WindowInsetsCompat.Type.systemBars())
        } else bars.show(WindowInsetsCompat.Type.systemBars())
        if (keepOn) window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON) else window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
    }

    /** The home role says it. Before Android 10: what the home intent resolves to, which can name this app while another is home. */
    private fun holdsHome(): Boolean {
        if (Build.VERSION.SDK_INT >= 29) {
            val roles = getSystemService(RoleManager::class.java)
            if (roles != null && roles.isRoleAvailable(RoleManager.ROLE_HOME)) return roles.isRoleHeld(RoleManager.ROLE_HOME)
        }
        val home = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME)
        return packageManager.resolveActivity(home, PackageManager.MATCH_DEFAULT_ONLY)?.activityInfo?.packageName == packageName
    }

    /** Android's own question ("Set Orbit Launcher as your home app?"), or its home-app page where that isn't offered. */
    private fun askToBeHome() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val roles = getSystemService(RoleManager::class.java)
            if (roles != null && roles.isRoleAvailable(RoleManager.ROLE_HOME) && !roles.isRoleHeld(RoleManager.ROLE_HOME)) {
                if (runCatching { askForHome.launch(roles.createRequestRoleIntent(RoleManager.ROLE_HOME)) }.isSuccess) return
            }
        }
        runCatching { startActivity(AppRepo.homeSettings()) }
    }
}

/** A pull down on the home page opens the notification shade, as on any launcher (needs EXPAND_STATUS_BAR). */
@SuppressLint("WrongConstant", "PrivateApi") // the status bar service has no public name or method for this
private fun expandNotifications(context: Context) {
    runCatching {
        val service = context.getSystemService("statusbar")
        Class.forName("android.app.StatusBarManager").getMethod("expandNotificationsPanel").invoke(service)
    }
}

private enum class Page { Home, Glance, Deck }
private val PAGES = listOf(Page.Glance, Page.Home, Page.Deck)

private const val CONFIGURE_WIDGET = 0x0B17
private const val PENDING_WIDGET = "pending_widget"

@Composable
private fun Launcher(
    homePressed: MutableSharedFlow<Unit>, cameBack: MutableSharedFlow<Unit>, isHome: Boolean, charging: Boolean, battery: Int?, shown: Int, notesGranted: Boolean, usageGranted: Boolean, onSetHome: () -> Unit,
    onWindow: (fullScreen: Boolean, keepOn: Boolean, followSensor: Boolean) -> Unit, window: android.view.Window, onAddWidget: (AppWidgetProviderInfo) -> Unit,
) {
    val context = androidx.compose.ui.platform.LocalContext.current
    val store = remember { PrefsStore.get(context) }
    val repo = remember { AppRepo.get(context) }
    val client = remember { DeckClient.get(context) }
    val prefs by store.prefs.collectAsStateWithLifecycle()
    val deck by client.state.collectAsStateWithLifecycle()
    val apps by repo.apps.collectAsStateWithLifecycle()
    val light = dev.orbit.launcher.ui.rememberLightWallpaper()
    // Colours follow the wallpaper (dark text on a light one); the accent is the one picked in Orbit.
    val accent = deck.snapshot?.let { if (light) it.accentLight else it.accentDark }
    val colors = remember(light, accent) {
        (if (light) LightColors else DarkColors).let { base -> if (accent != null) base.copy(live = androidx.compose.ui.graphics.Color(accent)) else base }
    }

    val deckAccent = deck.snapshot?.accentDark
    val deckColors = remember(deckAccent) { if (deckAccent != null) DeckColors.copy(live = Color(deckAccent)) else DeckColors }

    OrbitThemeBase(colors) {
        val c = Orbit.colors
        val reduced = Orbit.reducedMotion
        val scope = rememberCoroutineScope()
        val focusManager = LocalFocusManager.current
        val keyboard = LocalSoftwareKeyboardController.current
        // Widgets (the glance page) on the left, home in the middle, the deck's shortcuts on the right: always, in deck mode too.
        val pages = PAGES
        val deckIndex = pages.indexOf(Page.Deck)
        val glanceIndex = pages.indexOf(Page.Glance)
        /** The page the launcher opens on, and Home and Back return to: always home. */
        val start = pages.indexOf(Page.Home)
        val pager = rememberPagerState(initialPage = start) { pages.size }
        val drawer = remember { Animatable(0f) } // all apps: 0 closed … 1 open
        val drawerOpen by remember { derivedStateOf { drawer.value > 0.001f } }
        var settings by rememberSaveable { mutableStateOf(false) }
        var routinesOpen by rememberSaveable { mutableStateOf(false) }
        var routinesFocus by rememberSaveable { mutableStateOf<String?>(null) }
        var setupAgain by rememberSaveable { mutableStateOf(false) }
        var pickingWidget by rememberSaveable { mutableStateOf(false) }
        val widgetHost = remember { WidgetHost.get(context) }
        val widgetViews = remember { HashMap<Int, android.appwidget.AppWidgetHostView>() }
        // Ids the host holds that no widget on the page uses (an add given up half way) are freed once settings are read.
        LaunchedEffect(prefs.loaded) { if (prefs.loaded) widgetHost.forgetAllBut(prefs.widgets.map { it.id }.toSet()) }
        var query by rememberSaveable { mutableStateOf("") }
        val listState = rememberLazyListState()
        val searchFocus = remember { FocusRequester() }
        /** The last touch. */
        val touchedAt = remember { mutableLongStateOf(0L) }
        val line = Glance.line(deck.link, deck.snapshot)
        val homeLine = Glance.home(deck.link, deck.snapshot)
        val gridState = rememberLazyGridState()
        val byKey = remember(apps) { apps.associateBy { it.key } }
        val favourites = remember(prefs.favourites, byKey) { PrefsCodec.present(prefs.favourites, byKey.keys).mapNotNull { byKey[it] } }

        // Suggestions. Worked out when the launcher comes on screen (and when a setting that decides them changes),
        // then held: a launch or a notification while you are looking doesn't move an icon under your finger.
        val appsLoaded by repo.loaded.collectAsStateWithLifecycle()
        val notes by NoteSignals.notes.collectAsStateWithLifecycle()
        val listening by NoteSignals.connects.collectAsStateWithLifecycle()
        val notesOn = prefs.suggest && prefs.suggestNotes && notesGranted
        var six by remember { mutableStateOf(emptyList<String>()) }
        var scores by remember { mutableStateOf(emptyMap<String, Double>()) }

        // Routines: what the phone noticed as the launcher came on screen (headphones, the Wi-Fi network, walking: the
        // last arrives some 2.5 s later), and the moment home makes room for, held like the six.
        val routines = remember { RoutineStore.get(context) }
        val sensing = remember { Sensing.get(context) }
        val activity by routines.state.collectAsStateWithLifecycle()
        val moving by sensing.moving.collectAsStateWithLifecycle()
        val routine = prefs.routine
        var headphones by remember { mutableStateOf(false) }
        var place by remember { mutableStateOf<String?>(null) }
        var sensed by remember { mutableIntStateOf(-1) }
        var resumedAt by remember { mutableLongStateOf(0L) }
        var moment by remember { mutableStateOf<Shown?>(null) }
        var movingUsed by remember { mutableStateOf(false) }
        var movedOnce by remember { mutableStateOf(false) }
        // The phone's own dialer and SMS app, for Out and about: read again each time the launcher comes on screen.
        val phoneApps = remember(shown) { Sensing.phoneApps(context) }
        LaunchedEffect(prefs.loaded, prefs.placeSalt) { if (prefs.loaded && prefs.placeSalt.isEmpty()) store.ensurePlaceSalt() }
        LaunchedEffect(shown, prefs.loaded, prefs.suggest, prefs.deckMode, routine.on(Moment.Move), prefs.placeSalt) {
            if (!prefs.loaded) return@LaunchedEffect
            resumedAt = SystemClock.uptimeMillis()
            if (prefs.suggest && routine.on(Moment.Move) && !prefs.deckMode) sensing.checkWalking() else sensing.forget()
            headphones = prefs.suggest && sensing.headphones()
            place = if (prefs.suggest) sensing.place(prefs.placeSalt) else null
            if (place != null && routine.places.any { it.id == place && it.kind == dev.orbit.launcher.routine.PlaceKind.Home }) routines.sawHome()
            sensed = shown
        }
        fun routineInput() = RoutineInput(
            now = java.time.LocalDateTime.now(), settings = routine, apps = apps.map { RoutineApp(it.key, it.packageName, it.category) },
            log = activity.log, quiet = activity.quiet, moving = moving && routine.on(Moment.Move), headphones = headphones, place = place,
            hidden = prefs.hidden.toSet(), pinned = prefs.favourites.toSet(), self = context.packageName,
            homeSeen = activity.homeSeen, phoneApps = phoneApps,
        )
        LaunchedEffect(sensed, appsLoaded, apps, activity.loaded, activity.quiet, prefs.suggest, routine, prefs.hidden, prefs.favourites) {
            if (sensed < 0 || !appsLoaded || !activity.loaded) return@LaunchedEffect
            if (!prefs.suggest) { moment = null; return@LaunchedEffect }
            movingUsed = moving
            movedOnce = false
            moment = Routine.decide(routineInput(), moment)
        }
        // The walking verdict came after the row was drawn: it may change the row once, and only while nothing was touched.
        LaunchedEffect(moving) {
            if (sensed < 0 || !prefs.suggest || moving == movingUsed || movedOnce || touchedAt.longValue > resumedAt) return@LaunchedEffect
            movedOnce = true
            movingUsed = moving
            moment = Routine.decide(routineInput(), moment)
        }
        // "Learn from all app use": what Android saw opened since the last look, read off the main thread.
        LaunchedEffect(shown, activity.loaded, appsLoaded, prefs.suggest, routine.learnAll, usageGranted) {
            if (!activity.loaded || !appsLoaded || !prefs.suggest || !routine.learnAll || !usageGranted) return@LaunchedEffect
            val now = System.currentTimeMillis()
            val st = routines.state.value
            val from = maxOf(st.importedTo, now - dev.orbit.launcher.routine.Activity.KEEP_DAYS * 86_400_000L)
            if (now - from < 60_000L) return@LaunchedEffect
            // Read from a little earlier than what is new: the fold has to see that the launcher was in front just
            // before an open, or it would count again what the launcher counted itself.
            val events = UsageAccess.events(context, from - UsageFold.LOOK_BACK_MS, now)
            val personal = apps.filter { !it.work }
            val keys = personal.groupBy { it.packageName }.mapValues { it.value.first().key }
            val launchers = personal.mapNotNull { a -> repo.component(a.key)?.className?.let { it to a.key } }.toMap()
            val zone = java.time.ZoneId.systemDefault()
            val began = if (st.log.began == 0L) 0L
                else java.time.LocalDate.ofEpochDay(Math.floorDiv(st.log.began, 1440L)).atStartOfDay(zone).toInstant().toEpochMilli() + Math.floorMod(st.log.began, 1440L) * 60_000L
            val opens = UsageFold.opens(events, keys, launchers, context.packageName, from, began)
                .map { (at, key) -> java.time.LocalDateTime.ofInstant(java.time.Instant.ofEpochMilli(at), zone) to key }
            routines.imported(opens, now)
        }

        LaunchedEffect(shown, prefs.loaded, appsLoaded, apps, prefs.suggest, prefs.hidden, notesOn, listening, prefs.history.apps.isEmpty(), moment) {
            if (!prefs.loaded || !appsLoaded) return@LaunchedEffect
            if (!prefs.suggest) { six = emptyList(); scores = emptyMap(); return@LaunchedEffect }
            val input = Suggest.Input(
                now = System.currentTimeMillis() / 60_000L, slot = Suggest.slot(java.time.LocalDateTime.now()),
                apps = apps.map { Suggest.Candidate(it.key, it.packageName, it.installed / 60_000L) }, history = prefs.history,
                notes = if (notesOn) notes else emptyMap(), hidden = prefs.hidden.toSet(), self = context.packageName,
                moment = Routine.boost(moment, routine), damped = Routine.damped(routineInput(), moment),
            )
            scores = Suggest.scores(input)
            // An app in the moment row isn't repeated in the six.
            six = Suggest.top(scores - moment?.apps.orEmpty().toSet(), six)
        }
        // History is forgotten only for an app that was uninstalled (and isn't in another profile still); also ages it once.
        val removed by repo.removed.collectAsStateWithLifecycle()
        LaunchedEffect(removed, apps, appsLoaded) {
            if (!appsLoaded || apps.isEmpty()) return@LaunchedEffect
            val gone = removed - apps.map { it.packageName }.toSet()
            store.pruneHistory(gone)
            if (gone.isNotEmpty()) routines.prune(gone)
        }
        val momentOnHome = remember(moment, byKey) { moment?.let { m -> MomentOnHome(m.moment, m.apps.mapNotNull { byKey[it] }).takeIf { it.apps.isNotEmpty() } } }
        val suggested = remember(six, byKey) { six.mapNotNull { byKey[it] } }
        val dots = remember(notes, notesOn) { if (notesOn) notes.filterValues { !it.quiet && it.count > 0 }.keys else emptySet() }
        // "Needs you": the agents' questions and Orbit's other needs, and the apps with a notification from a person, newest first.
        val agentsLine = remember(deck) { Agents.line(deck.link, deck.snapshot) }
        val notified = remember(notes, notesOn) {
            if (notesOn) notes.filterValues { it.personal && it.count > 0 }.entries.sortedByDescending { it.value.newest }.map { it.key }.filter { it != context.packageName } else emptyList()
        }
        val needs = remember(deck, notified, byKey) { Agents.needs(deck.link, deck.snapshot, notified.filter { p -> apps.any { it.packageName == p && !it.work } }) }
        val needApps = remember(needs, apps) { needs?.apps.orEmpty().mapNotNull { p -> apps.firstOrNull { it.packageName == p && !it.work } } }
        val hiddenApps = remember(prefs.hidden, byKey) { prefs.hidden.mapNotNull { byKey[it] } }

        // The next meeting: the phone's calendar, read when home comes on screen and every few minutes while it stays,
        // only once READ_CALENDAR is given (asked for only from a tap on the meeting line).
        var calendarGranted by remember { mutableStateOf(PhoneCalendar.granted(context)) }
        var events by remember { mutableStateOf(emptyList<CalendarEvent>()) }
        val askCalendar = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { ok ->
            calendarGranted = ok
            if (!ok) Toast.makeText(context, "Without the calendar the meeting line stays off. Launcher settings can turn it off for good.", Toast.LENGTH_LONG).show()
        }
        LaunchedEffect(shown) { calendarGranted = PhoneCalendar.granted(context) }
        LaunchedEffect(shown, prefs.meeting, calendarGranted) {
            if (!prefs.meeting || !calendarGranted) { events = emptyList(); return@LaunchedEffect }
            while (true) {
                events = withContext(Dispatchers.IO) { PhoneCalendar.events(context) }
                delay(5 * 60_000L)
            }
        }

        // Search: apps first; then Google, the phone's assistant or the assistant app picked in settings.
        val packages = remember(apps) { apps.map { it.packageName }.toSet() }
        val byPackage = remember(apps) { apps.filter { !it.work }.associateBy { it.packageName } }
        val assistants = remember(byPackage) { SearchTargets.installed(byPackage.keys).mapNotNull { byPackage[it.pkg] } }
        fun searchWeb(query: String) {
            if (SearchOpener.open(context, prefs.search, query, packages)) scope.launch { delay(400); drawer.snapTo(0f) }
            else Toast.makeText(context, "Nothing on this phone could open that search.", Toast.LENGTH_SHORT).show()
        }

        suspend fun settleDrawer(open: Boolean, velocity: Float = 0f) {
            drawer.animateTo(if (open) 1f else 0f, if (reduced) tween(Motion.reducedMs) else spring(Motion.smoothDamping, Motion.smoothStiffness), velocity)
        }
        fun launch(app: AppEntry, from: Moment? = null) {
            if (repo.launch(app.key)) {
                store.recordLaunch(app.key)
                if (prefs.suggest) {
                    routines.record(app.key, moving && routine.on(Moment.Move), headphones, away = routineInput().away)
                    if (from != null) routines.quiet { Routine.openedFromRow(it, from, java.time.LocalDateTime.now()) }
                }
                scope.launch { delay(400); drawer.snapTo(0f) } // closed by the time Home brings the launcher back
            } else Toast.makeText(context, "${app.label} couldn't be opened.", Toast.LENGTH_SHORT).show()
        }
        fun pin(app: AppEntry) {
            val next = PrefsCodec.toggleFavourite(prefs.favourites, app.key)
            if (next == null) Toast.makeText(context, "Home holds ${PrefsCodec.MAX_FAVOURITES} apps. Unpin one first.", Toast.LENGTH_SHORT).show()
            else store.setFavourites(next)
        }
        fun hide(app: AppEntry) {
            store.setHidden(prefs.hidden + app.key)
            Toast.makeText(context, "${app.label} won't be suggested. Launcher settings can bring it back.", Toast.LENGTH_LONG).show()
        }

        // Routines' first questions: once by themselves (also after an update), not on a deck, and only while
        // suggestions are on; again from Routines settings. Skipped the first time, Study, Work and Freelance stay off.
        val setupOpen = prefs.loaded && prefs.suggest && ((!routine.setupDone && !prefs.deckMode) || setupAgain)
        fun skipSetup() { if (setupAgain) setupAgain = false else store.setRoutine(Setup::skip) }
        fun openRoutines(m: Moment?) { routinesFocus = m?.id; routinesOpen = true }
        val momentActions = MomentActions(
            onLaunch = { app -> launch(app, moment?.moment) }, onPin = ::pin,
            onNotIn = { app ->
                val m = moment?.moment ?: return@MomentActions
                store.setRoutine { it.with(m) { s -> s.copy(picks = s.picks - app.key, removed = (s.removed + app.key).distinct()) } }
                moment = moment?.let { it.copy(apps = it.apps - app.key) }?.takeIf { it.apps.isNotEmpty() }
            },
            onHide = ::hide, onInfo = { repo.openInfo(it.key) },
            onNotNow = {
                val m = moment?.moment
                if (m != null) {
                    val input = routineInput()
                    routines.quiet { q -> Routine.notNow(input.copy(quiet = q), m) }
                    moment = null
                }
            },
            onChange = { openRoutines(moment?.moment) }, onSettings = { openRoutines(null) },
        )

        val pictures = rememberDeckPictures(prefs.keyPictures, prefs.loaded, store::setKeyPicture)
        LaunchedEffect(prefs.deckMode) { pager.scrollToPage(start) }
        LaunchedEffect(Unit) {
            homePressed.collect {
                settings = false
                pickingWidget = false
                routinesOpen = false
                pictures.close()
                launch { settleDrawer(false) }
                if (reduced) pager.scrollToPage(start) else pager.animateScrollToPage(start)
            }
        }
        LaunchedEffect(Unit) { cameBack.collect { pager.scrollToPage(start) } }
        LaunchedEffect(drawerOpen) {
            if (!drawerOpen) { query = ""; focusManager.clearFocus(); keyboard?.hide(); listState.scrollToItem(0); gridState.scrollToItem(0) }
        }
        // The phone turned on its side: the full-screen deck over whichever page it was on, until it is upright again.
        // What was open when it turned (the app list, settings) stays open above the deck.
        val config = LocalConfiguration.current
        val phone = DeckTurn.phone(config.smallestScreenWidthDp)
        val sideways = prefs.loaded && DeckTurn.shows(phone, config.screenWidthDp > config.screenHeightDp, prefs.sidewaysDeck, prefs.deckMode)
        val covered = settings || drawerOpen || routinesOpen || setupOpen || pickingWidget
        val staysOn = DeckTurn.staysOn(prefs.deckMode, sideways, charging, prefs.deckAwake)
        val fullScreen = DeckTurn.hidesBars(prefs.deckMode, sideways, covered)
        LaunchedEffect(prefs.loaded, fullScreen, staysOn, phone, prefs.sidewaysDeck) { if (prefs.loaded) onWindow(fullScreen, staysOn, DeckTurn.followsSensor(phone, prefs.sidewaysDeck)) }
        LaunchedEffect(sideways) { if (!sideways) pictures.close() }
        // Back never leaves the home screen: it closes what is open, then returns to the first page.
        BackHandler {
            when {
                setupOpen -> skipSetup()
                pickingWidget -> pickingWidget = false
                routinesOpen -> routinesOpen = false
                settings -> settings = false
                drawerOpen -> scope.launch { settleDrawer(false) }
                pictures.sheetFor != null || pictures.editing -> pictures.close()
                sideways -> Unit // the page under the deck stays the one to turn back to
                pager.currentPage != start -> scope.launch { pager.animateScrollToPage(start) }
            }
        }
        // The deck is black under any wallpaper, so the status bar's icons are light on it.
        if (pager.currentPage == deckIndex && !covered) OrbitThemeBase(DeckColors) { SystemBarIcons(window) } else SystemBarIcons(window)

        BoxWithConstraints(
            Modifier.fillMaxSize()
                // Written on every touch and read only by the walking verdict above, so a moving finger recomposes nothing.
                .pointerInput(Unit) { awaitPointerEventScope { while (true) { awaitPointerEvent(PointerEventPass.Initial); touchedAt.longValue = SystemClock.uptimeMillis() } } }
                // The wallpaper stays visible; a veil of the theme's background keeps type readable on it. Thin on
                // home, nearly solid under the app list; the deck has plain black instead.
                .drawBehind {
                    val pos = pager.currentPage + pager.currentPageOffsetFraction
                    val deckness = (1f - abs(pos - deckIndex)).coerceIn(0f, 1f)
                    val glanceness = (1f - abs(pos - glanceIndex)).coerceIn(0f, 1f)
                    val veil = HOME_VEIL + (GLANCE_VEIL - HOME_VEIL) * glanceness
                    drawRect(c.bg.copy(alpha = veil + (APPS_VEIL - veil) * drawer.value.coerceIn(0f, 1f)))
                    drawRect(Color.Black.copy(alpha = deckness * (1f - drawer.value.coerceIn(0f, 1f))))
                },
        ) {
            if (!prefs.loaded) return@BoxWithConstraints
            val heightPx = constraints.maxHeight.toFloat().coerceAtLeast(1f)
            val shadePull = with(androidx.compose.ui.platform.LocalDensity.current) { 72.dp.toPx() }
            var pulled by remember { mutableStateOf(0f) }
            val pull = rememberDraggableState { dy ->
                pulled += dy
                scope.launch(start = CoroutineStart.UNDISPATCHED) { drawer.snapTo((drawer.value - dy / heightPx).coerceIn(0f, 1f)) }
            }
            HorizontalPager(
                pager, userScrollEnabled = !settings && !pickingWidget && !sideways, beyondViewportPageCount = 1,
                flingBehavior = PagerDefaults.flingBehavior(pager, snapAnimationSpec = if (reduced) tween(Motion.reducedMs) else spring(Motion.smoothDamping, Motion.smoothStiffness)),
                // Under a full page (settings, Routines, setup) the screen reader doesn't find what is covered.
                modifier = Modifier.fillMaxSize().drifting(glides = !sideways).then(if (settings || routinesOpen || setupOpen || pickingWidget || sideways) Modifier.clearAndSetSemantics { } else Modifier).graphicsLayer {
                    // the pages sink away as the app list comes up
                    val d = drawer.value.coerceIn(0f, 1f)
                    alpha = if (sideways) 0f else 1f - (d * 1.5f).coerceAtMost(1f)
                    translationY = -d * 48.dp.toPx()
                    scaleX = 1f - d * 0.04f
                    scaleY = 1f - d * 0.04f
                },
            ) { index ->
                CompositionLocalProvider(LocalUnderDeck provides sideways) { when (pages[index]) {
                    // Home: pinned apps and a moment's (a condition met) only; the six by habit stay in the app list.
                    Page.Home -> HomePage(
                        clock = prefs.clock, line = homeLine, favourites = favourites, suggested = emptyList(), dots = dots, showHomeHint = !isHome && !prefs.homeHintDismissed,
                        onGlance = {
                            when (line.tap) {
                                GlanceTap.OpenDeck -> scope.launch { pager.animateScrollToPage(deckIndex) }
                                GlanceTap.OpenOrbit -> client.openOrbit(context)
                                GlanceTap.GetOrbit -> client.getOrbit(context)
                                GlanceTap.None -> Unit
                            }
                        },
                        onLaunch = { launch(it) },
                        onPin = ::pin, onHide = ::hide, onInfo = { repo.openInfo(it.key) },
                        onApps = { scope.launch { settleDrawer(true) } }, onSettings = { settings = true },
                        onSetHome = onSetHome, onDismissHint = store::dismissHomeHint,
                        moment = momentOnHome, momentActions = momentActions, onOrbit = if (deck.link.installed) ({ client.openOrbit(context) }) else null,
                        extras = HomeExtras(
                            hand = prefs.hand,
                            events = if (calendarGranted) events else null, meetingOn = prefs.meeting,
                            onMeeting = { e -> if (calendarGranted) PhoneCalendar.open(context, e) else askCalendar.launch(android.Manifest.permission.READ_CALENDAR) },
                            agents = agentsLine,
                            onAgents = { tap ->
                                when (tap) {
                                    is AgentsTap.Open -> client.openOrbit(context, tap.handle)
                                    AgentsTap.Deck -> scope.launch { pager.animateScrollToPage(deckIndex) }
                                    AgentsTap.Orbit -> client.openOrbit(context)
                                }
                            },
                            needs = needs, needApps = needApps, onNeedsOrbit = { client.openOrbit(context) },
                            searchName = SearchTargets.name(prefs.search) { byPackage[it]?.label },
                            searchApp = (prefs.search as? SearchTarget.App)?.let { byPackage[it.pkg] },
                            searchIsAssistant = prefs.search !is SearchTarget.Google,
                            onSearch = {
                                scope.launch {
                                    searchFocus.requestFocus()
                                    keyboard?.show()
                                    settleDrawer(true)
                                }
                            },
                            onSearchTarget = { searchWeb("") },
                        ),
                        modifier = Modifier.draggable(
                            pull, Orientation.Vertical, onDragStarted = { pulled = 0f },
                            onDragStopped = { v ->
                                // A flick decides by its speed. Without one, a pull of an eighth of the screen is meant.
                                val open = when {
                                    v < -900f -> true
                                    v > 900f -> false
                                    else -> drawer.value > 0.12f
                                }
                                // A pull down with nothing to close is the notification shade.
                                if (drawer.value == 0f && pulled > shadePull) expandNotifications(context)
                                settleDrawer(open, -v / heightPx)
                            },
                        ),
                    )
                    Page.Deck -> OrbitThemeBase(deckColors) { DeckPage(deck, prefs.shownSections, client, onSettings = { settings = true }) }
                    Page.Glance -> GlancePage(
                        deck.link, deck.snapshot, prefs.hand, battery = battery, charging = charging,
                        onOrbit = { client.openOrbit(context) }, onGetOrbit = { client.getOrbit(context) },
                        widgets = GlanceWidgets(
                            slots = prefs.widgets, host = widgetHost, views = widgetViews, onAdd = { pickingWidget = true },
                            onRemove = { id ->
                                store.setWidgets { list -> list.filter { it.id != id } }
                                widgetViews.remove(id)
                                widgetHost.delete(id)
                            },
                            onResize = { id, delta ->
                                store.setWidgets { list -> list.map { if (it.id == id) it.copy(height = (it.height + delta).coerceIn(WidgetCodec.MIN_HEIGHT, WidgetCodec.MAX_HEIGHT)) else it } }
                            },
                            onMove = { id, delta -> store.setWidgets { list -> PrefsCodec.move(list, list.indexOfFirst { it.id == id }, delta) } },
                        ),
                    )
                } }
            }

            // Which page this is: two quiet marks at the foot.
            Row(
                Modifier.align(Alignment.BottomCenter).drifting().windowInsetsPadding(WindowInsets.safeDrawing).padding(bottom = 5.dp)
                    .graphicsLayer { alpha = 1f - (drawer.value * 3f).coerceIn(0f, 1f) }.clearAndSetSemantics { },
                horizontalArrangement = Arrangement.spacedBy(5.dp),
            ) {
                pages.indices.forEach { i ->
                    Box(Modifier.height(4.dp).width(if (pager.currentPage == i) 14.dp else 4.dp).clip(CircleShape).background(if (pager.currentPage == i) c.muted else c.faint.copy(alpha = 0.5f)))
                }
            }

            // Above the pages and their marks, below the app list and settings when one of them is open.
            AnimatedVisibility(sideways, modifier = Modifier.zIndex(0.5f), enter = fadeIn(tween(if (reduced) Motion.reducedMs else 260)), exit = ExitTransition.None) { // squeezed into an upright window it would only flash
                SidewaysDeck(deck, client, pictures, live = !covered, oneHz = prefs.deckOneHz, onSettings = { settings = true },
                    modifier = if (covered) Modifier.clearAndSetSemantics { } else Modifier)
            }

            // The app list is composed from the start and kept: the first pull up only has to move it. Closed, it lies
            // unseen under the pages, where no touch and no screen reader reaches it.
            run {
                // The list hands a downward pull at its top to the sheet, so the same finger that scrolls it closes it.
                val handOver = remember(heightPx) {
                    object : NestedScrollConnection {
                        override fun onPreScroll(available: Offset, source: NestedScrollSource): Offset {
                            if (source != NestedScrollSource.UserInput || drawer.value >= 1f) return Offset.Zero
                            scope.launch(start = CoroutineStart.UNDISPATCHED) { drawer.snapTo((drawer.value - available.y / heightPx).coerceIn(0f, 1f)) }
                            return Offset(0f, available.y)
                        }
                        override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
                            if (source != NestedScrollSource.UserInput || available.y <= 0f) return Offset.Zero
                            scope.launch(start = CoroutineStart.UNDISPATCHED) { drawer.snapTo((drawer.value - available.y / heightPx).coerceIn(0f, 1f)) }
                            return Offset(0f, available.y)
                        }
                        override suspend fun onPreFling(available: Velocity): Velocity {
                            if (drawer.value >= 1f) return Velocity.Zero
                            settleDrawer(open = available.y < 900f && drawer.value > 0.88f, velocity = -available.y / heightPx)
                            return available
                        }
                    }
                }
                AppsPage(
                    apps = apps, suggested = suggested, scores = scores, dots = dots, favourites = prefs.favourites, query = query, onQuery = { query = it }, listState = listState,
                    onLaunch = { launch(it) }, onPin = ::pin, onHide = ::hide, onInfo = { repo.openInfo(it.key) }, onUninstall = { repo.uninstall(context, it.key) },
                    onSettings = { settings = true }, focus = searchFocus, gridState = gridState,
                    extras = DrawerExtras(
                        mode = prefs.drawer, onMode = store::setDrawer, hand = prefs.hand,
                        searchAction = { q -> SearchTargets.action(prefs.search, q) { byPackage[it]?.label } }, onSearchTarget = ::searchWeb,
                    ),
                    modifier = Modifier.zIndex(if (drawerOpen) 1f else -1f).then(if (drawerOpen) Modifier else Modifier.clearAndSetSemantics { })
                        .nestedScroll(handOver).graphicsLayer {
                        val d = drawer.value.coerceIn(0f, 1f)
                        translationY = (1f - d) * heightPx * 0.55f
                        alpha = ((d - 0.15f) / 0.6f).coerceIn(0f, 1f)
                    },
                )
            }

            // Above the app list (zIndex 1 while it is open), which can be what opened it.
            AnimatedVisibility(
                settings, modifier = Modifier.zIndex(2f), enter = if (reduced) fadeIn(tween(Motion.reducedMs)) else slideInHorizontally(spring(Motion.smoothDamping, Motion.smoothStiffness)) { it / 4 } + fadeIn(),
                exit = if (reduced) fadeOut(tween(Motion.reducedMs)) else slideOutHorizontally { it / 4 } + fadeOut(),
            ) {
                SettingsPage(
                    prefs = prefs, store = store, favourites = favourites, hidden = hiddenApps, notesGranted = notesGranted, isHome = isHome, accentFromOrbit = accent != null,
                    onNotes = { on ->
                        store.setSuggestNotes(on)
                        if (on) { if (notesGranted) NoteSignals.rebind(context) else NoteSignals.openAccess(context) }
                    },
                    onCleared = { Toast.makeText(context, "Suggestion history cleared.", Toast.LENGTH_SHORT).show() },
                    version = remember { runCatching { context.packageManager.getPackageInfo(context.packageName, 0).versionName }.getOrNull().orEmpty() },
                    onSetHome = onSetHome, onBack = { settings = false },
                    onRoutines = { openRoutines(null) }, onClear = { store.clearHistory(); routines.clear(); moment = null },
                    orbitMissing = deck.link == OrbitLink.Missing, onOrbit = { if (deck.link == OrbitLink.Missing) client.getOrbit(context) else client.openOrbit(context) },
                    assistants = assistants, calendarGranted = calendarGranted,
                )
            }

            AnimatedVisibility(
                pickingWidget, modifier = Modifier.zIndex(2.2f), enter = if (reduced) fadeIn(tween(Motion.reducedMs)) else slideInHorizontally(spring(Motion.smoothDamping, Motion.smoothStiffness)) { it / 4 } + fadeIn(),
                exit = if (reduced) fadeOut(tween(Motion.reducedMs)) else slideOutHorizontally { it / 4 } + fadeOut(),
            ) {
                WidgetPicker(widgetHost, onPick = { info -> pickingWidget = false; onAddWidget(info) }, onBack = { pickingWidget = false })
            }

            AnimatedVisibility(
                routinesOpen, modifier = Modifier.zIndex(2.5f), enter = if (reduced) fadeIn(tween(Motion.reducedMs)) else slideInHorizontally(spring(Motion.smoothDamping, Motion.smoothStiffness)) { it / 4 } + fadeIn(),
                exit = if (reduced) fadeOut(tween(Motion.reducedMs)) else slideOutHorizontally { it / 4 } + fadeOut(),
            ) {
                RoutinesPage(
                    prefs = prefs, store = store, routines = routines, activity = activity, apps = apps, place = place, usageGranted = usageGranted,
                    focus = Moment.of(routinesFocus), onUsageAccess = { UsageAccess.open(context) },
                    onSetupAgain = { setupAgain = true; routinesOpen = false; settings = false },
                    onCleared = { moment = null; Toast.makeText(context, "Suggestion history cleared.", Toast.LENGTH_SHORT).show() },
                    onBack = { routinesOpen = false },
                )
            }

            AnimatedVisibility(setupOpen, modifier = Modifier.zIndex(2.8f), enter = fadeIn(tween(if (reduced) Motion.reducedMs else 220)), exit = fadeOut(tween(if (reduced) Motion.reducedMs else 180))) {
                SetupPage(
                    onWifi = place != null,
                    onDone = { answers, kind ->
                        val here = place
                        store.setRoutine { r -> Setup.answer(r, answers).let { if (here != null && kind != null) markPlace(it, here, kind) else it } }
                        setupAgain = false
                        if (answers.learnAll && !usageGranted) UsageAccess.open(context)
                    },
                    onSkip = ::skipSetup,
                )
            }
        }
    }
}

private const val HOME_VEIL = 0.24f
private const val GLANCE_VEIL = 0.62f
private const val APPS_VEIL = 0.93f
