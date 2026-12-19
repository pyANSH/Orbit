// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.content.Context
import android.content.SharedPreferences
import androidx.core.content.edit
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/** UI-only preferences (Appearance): kept out of OrbitSettings because nothing but the screens reads them. */
class UiPrefs private constructor(private val prefs: SharedPreferences) {
    private val _theme = MutableStateFlow(prefs.getString(THEME, THEME_SYSTEM) ?: THEME_SYSTEM)
    val theme: StateFlow<String> = _theme.asStateFlow()
    private val _reduceMotion = MutableStateFlow(prefs.getBoolean(REDUCE, false))
    val reduceMotion: StateFlow<Boolean> = _reduceMotion.asStateFlow()
    init {
        // Settings' Simple / Advanced view is gone: a choice an earlier build saved goes too.
        if (prefs.contains(OLD_SETTINGS_VIEW)) prefs.edit { remove(OLD_SETTINGS_VIEW) }
    }
    private val _saver = MutableStateFlow(prefs.getBoolean(SAVER, false))
    /** Orbit power saver on this phone, the switch itself (PhoneSaver: also on with Battery Saver or a PC's). */
    val saver: StateFlow<Boolean> = _saver.asStateFlow()
    private val _saverFollow = MutableStateFlow(prefs.getBoolean(SAVER_FOLLOW, false))
    /** Orbit power saver follows Android's Battery Saver (off by default). */
    val saverFollow: StateFlow<Boolean> = _saverFollow.asStateFlow()
    private val _homeLayout = MutableStateFlow(HomeLayout.read(prefs.getString(HOME_LAYOUT, null), prefs.getString(HOME_STYLE, null)))
    /** Home's look, its sections and the accent (HomeLayout); the accent colours the whole app (OrbitTheme). */
    val homeLayout: StateFlow<HomeLayout> = _homeLayout.asStateFlow()
    private val _advanced = MutableStateFlow(prefs.getBoolean(ADVANCED, false))
    /**
     * About → Advanced settings (off by default): shows the tuning, test and developer rows (SettingsCats.ADVANCED).
     * Hidden rows keep their values and keep applying.
     */
    val advanced: StateFlow<Boolean> = _advanced.asStateFlow()

    fun setTheme(value: String) {
        prefs.edit { putString(THEME, value) }
        _theme.value = value
    }

    fun setReduceMotion(on: Boolean) {
        prefs.edit { putBoolean(REDUCE, on) }
        _reduceMotion.value = on
    }

    fun setSaver(on: Boolean) {
        prefs.edit { putBoolean(SAVER, on) }
        _saver.value = on
    }

    fun setSaverFollow(on: Boolean) {
        prefs.edit { putBoolean(SAVER_FOLLOW, on) }
        _saverFollow.value = on
    }

    fun setAdvanced(on: Boolean) {
        prefs.edit { putBoolean(ADVANCED, on) }
        _advanced.value = on
    }

    /** Saves [layout] at once: Home and the theme follow it. The old "Home style" key goes with the first save. */
    fun setHomeLayout(layout: HomeLayout) {
        prefs.edit { putString(HOME_LAYOUT, layout.toJson()); remove(HOME_STYLE) }
        _homeLayout.value = layout
    }

    /** One-time flags (permission asked, hints shown). */
    fun flag(key: String): Boolean = prefs.getBoolean(key, false)
    fun setFlag(key: String) = prefs.edit { putBoolean(key, true) }
    fun clearFlag(key: String) = prefs.edit { remove(key) }

    /** A stored set of ids (Set up Orbit's decided features); empty when never saved. */
    fun ids(key: String): Set<String> = prefs.getStringSet(key, null)?.toSet().orEmpty()
    fun setIds(key: String, ids: Set<String>) = prefs.edit { putStringSet(key, HashSet(ids)) }

    /** The app version the guide last showed "New in" for (onboarding records it too); "" = never recorded. */
    fun seenVersion(): String = prefs.getString(SEEN_VERSION, "") ?: ""
    fun setSeenVersion(v: String) { if (v.isNotBlank()) prefs.edit { putString(SEEN_VERSION, v) } }

    companion object {
        const val THEME_SYSTEM = "system"
        const val THEME_DARK = "dark"
        const val THEME_LIGHT = "light"
        private const val THEME = "theme"
        /** Before 5.0's looks: "simple" or "ring" (read once, to start a ring user on the Rings look). */
        private const val HOME_STYLE = "home_style"
        private const val HOME_LAYOUT = "home_layout"
        private const val REDUCE = "reduce_motion"
        private const val SAVER = "orbit_saver"
        private const val SAVER_FOLLOW = "orbit_saver_battery_saver"
        private const val SEEN_VERSION = "seen_version"
        private const val ADVANCED = "advanced_settings"
        /** Settings' old Simple / Advanced choice: removed on start. */
        private const val OLD_SETTINGS_VIEW = "settings_advanced"

        @Volatile private var instance: UiPrefs? = null
        fun get(context: Context): UiPrefs = instance ?: synchronized(this) {
            instance ?: UiPrefs(context.applicationContext.getSharedPreferences("orbit_ui", Context.MODE_PRIVATE)).also { instance = it }
        }
    }
}
