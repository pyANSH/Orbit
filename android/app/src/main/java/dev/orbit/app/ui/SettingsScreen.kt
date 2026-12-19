// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Intent
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.BuildConfig
import dev.orbit.app.R
import dev.orbit.app.data.OrbitState
import dev.orbit.app.data.SettingsData
import dev.orbit.app.phonelink.PhoneTls
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.Kinds
import dev.orbit.shared.Releases
import java.time.Instant

/**
 * Settings, the same layout as the desktop's narrow window (PR #3): a search field, then the categories in grouped
 * cards (icon, label, a current value, chevron). A category opens on its own page; Back returns to the list. Search:
 * every typed word must start a word of a setting's name or keywords ([SettingsCats.ITEMS]); a result opens its
 * category, scrolls to the row and tints it. [focus] (palette, deep links) opens a category once. A page draws every
 * setting it has; only a feature turned off hides some (SettingsRows.kt).
 * Features: each feature has a page (its switch, its line, then its settings: SettingsBlocks.kt), opened from its row
 * in Features, from search and from every old route into the sections its settings left. A shown feature of several
 * parts (FeaturesPage.kt) has one page for all of them: its switch, then each part's switch and, while that part is on,
 * its settings; a route into one of those parts lands there.
 */
@Composable
fun SettingsScreen(
    vm: MainViewModel, state: OrbitState, settings: SettingsData, onShowSsid: (Boolean) -> Unit,
    onBack: () -> Unit, onScan: () -> Unit, onAdd: () -> Unit, onRunSetup: () -> Unit, onPermissions: () -> Unit,
    focus: String? = null, onFocused: () -> Unit = {}, onTurnOff: () -> Unit = {},
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val focusManager = LocalFocusManager.current
    var dialog by rememberSaveable { mutableStateOf<String?>(null) }
    var cat by rememberSaveable { mutableStateOf<String?>(null) }
    var query by rememberSaveable { mutableStateOf("") }
    var target by remember { mutableStateOf<SettingTarget?>(null) }
    val list = rememberLazyListState()
    val toast by vm.toast.collectAsStateWithLifecycle()
    val reduced = Orbit.reducedMotion
    // Features (FeaturesPage.kt): what is off hides its rows here and in search.
    val off = rememberFeaturesOff(settings)
    // One setter for the Features list and the pages, here so a setup it starts (a disclosure, Android's permission
    // prompt) outlives going from the list to the page.
    val setFeature = rememberFeatureSetter(vm)
    val features = remember { loadFeatures(context) }
    // About → Advanced settings: off hides the advanced rows (SettingsCats.ADVANCED) on every page and in search.
    val advanced by remember { UiPrefs.get(context) }.advanced.collectAsStateWithLifecycle()
    val groups = remember { loadFeatureGroups(context) }
    val shownList = remember(groups) { groups.flatMap { it.features } }
    // A part of a shown feature of several parts lives on that feature's page.
    val pageFor: (String) -> String = { id ->
        SettingsCats.featureOf(id)?.let { dev.orbit.shared.Features.shownOf(it, shownList) }?.takeIf { it.several }
            ?.let { SettingsCats.shownPage(it.id) } ?: id
    }
    // Where Back from a feature's page goes: Features when it was opened there, else where it came from.
    var back by rememberSaveable { mutableStateOf<String?>(null) }

    val open: (String, String?) -> Unit = { id0, row ->
        val id = pageFor(id0)
        focusManager.clearFocus()
        if (id == SettingsCats.PERMS) onPermissions()
        else if (id == SettingsCats.FEATURES) { target = null; back = null; cat = id }
        // Turn Orbit off has no page: its result asks the question (or, while off, turns it on).
        else if (id == SettingsCats.ORBIT_OFF) { if (vm.orbitOff.value) vm.setOrbitOff(false) else onTurnOff() }
        else {
            target = row?.let { SettingTarget(it, (target?.seq ?: 0) + 1) }
            back = if (cat == SettingsCats.FEATURES && (SettingsCats.isPage(id) || SettingsCats.shownOf(id) != null)) SettingsCats.FEATURES else null
            cat = id
        }
    }
    val close = { cat = back; back = null; target = null }
    // A jump from elsewhere (the palette's keywords, Home's connection card) names a category, and sometimes its row.
    LaunchedEffect(focus) {
        val f = focus ?: return@LaunchedEffect
        SettingsCats.catOf(f)?.let { query = ""; open(it, SettingsCats.rowOf(f)) }
        onFocused()
    }
    // Registered after the app's own Back handler, so they win: Back closes the category, then clears the search.
    BackHandler(enabled = cat == null && query.isNotEmpty()) { query = "" }
    BackHandler(enabled = cat != null) { close() }

    Box(Modifier.fillMaxSize().background(c.bg)) {
        AnimatedContent(
            targetState = cat,
            label = "settings",
            transitionSpec = {
                when {
                    reduced -> fadeIn(tween(120)) togetherWith fadeOut(tween(120))
                    targetState != null -> slideInHorizontally(OrbitSprings.smooth()) { it / 4 } + fadeIn() togetherWith fadeOut(tween(160))
                    else -> fadeIn(tween(200)) togetherWith slideOutHorizontally(tween(220)) { it / 4 } + fadeOut(tween(180))
                }
            },
        ) { shown ->
            val k = SettingsCats.cat(shown)
            if (shown == SettingsCats.FEATURES) {
                Column(Modifier.fillMaxSize()) {
                    ScreenHeader("Features", onBack = close)
                    Column(
                        Modifier.fillMaxSize().verticalScroll(rememberScrollState())
                            .padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 48.dp),
                    ) {
                        FeaturesList(groups, off, setFeature) { id -> open(id, null) }
                        Spacer(Modifier.navigationBarsPadding())
                    }
                }
            } else if (SettingsCats.shownOf(shown) != null) {
                // A shown feature of several parts: its switch, then each part's switch and (while on) its settings.
                val sf = shownList.firstOrNull { it.id == SettingsCats.shownOf(shown) }
                CompositionLocalProvider(LocalSettingTarget provides target) {
                Column(Modifier.fillMaxSize()) {
                    ScreenHeader(sf?.name.orEmpty(), onBack = close)
                    Column(
                        Modifier.fillMaxSize().verticalScroll(rememberScrollState())
                            .padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 48.dp),
                    ) {
                        if (sf != null) {
                            val on = dev.orbit.shared.Features.isOn(sf, off)
                            val first = SettingsCats.cat(SettingsCats.page(sf.parts.first()))
                            // Its on/off is Features' row (the one master switch); here, how it stands.
                            Panel {
                                SettingRow(sf.name, if (on) sf.line else FeatureText.SOME_PARTS, icon = first?.icon) { FeatureState(on) }
                            }
                            sf.parts.forEach { part ->
                                val pk = SettingsCats.cat(SettingsCats.page(part)) ?: return@forEach
                                val pf = features.firstOrNull { it.id == part }
                                val partOn = part !in off
                                Spacer(Modifier.height(16.dp))
                                FeatureTop(part, pk, pf?.line, partOn, title = pf?.let { FeatureText.partName(it, sf) } ?: pk.label) { setFeature(part, it) }
                                if (partOn) CompositionLocalProvider(LocalRowFilter provides RowFilter(pk.id, off, advanced)) {
                                    CategoryPage(pk.id, vm, state, settings, onShowSsid, onScan, onAdd, onRunSetup, onPermissions) {
                                        if (it == GO_AWAY) open(SettingsCats.CONN, "Away from home") else dialog = it
                                    }
                                }
                            }
                        }
                        Spacer(Modifier.navigationBarsPadding())
                    }
                }
                }
            } else if (k == null) {
                CategoryList(vm, settings, list, query, { query = it }, open, onBack, onTurnOff, off, shownList, advanced)
            } else {
                // A feature's page: while the feature is off, only its switch and one line.
                val feature = SettingsCats.featureOf(k.id)
                val featureOn = feature == null || feature !in off
                // Anything to set besides the page's own switch (Clipboard sync has only its switch).
                val anything = SettingsCats.ITEMS.any { it.cat == k.id && !SettingsCats.isSwitch(it) }
                CompositionLocalProvider(LocalSettingTarget provides target, LocalRowFilter provides RowFilter(k.id, off, advanced)) {
                Column(Modifier.fillMaxSize()) {
                    ScreenHeader(k.label, onBack = close)
                    Column(
                        Modifier.fillMaxSize().verticalScroll(rememberScrollState())
                            .padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 48.dp),
                    ) {
                        if (feature != null) {
                            // The part is all of its shown feature here: the shown feature's words (Features).
                            val line = dev.orbit.shared.Features.shownOf(feature, shownList)?.takeIf { !it.several }?.line
                                ?: features.firstOrNull { it.id == feature }?.line
                            // Features is the one place to turn it on or off: here, how it stands.
                            FeatureTop(feature, k, line, featureOn, switch = false) { setFeature(feature, it) }
                        }
                        if (featureOn) {
                            CategoryPage(k.id, vm, state, settings, onShowSsid, onScan, onAdd, onRunSetup, onPermissions) {
                                // "Needs Tailscale" lines link to Connections' Away from home row (HOMEFIRST).
                                if (it == GO_AWAY) open(SettingsCats.CONN, "Away from home") else dialog = it
                            }
                            if (feature != null && !anything && SettingsBlocks.of(k.id).isEmpty()) FeatureNote(FeatureText.NOTHING_TO_SET)
                        } else FeatureOffNote { open(SettingsCats.FEATURES, null) }
                        Spacer(Modifier.navigationBarsPadding())
                    }
                }
                }
            }
        }
        ToastHost(toast, Modifier.align(Alignment.BottomCenter).navigationBarsPadding())
    }

    when (dialog) {
        "excluded" -> ExcludedAppsDialog(vm, settings) { dialog = null }
        "popupapps" -> PopupAppsDialog(vm, settings) { dialog = null } // PROTOCOL 33
        "othernotifs" -> OtherNotificationsSheet(vm, settings) { dialog = null }
        "whatsnew" -> WhatsNewSheet(appVersion(context)) { dialog = null }
        "licences" -> LicencesSheet { dialog = null }
        "pairphone" -> PairPhoneDialog(vm, onScan = { dialog = null; onScan() }) { dialog = null }
        "guide" -> {
            val news = remember { Releases.upTo(loadReleases(context), appVersion(context)).take(1) }
            GuideDialog(news, { dialog = null }, onPermissions = { dialog = null; onPermissions() })
        }
        "name" -> TextDialog(
            "Phone name", "Name", settings.phoneName, "Save",
            onConfirm = { vm.setPhoneName(it); dialog = null }, onDismiss = { dialog = null },
            keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Words),
        )
        else -> dialog?.takeIf { it.startsWith("unpair:") }?.let { d -> settings.agent(d.removePrefix("unpair:")) }?.let { a ->
            ConfirmDialog(
                "Unpair ${a.name}?", "Unpair", onConfirm = { vm.removeAgent(a.id, a.name); dialog = null }, onDismiss = { dialog = null },
                text = "This phone forgets its pairing with ${a.name}. To use it again, pair it from the PC's “Pair a device”.",
            )
        }
    }
}

