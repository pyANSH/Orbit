// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.apps

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.LauncherActivityInfo
import android.content.pm.LauncherApps
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Rect
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.Process
import android.os.UserHandle
import android.os.UserManager
import android.provider.Settings
import android.util.LruCache
import androidx.compose.runtime.Immutable
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * One app as the launcher lists it. [key] names its launch activity and the profile it belongs to (an app installed
 * in the personal and the work profile is two entries), and is what favourites and the suggestions' history are stored under. [installed] is when it was first installed (ms).
 * [category] is Android's category for the app ([android.content.pm.ApplicationInfo.category], -1 for none), as a plain number.
 */
@Immutable
data class AppEntry(val key: String, val label: String, val packageName: String, val work: Boolean, val installed: Long = 0, val category: Int = -1)

/**
 * The phone's apps, from Android's own launcher service ([LauncherApps]): every activity an app offers a launcher, in
 * every profile of this user (personal, work). The list is read off the main thread, read again whenever Android says
 * an app was installed, removed, updated or (un)suspended, and icons are drawn to bitmaps off the main thread and kept
 * in a small cache. No "see all packages" permission: the manifest's `<queries>` names exactly this (launcher
 * activities).
 */
class AppRepo private constructor(private val app: Context) {
    private val launcher = app.getSystemService(LauncherApps::class.java)
    private val users = app.getSystemService(UserManager::class.java)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val _apps = MutableStateFlow<List<AppEntry>>(emptyList())
    /** In the alphabet's order. Empty until the first read. */
    val apps: StateFlow<List<AppEntry>> = _apps.asStateFlow()
    private val _loaded = MutableStateFlow(false)
    val loaded: StateFlow<Boolean> = _loaded.asStateFlow()
    private val _removed = MutableStateFlow<Set<String>>(emptySet())
    /** Packages Android said were uninstalled while the launcher ran: only these have their history forgotten. */
    val removed: StateFlow<Set<String>> = _removed.asStateFlow()

    @Volatile private var infos: Map<String, LauncherActivityInfo> = emptyMap()
    private val icons = LruCache<String, ImageBitmap>(ICON_CACHE)
    private var reload: Job? = null
    private var listening = false

    private val callback = object : LauncherApps.Callback() {
        override fun onPackageRemoved(packageName: String, user: UserHandle) {
            _removed.value = _removed.value + packageName
            changed(packageName)
        }
        override fun onPackageAdded(packageName: String, user: UserHandle) = changed(packageName)
        override fun onPackageChanged(packageName: String, user: UserHandle) = changed(packageName)
        override fun onPackagesAvailable(packageNames: Array<out String>, user: UserHandle, replacing: Boolean) = changed(null)
        override fun onPackagesUnavailable(packageNames: Array<out String>, user: UserHandle, replacing: Boolean) = changed(null)
        override fun onPackagesSuspended(packageNames: Array<out String>, user: UserHandle) = changed(null)
        override fun onPackagesUnsuspended(packageNames: Array<out String>, user: UserHandle) = changed(null)
    }

    /** Starts following app changes (once) and reads the list. */
    fun start() {
        if (!listening) {
            listening = true
            runCatching { launcher.registerCallback(callback, Handler(Looper.getMainLooper())) }
        }
        load()
    }

    /** An app changed: its icon may have too. Several changes in a row (a batch of updates) are one read. */
    private fun changed(packageName: String?) {
        if (packageName == null) icons.evictAll()
        else infos.filterValues { it.componentName.packageName == packageName }.keys.forEach { icons.remove(it) }
        load(settle = true)
        // Orbit itself was installed, updated or removed: its deck is another one now.
        if (packageName == null || packageName == dev.orbit.shared.Deck.ORBIT_PACKAGE) dev.orbit.launcher.deck.DeckClient.get(app).refreshSoon()
    }

    /**
     * Reads the list. A read Android fails (a busy system, a profile being switched) never empties it: the personal
     * profile must answer with at least one app, else the last list stays and the read is tried again shortly; a work
     * profile that can't be read keeps its last apps.
     */
    private fun load(settle: Boolean = false) {
        reload?.cancel()
        reload = scope.launch {
            if (settle) delay(250)
            var tries = 0
            while (!read()) {
                if (++tries >= READ_TRIES) return@launch
                delay(READ_RETRY_MS * tries)
            }
        }
    }

