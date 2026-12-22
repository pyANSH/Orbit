// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.apps

/** An app's key is its launcher activity (`package/.Activity`) and its profile's serial (`#0`). */
object AppKeys {
    fun pkg(key: String): String = key.substringBefore('/')
}