/** The first page: search, then the categories in their groups, or the search results. */
@Composable
private fun CategoryList(
    vm: MainViewModel, settings: SettingsData, list: LazyListState, query: String, onQuery: (String) -> Unit,
    open: (String, String?) -> Unit, onBack: () -> Unit, onTurnOff: () -> Unit, off: Set<String> = emptySet(),
    shown: List<dev.orbit.shared.ShownFeature> = emptyList(), advanced: Boolean = true,
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val results = remember(query, advanced) { SettingsCats.search(query, advanced) }
    val orbitOff by vm.orbitOff.collectAsStateWithLifecycle()
    val powerBusy by vm.powerBusy.collectAsStateWithLifecycle()
    val values = rememberCatValues(vm, settings)
    // A setting of a feature turned off is still found: it says so and opens Features.
    val turnedOff = dev.orbit.shared.Features.TURNED_OFF to c.faint
    val featureOff = { i: dev.orbit.shared.SettingsSearch.Item -> !SettingsCats.itemOn(i, off) }
    Column(Modifier.fillMaxSize().imePadding()) {
        ScreenHeader("Settings", "Orbit ${remember { appVersion(context) }}", onBack = onBack)
        SearchField(query, onQuery) {
            results.firstOrNull()?.let { (k, items) ->
                val first = items.firstOrNull()
                // A setting of a feature turned off opens its page, which shows the switch.
                open(k.id, first?.takeUnless(featureOff)?.target)
            }
        }
        LazyColumn(
            Modifier.fillMaxSize(), state = list,
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 0.dp, bottom = 48.dp),
        ) {
            if (query.isBlank()) {
                // Turn Orbit off / on: the first thing here (not a feature, always there).
                item(key = "power") {
                    Column(Modifier.padding(top = 12.dp)) {
                        OrbitPowerPanel(orbitOff, powerBusy, onTurnOff, onTurnOn = { vm.setOrbitOff(false) }, Modifier)
                    }
                }
                // Features: right below (not a category: it has no settings of its own).
                item(key = "features") {
                    Column {
                        Spacer(Modifier.height(16.dp))
                        Panel {
                            val count = remember(off, shown) { shown.count { dev.orbit.shared.Features.isOn(it, off) } to shown.size }
                            CatRow("Features", R.drawable.ic_sparkles, "${count.first} of ${count.second} on" to c.muted) {
                                open(SettingsCats.FEATURES, null)
                            }
                        }
                    }
                }
                // The feature pages aren't listed here: Features lists them.
                SettingsCats.GROUPS.filter { it != SettingsCats.PAGES }.forEach { g ->
                    val cats = SettingsCats.ALL.filter { it.id !in SettingsCats.TOP && it.group == g && SettingsCats.catShown(it.id, off) }
                    if (cats.isNotEmpty()) item(key = "group:$g") {
                        Column {
                            if (g.isEmpty() || g == "end") Spacer(Modifier.height(16.dp)) else SectionLabel(g)
                            Panel {
                                cats.forEachIndexed { i, k ->
                                    if (i > 0) Divider()
                                    CatRow(k.label, k.icon, values[k.id]) { open(k.id, null) }
                                }
                            }
                        }
                    }
                }
            } else if (results.isEmpty()) {
                item(key = "none") {
                    Text("No settings match “${query.trim()}”.", style = MaterialTheme.typography.bodyMedium, color = c.muted,
                        modifier = Modifier.padding(horizontal = 4.dp, vertical = 16.dp))
                }
            } else results.forEach { (k, items) ->
                item(key = "hit:${k.id}") {
                    Column {
                        SectionLabel(if (k.id == SettingsCats.ORBIT_OFF && orbitOff) "Turn Orbit on" else k.label)
                        Panel {
                            if (items.isEmpty()) {
                                if (!SettingsCats.catShown(k.id, off)) {
                                    CatRow(k.label, k.icon, turnedOff) { open(if (SettingsCats.isPage(k.id)) k.id else SettingsCats.FEATURES, null) }
                                } else {
                                    CatRow(k.label, k.icon, values[k.id]) { open(k.id, null) }
                                }
                            }
                            items.forEachIndexed { i, it ->
                                if (i > 0) Divider()
                                // While Orbit is off, its row is found as what it does now.
                                val label = if (it.id == "orbit-off" && orbitOff) "Turn Orbit on" else it.label
                                if (featureOff(it)) CatRow(label, k.icon, turnedOff) { open(k.id, null) }
                                else CatRow(label, k.icon, null) { open(k.id, it.target) }
                            }
                        }
                    }
                }
            }
            item(key = "end") { Spacer(Modifier.navigationBarsPadding()) }
        }
    }
}