    private fun read(): Boolean {
            val found = LinkedHashMap<String, LauncherActivityInfo>()
            val list = ArrayList<AppEntry>()
            val me = Process.myUserHandle()
            val profiles = runCatching { launcher.profiles }.getOrNull()?.takeIf { me in it } ?: listOf(me)
            for (user in profiles) {
                val serial = runCatching { users.getSerialNumberForUser(user) }.getOrNull() ?: return false
                val activities = runCatching { launcher.getActivityList(null, user) }.getOrNull()
                if (activities == null || (user == me && activities.none { it.componentName.packageName != app.packageName })) {
                    if (user == me) return false
                    // the work profile didn't answer: its apps as they were
                    val suffix = "#$serial"
                    infos.filterKeys { it.endsWith(suffix) }.forEach { (k, v) -> found[k] = v }
                    list += _apps.value.filter { it.key.endsWith(suffix) }
                    continue
                }
                for (info in activities) {
                    val component = info.componentName
                    if (component.packageName == app.packageName) continue // the launcher doesn't list itself
                    val key = "${component.flattenToShortString()}#$serial"
                    found[key] = info
                    list += AppEntry(
                        key, info.label?.toString()?.trim().orEmpty().ifEmpty { component.packageName }, component.packageName, user != me,
                        runCatching { info.firstInstallTime }.getOrDefault(0L), runCatching { info.applicationInfo.category }.getOrDefault(-1),
                    )
                }
            }
            infos = found
            _apps.value = AppSearch.rank("", list, { it.label })
            _loaded.value = true
            return true
    }

    fun cachedIcon(key: String): ImageBitmap? = icons.get(key)

    /** The app's icon (with its work badge) as a bitmap of [sizePx], drawn off the main thread; null when it is gone. */
    suspend fun icon(key: String, sizePx: Int): ImageBitmap? {
        icons.get(key)?.let { return it }
        return withContext(Dispatchers.IO) {
            val info = infos[key] ?: return@withContext null
            runCatching {
                val drawable = info.getBadgedIcon(app.resources.displayMetrics.densityDpi)
                val bitmap = Bitmap.createBitmap(sizePx, sizePx, Bitmap.Config.ARGB_8888)
                drawable.bounds = Rect(0, 0, sizePx, sizePx)
                drawable.draw(Canvas(bitmap))
                bitmap.asImageBitmap().also { it.prepareToDraw(); icons.put(key, it) }
            }.getOrNull()
        }
    }

    /** Opens the app; false when Android refused (it was removed a moment ago, or its profile is paused). */
    fun launch(key: String, from: Rect? = null, options: Bundle? = null): Boolean {
        val info = infos[key] ?: return false
        return runCatching { launcher.startMainActivity(info.componentName, info.user, from, options) }.isSuccess
    }

    /** Android's "App info" page of the app. */
    fun openInfo(key: String) {
        val info = infos[key] ?: return
        runCatching { launcher.startAppDetailsActivity(info.componentName, info.user, null, null) }
    }

    /** Android's own "uninstall this app?" question. Nothing is removed without it. */
    fun uninstall(context: Context, key: String) {
        val info = infos[key] ?: return
        val intent = Intent(Intent.ACTION_DELETE, Uri.fromParts("package", info.componentName.packageName, null))
            .putExtra(Intent.EXTRA_USER, info.user).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching { context.startActivity(intent) }
    }

    fun component(key: String): ComponentName? = infos[key]?.componentName

    companion object {
        private const val ICON_CACHE = 320
        private const val READ_TRIES = 6
        private const val READ_RETRY_MS = 500L

        @Volatile private var instance: AppRepo? = null
        fun get(context: Context): AppRepo = instance ?: synchronized(this) {
            instance ?: AppRepo(context.applicationContext).also { instance = it }
        }

        /** Android's page where the home app is chosen. */
        fun homeSettings(): Intent = Intent(Settings.ACTION_HOME_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
}
