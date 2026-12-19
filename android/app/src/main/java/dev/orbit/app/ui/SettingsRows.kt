// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.compositionLocalOf

// Which rows a Settings page draws. A row hides by its title, looked up in the one index (SettingsCats.ITEMS), so there
// is no second list to keep: SettingsRowsTest fails when a hidden title isn't indexed. A feature turned off in Features
// hides its rows (SettingsCats.featureOff), and a row the index puts on another page hides (SettingsCats.elsewhere): a
// feature's page shows only its own settings. A row the index marks advanced (SettingsCats.ADVANCED) hides while About →
// Advanced settings is off. Hiding never changes a value.

/**
 * What a category page draws: [off] = the features turned off (FeatureTable.offIds), whose rows hide; [advanced] =
 * About → Advanced settings (UiPrefs.advanced): off hides the advanced rows.
 */
@Immutable
data class RowFilter(val cat: String, val off: Set<String> = emptySet(), val advanced: Boolean = true)

/** Set on a Settings category page only; elsewhere (onboarding, other screens) every row shows. */
val LocalRowFilter = compositionLocalOf<RowFilter?> { null }

/**
 * Whether the row titled one of [titles] shows: always outside Settings; on a page, unless the index puts it on another
 * page or its feature is off.
 */
@Composable
fun settingShown(vararg titles: String): Boolean {
    val v = LocalRowFilter.current ?: return true
    // A block two pages share draws on each only the rows indexed there (SettingsBlocks.kt).
    val here = titles.filterNot { SettingsCats.elsewhere(v.cat, it) }
    if (titles.isNotEmpty() && here.isEmpty()) return false
    if (!v.advanced && here.isNotEmpty() && here.all { SettingsCats.advancedOnly(v.cat, it) }) return false
    return here.isEmpty() || !here.all { SettingsCats.featureOff(v.cat, it, v.off) }
}

/** Draws [content] (a row with the divider above it, or a whole block) when [settingShown]. */
@Composable
fun IndexedRow(vararg titles: String, content: @Composable () -> Unit) {
    if (settingShown(*titles)) content()
}

/** Whether advanced rows the index doesn't name (tuning, diagnostics) show: outside Settings always. */
@Composable
fun advancedShown(): Boolean = LocalRowFilter.current?.advanced ?: true

/** Draws [content], a row the index doesn't name, only while Advanced settings is on (or outside Settings). */
@Composable
fun AdvancedOnly(content: @Composable () -> Unit) {
    if (advancedShown()) content()
}