/** A category (or search result) row: icon, label, current value, chevron. */
@Composable
private fun CatRow(label: String, icon: Int, value: Pair<String, Color>?, onClick: () -> Unit) {
    val c = Orbit.colors
    SettingRow(label, null, onClick, icon = icon, trailing = {
        Row(verticalAlignment = Alignment.CenterVertically) {
            value?.let { (text, color) ->
                Text(text, style = MaterialTheme.typography.bodySmall, color = color, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.widthIn(max = 140.dp))
                Spacer(Modifier.width(6.dp))
            }
            Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp)
        }
    })
}

/** "Search settings": the palette's pill field. Enter opens the first match. */
@Composable
private fun SearchField(query: String, onQuery: (String) -> Unit, onGo: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.padding(horizontal = 16.dp, vertical = 4.dp).fillMaxWidth().heightIn(min = 48.dp).clip(PillShape).background(c.surface)
            .padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(R.drawable.ic_search, c.muted, 18.dp)
        Spacer(Modifier.width(12.dp))
        Box(Modifier.weight(1f)) {
            if (query.isEmpty()) Text("Search settings", style = MaterialTheme.typography.bodyLarge, color = c.faint, maxLines = 1)
            BasicTextField(
                query, onQuery, Modifier.fillMaxWidth().semantics { contentDescription = "Search settings" },
                singleLine = true, textStyle = MaterialTheme.typography.bodyLarge.copy(color = c.text), cursorBrush = SolidColor(c.text),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search, autoCorrectEnabled = false),
                keyboardActions = KeyboardActions(onSearch = { onGo() }),
            )
        }
        if (query.isNotEmpty()) IconBtn(R.drawable.ic_close, "Clear search", { onQuery("") })
        else Spacer(Modifier.size(48.dp))
    }
}

