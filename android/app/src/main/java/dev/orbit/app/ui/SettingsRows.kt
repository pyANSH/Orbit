// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.compositionLocalOf

// Which rows a Settings page draws. A row hides by its title, looked up in the one index (SettingsCats.ITEMS), so there
// is no second list to keep: SettingsRowsTest fails when a hidden title isn't indexed. A feature turned off in Features
// hides its rows (SettingsCats.featureOff), and a row the index puts on another page hides (SettingsCats.elsewhere): a
// feature's page shows only its own settings. Hiding never changes a value.

/**
 * What a category page draws: [off] = the features turned off (FeatureTable.offIds), whose rows hide.
 */
@Immutable
data class RowFilter(val cat: String, val off: Set<String> = emptySet())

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
    return here.isEmpty() || !here.all { SettingsCats.featureOff(v.cat, it, v.off) }
}

/** Draws [content] (a row with the divider above it, or a whole block) when [settingShown]. */
@Composable
fun IndexedRow(vararg titles: String, content: @Composable () -> Unit) {
    if (settingShown(*titles)) content()
}