/** The few current values the list shows next to a category (theme, paired count, lock…), like the desktop. */
@Composable
private fun rememberCatValues(vm: MainViewModel, settings: SettingsData): Map<String, Pair<String, Color>> {
    val c = Orbit.colors
    val context = LocalContext.current
    val prefs = remember { UiPrefs.get(context) }
    val theme by prefs.theme.collectAsStateWithLifecycle()
    val phones by vm.phoneStore.data.collectAsStateWithLifecycle()
    val (allowed, total) = rememberPermissionSummary(vm)
    val muted = c.muted
    val paired = settings.agents.size + phones.phones.size
    return mapOf(
        SettingsCats.GENERAL to (settings.phoneName to muted),
        SettingsCats.LOOK to (when (theme) { UiPrefs.THEME_DARK -> "Dark"; UiPrefs.THEME_LIGHT -> "Light"; else -> "System" } to muted),
        SettingsCats.PAIRED to ((if (paired == 0) "None" else "$paired paired") to muted),
        SettingsCats.PERMS to (if (allowed >= total) "All allowed" to muted else "$allowed of $total" to c.warn),
        SettingsCats.LOCK to ((if (!settings.appLock) "Off" else if (settings.lockActions) "On · actions too" else "On") to muted),
        SettingsCats.ABOUT to (remember { appVersion(context) } to muted),
    )
}

/** One category's or feature page's settings: its blocks (SettingsBlocks.kt), the section composables they always were. */
@Composable
private fun CategoryPage(
    id: String, vm: MainViewModel, state: OrbitState, settings: SettingsData, onShowSsid: (Boolean) -> Unit,
    onScan: () -> Unit, onAdd: () -> Unit, onRunSetup: () -> Unit, onPermissions: () -> Unit, dialog: (String) -> Unit,
) {
    if (id == SettingsCats.PERMS) LaunchedEffect(Unit) { onPermissions() } // its own screen; the list opens it directly
    SettingsBlocks.of(id).forEach { b -> BlockView(b, vm, state, settings, onShowSsid, onScan, onAdd, onRunSetup, dialog) }
}

/** One block, drawn as its section drew it before features had pages. */
@Composable
private fun BlockView(
    b: Block, vm: MainViewModel, state: OrbitState, settings: SettingsData, onShowSsid: (Boolean) -> Unit,
    onScan: () -> Unit, onAdd: () -> Unit, onRunSetup: () -> Unit, dialog: (String) -> Unit,
) {
    val c = Orbit.colors
    val context = LocalContext.current
    val chevron: @Composable () -> Unit = { Glyph(R.drawable.ic_chevron_right, c.muted, 16.dp) }
    when (b) {
        Block.GENERAL -> {
            Panel {
                SettingRow("Name", settings.phoneName, { dialog("name") }, icon = R.drawable.ic_phone,
                    trailing = { Glyph(R.drawable.ic_edit, c.muted, 16.dp) })
                Divider()
                SettingRow("Share battery and network", "Your other devices see this phone's battery and network",
                    { vm.setReportEnabled(!settings.reportEnabled) }) { OrbitSwitch(settings.reportEnabled, vm::setReportEnabled) }
                IndexedRow("Show Wi-Fi name") {
                Divider()
                // On while location was taken away later: said, with the way back (onShowSsid asks again).
                val resume = rememberResumeTick()
                val located = remember(resume, settings.showSsid) { dev.orbit.app.find.Locator.hasPermission(context) }
                val noLocation = settings.showSsid && !located
                SettingRow("Show Wi-Fi name",
                    if (noLocation) "Location isn't allowed · the name can't show" else "Shows which Wi-Fi this phone is on. Needs location access",
                    { onShowSsid(!settings.showSsid) }, subtitleColor = if (noLocation) c.warn else c.muted) {
                    if (noLocation) TextBtn("Allow", { onShowSsid(true) })
                    OrbitSwitch(settings.showSsid, onShowSsid)
                }
                }
            }
            SectionLabel("Background & battery")
            Panel { BackgroundPanel(vm, settings) }
            SectionLabel("Widget devices")
            Panel { WidgetDevices(vm, state, settings) }
            SectionLabel("Orbit power saver")
            Panel { PhoneSaverRows(vm) }
        }
        Block.LOOK -> {
            val prefs = remember { UiPrefs.get(context) }
            val theme by prefs.theme.collectAsStateWithLifecycle()
            val reduce by prefs.reduceMotion.collectAsStateWithLifecycle()
            Panel {
                Row(Modifier.then(settingHighlight("Theme")).fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf(UiPrefs.THEME_SYSTEM to "System", UiPrefs.THEME_DARK to "Dark", UiPrefs.THEME_LIGHT to "Light").forEach { (tid, label) ->
                        Box(Modifier.weight(1f)) { TextChip(label, selected = theme == tid) { prefs.setTheme(tid) } }
                    }
                }
                Divider()
                SettingRow("Reduce motion", "Fades instead of moving animations. Also follows Android's Remove animations",
                    { prefs.setReduceMotion(!reduce) }) { OrbitSwitch(reduce) { prefs.setReduceMotion(it) } }
                Divider()
                HomeLookRow(prefs)
            }
        }
        Block.PAIR -> {
            Panel {
                SettingRow("Scan a pairing code", "A PC's or your other phone's QR code", onScan, icon = R.drawable.ic_scan, trailing = chevron)
                Divider()
                SettingRow(
                    "Show this phone's code", if (PhoneTls.supported) "Pair your other phone with this one" else "Needs Android 10 or newer on both phones",
                    if (PhoneTls.supported) ({ dialog("pairphone") }) else null, icon = R.drawable.ic_qr, trailing = chevron,
                )
                Divider()
                SettingRow("Add a device", "Bluetooth, a tag, or any device by its address", onAdd, icon = R.drawable.ic_plus, trailing = chevron)
            }
            Hint("On a PC: open Orbit → Pair a device, then scan its code here.")
        }
        Block.PAIRED -> {
            SectionLabel("Paired PCs")
            Panel {
                if (settings.agents.isEmpty()) SettingRow("No PCs paired", "Open Orbit on your PC → Pair a device")
                settings.agents.forEachIndexed { i, a ->
                    if (i > 0) Divider()
                    val d = state.device(a.id)
                    val err = state.agentErrors[a.id]
                    Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).padding(start = 12.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (d != null) OrbitRing(d, 40.dp) else Glyph(R.drawable.ic_pc, c.muted, 20.dp)
                        Spacer(Modifier.width(12.dp))
                        Column(Modifier.weight(1f)) {
                            Text(a.name, style = MaterialTheme.typography.titleSmall, color = c.text)
                            Text(
                                listOfNotNull(
                                    err ?: if (d?.online == true) "Online" else "Offline",
                                    d?.trust?.let { "Trust: " + trustLabel(it) },
                                ).joinToString(" · "),
                                style = MaterialTheme.typography.bodySmall, color = if (err != null) c.bad else c.muted,
                            )
                        }
                        IconBtn(R.drawable.ic_trash, "Unpair ${a.name}", { dialog("unpair:${a.id}") })
                    }
                    // PROTOCOL 19.6: what this PC may do with the phone's texts, calls and notifications, per PC.
                    if (settings.shareTelephony) Column(Modifier.padding(start = 40.dp)) {
                        val grant = a.id in settings.telGrantPcs
                        SettingRow("Texts, calls and notification replies without asking", "Let ${a.name} send texts, make calls and reply to notifications without asking",
                            { vm.setTelGrant(a.id, !grant) }) { OrbitSwitch(grant) { vm.setTelGrant(a.id, it) } }
                        val reads = settings.telReadable(a.id)
                        SettingRow("Read texts, contacts and call log", "${a.name} can see your texts, contacts and recent calls",
                            { vm.setTelRead(a.id, !reads) }) { OrbitSwitch(reads) { vm.setTelRead(a.id, it) } }
                    }
                }
                Divider()
                Row(Modifier.fillMaxWidth().padding(12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    PrimaryButton("Pair a PC", onScan, Modifier.weight(1f), icon = R.drawable.ic_qr)
                    GhostButton("Add device", onAdd, Modifier.weight(1f), icon = R.drawable.ic_plus)
                }
            }
            PhoneLinkSection(vm, state, onScan) { dialog(GO_AWAY) } // PHONE-LINK 2–4
            if (state.hiddenDevices.isNotEmpty()) {
                SectionLabel("Hidden devices")
                Panel {
                    state.hiddenDevices.forEachIndexed { i, d ->
                        if (i > 0) Divider()
                        SettingRow(d.name, Kinds.label(d.kind), icon = Kinds.icon(d.kind)) { TextBtn("Show", { vm.setHidden(d, false) }) }
                    }
                }
            }
        }
        // Calls & notifications' module rows: each module's switch is its page's switch now; its details are here.
        Block.TELEPHONY -> Panel { TelephonyPanel(vm, settings) }
        Block.PAUSE_ON_CALL -> IndexedRow("Pause PC media on incoming call") { Panel { PauseOnCallRow(vm, settings) } }
        Block.NOTIFICATION_SYNC -> Panel { NotificationSyncPanel(vm, settings) { dialog("excluded") } }
        Block.REMOTE_HINT -> Hint("Open a PC and tap Remote. The PC asks before the first session unless you allowed it there.")
        Block.OTHER_NOTIFICATIONS -> {
            // PROTOCOL 33: what other devices send, whatever this phone sends
            IndexedRow("Notifications from other devices", "Notifications in Orbit") {
            SectionLabel("From your other devices")
            Panel { OtherNotificationsPanel(vm, settings, onAllowed = { dialog("popupapps") }, onList = { dialog("othernotifs") }) }
            }
        }
        Block.SYNC -> SyncSection(vm, settings, label = false) // docs/SYNC.md §1
        Block.HOME_WIFI -> {
            // ---- Smart triggers (PROTOCOL 26) ----
            IndexedRow("Home Wi-Fi") {
            SectionLabel("Automation")
            Panel { HomeWifiRow(settings) }
            }
            // ---- end Smart triggers ----
        }
        Block.PC_MEDIA -> {
            IndexedRow("Send new screenshots to", "Receive screenshots", "Share photos with", "Always allowed") {
            PcMediaSection(settings) // PROTOCOL 29.5: screenshots, "Always allow"; each page draws its own rows
            }
        }
        Block.ALERTS -> Panel {
            AlertsPanel(vm, state, settings)
            // Location: what left-behind alerts need.
            IndexedRow("Location") {
            Divider()
            LocationPanel()
            }
        }
        Block.CALENDAR -> CalendarSection(settings, label = false, switch = false) // PROTOCOL 25.1
        Block.AGENT_CALLS -> AgentCallsSection(label = false) // docs/NOTES.md 6 "calls"
        Block.CONNECTIONS -> Panel { ConnectionsPanel(vm, state, settings) }
        Block.LOCK -> Panel { LockPanel(vm, settings) }
        Block.SCREEN_VIEW -> {
            val labs by vm.labsScreen.collectAsStateWithLifecycle()
            IndexedRow("Screen view & control") { Panel {
                SettingRow(
                    "Screen view & control", if (labs) "On for a paired PC · open that PC here to see its screen" else "Off · turn it on in Orbit on your PC (Settings → Screen sharing)",
                    icon = R.drawable.ic_pc,
                ) { Tag(if (labs) "On" else "Off", if (labs) c.live else c.muted) }
                Hint("Experimental. Each session still asks on the PC unless you chose “Always allow” there.")
            } }
        }
        Block.ADB -> IndexedRow("Use this phone from your PC") { // Advanced: developer
            SectionLabel("Use this phone from your PC")
            Panel { ControlPanel() } // CTRL-CONTRACT: the Orbit app's own way, no adb
            Spacer(Modifier.height(8.dp))
            Panel { AdbHelpPanel(state) }
        }
        Block.ABOUT -> {
            Panel {
                SettingRow("Orbit ${remember { appVersion(context) }}", settings.phoneId.ifEmpty { null }, icon = R.drawable.ic_orbit)
                Divider()
                SettingRow("Tour and what's new", "This version's news, a short tour and Quick start", { dialog("guide") }, icon = R.drawable.tour_sparkles)
                Divider()
                SettingRow("All release notes", "Every version's changes", { dialog("whatsnew") }, icon = R.drawable.ic_orbit)
                Divider()
                SettingRow("Open-source licences", "Orbit's licence, its source code and third-party notices", { dialog("licences") }, icon = R.drawable.ic_file)
                Divider()
                SettingRow("Privacy", "What Orbit keeps, where, and what leaves your devices", { openPrivacy(context) }, icon = R.drawable.tour_shield)
                Divider()
                SettingRow("Run setup again", "Connect to your PC and allow the basics, again", onRunSetup, icon = R.drawable.ic_restart)
                Divider()
                // Off: tuning, test and developer rows hide; their values stay and keep applying.
                val prefs = remember { UiPrefs.get(context) }
                val advanced by prefs.advanced.collectAsStateWithLifecycle()
                Box(Modifier.then(settingHighlight("Advanced settings"))) {
                    SettingRow("Advanced settings", "Also show tuning, test and developer settings", { prefs.setAdvanced(!advanced) },
                        icon = R.drawable.ic_settings) { OrbitSwitch(advanced) { prefs.setAdvanced(it) } }
                }
            }
        }
    }
}

/**
 * Orbit power saver on this phone (PROTOCOL 18, PhoneSaver): refresh less often, no moving animations. Also on with
 * Android's Battery Saver (when it follows it) or while a paired PC has its Orbit power saver on.
 */
@Composable
private fun PhoneSaverRows(vm: MainViewModel) {
    val context = LocalContext.current
    val prefs = remember { UiPrefs.get(context) }
    val own by prefs.saver.collectAsStateWithLifecycle()
    val follow by prefs.saverFollow.collectAsStateWithLifecycle()
    val state by vm.repo.state.collectAsStateWithLifecycle()
    val pm = remember { context.getSystemService(android.os.PowerManager::class.java) }
    val why = dev.orbit.shared.PhoneSaver.why(own, follow, pm?.isPowerSaveMode == true, state.devices)
    LaunchedEffect(own, follow, state.devices) { vm.repo.saverNow() }
    SettingRow("Orbit power saver", dev.orbit.shared.PhoneSaver.text(why), { prefs.setSaver(!own) }) {
        OrbitSwitch(own) { prefs.setSaver(it) }
    }
    IndexedRow("With Battery Saver") { // Advanced
    Divider()
    SettingRow("With Battery Saver", "Turns on with Android's Battery Saver", { prefs.setSaverFollow(!follow) }) {
        OrbitSwitch(follow) { prefs.setSaverFollow(it) }
    }
    }
}

/** Checkbox list; order = widget order (checked first, movable). Empty selection = every visible device. */
@Composable
private fun WidgetDevices(vm: MainViewModel, state: OrbitState, settings: SettingsData) {
    val c = Orbit.colors
    val visible = state.visible
    val selected = settings.widgetDeviceIds.filter { id -> visible.any { it.id == id } }
    val explicit = selected.isNotEmpty()
    val effective = if (explicit) selected else visible.map { it.id }
    val rows: List<Device> = effective.mapNotNull { state.device(it) } + visible.filter { it.id !in effective }
    Text(
        if (explicit) "The widget (the first one when it's small) shows these, in this order."
        else "Showing every device. Uncheck some to choose and order them.",
        style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 4.dp),
    )
    rows.forEach { d ->
        val idx = effective.indexOf(d.id)
        val checked = idx >= 0
        val toggle: (Boolean) -> Unit = { on -> vm.setWidgetDeviceIds(if (on) effective + d.id else effective - d.id) }
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).toggleable(checked, role = Role.Checkbox, onValueChange = toggle).padding(horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Box(Modifier.size(48.dp), contentAlignment = Alignment.Center) { OrbitCheckbox(checked, null) }
            Text(d.name, style = MaterialTheme.typography.bodyMedium, color = if (checked) c.text else c.muted, maxLines = 1, modifier = Modifier.weight(1f))
            if (checked) {
                IconBtn(R.drawable.ic_chevron_right, "Move ${d.name} up", { vm.setWidgetDeviceIds(effective.move(idx, -1)) }, Modifier.rotate(-90f), enabled = idx > 0)
                IconBtn(R.drawable.ic_chevron_right, "Move ${d.name} down", { vm.setWidgetDeviceIds(effective.move(idx, 1)) }, Modifier.rotate(90f), enabled = idx < effective.lastIndex)
            }
        }
    }
    if (explicit) Row(Modifier.padding(start = 6.dp, bottom = 4.dp)) { TextBtn("Show all devices", { vm.setWidgetDeviceIds(emptyList()) }, c.muted) }
}

/**
 * Turns module [id] on or off the one way there is: on shows its prominent disclosure (Disclosure.kt) and asks, in one
 * step, for what it's missing of what it needs (OrbitRepository.permissionsFor: Calls asks for calls and texts only;
 * contact names have their own switch on its page), then notification access when it needs it; off just turns it off
 * and keeps every permission. ModuleRow and the Features page (FeaturesPage.kt) both use it.
 */
@Composable
fun rememberModuleSetter(vm: MainViewModel, id: String, title: String): (Boolean) -> Unit {
    // SMS, calls and notification access show their prominent disclosure (Disclosure.kt) before Android asks.
    val disclose = rememberDisclosureGate()
    var skipped by remember { mutableStateOf(false) }
    // Mirroring needs notification access: a system settings screen, not a runtime permission.
    val listenerPage: () -> Unit = {
        if (id == ModuleIds.NOTIFICATIONS && !vm.repo.notificationAccessGranted()) disclose.openNotificationAccess()
    }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { res ->
        vm.setModule(id, true)
        if (skipped || res.values.any { !it }) vm.toast("$title is on · some permissions were not allowed", false) else vm.toast("$title is on")
        listenerPage()
    }
    val set: (Boolean) -> Unit = { want ->
        if (!want) vm.setModule(id, false)
        else {
            val missing = vm.repo.missingPermissionsFor(id)
            if (missing.isEmpty()) { vm.setModule(id, true); listenerPage() }
            else disclose.request(missing.toTypedArray()) { ok ->
                skipped = ok.size < missing.size
                launcher.launch(ok)
            }
        }
    }
    return set
}

/** A `dialog` value that opens Settings → Connections at "Away from home" instead of a dialog. */
const val GO_AWAY = "go:away"
