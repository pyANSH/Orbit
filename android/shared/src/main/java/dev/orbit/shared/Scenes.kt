// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.shared

import kotlinx.serialization.Serializable

// PROTOCOL 16 scenes: defined on agents, listed by `GET /api/scenes`, run by `POST /api/scenes/{id}/run`.

@Serializable
data class SceneStep(val deviceId: String = "", val action: String = "", val delaySec: Int = 0)

@Serializable
data class Scene(val id: String, val name: String = "", val icon: String? = null, val steps: List<SceneStep> = emptyList(), val updatedAt: String? = null) {
    /** Any step is destructive → the client confirms the scene as a whole. */
    val destructive: Boolean get() = steps.any { Actions.isDestructive(it.action) }
    val label: String get() = name.ifBlank { id }
}

@Serializable
data class ScenesResponse(val scenes: List<Scene> = emptyList())

@Serializable
data class SceneStepResult(val deviceId: String = "", val ok: Boolean = false, val message: String? = null, val action: String? = null)

@Serializable
data class SceneRunResult(val ok: Boolean = false, val results: List<SceneStepResult> = emptyList(), val message: String? = null, val name: String? = null)

object Scenes {
    /** Pseudo action id for a scene button (widget auth intents): "scene:<id>". */
    const val ACTION_PREFIX = "scene:"

    fun isSceneAction(id: String) = id.startsWith(ACTION_PREFIX)
    fun action(sceneId: String) = ACTION_PREFIX + sceneId
    fun idOf(action: String) = action.removePrefix(ACTION_PREFIX)

    /** :shared drawable for the agent's icon name (moon, sun, power, lock, play, …); unknown → ic_play. */
    fun iconRes(icon: String?): Int = when (icon?.lowercase()) {
        "moon", "sleep", "night", "bed" -> R.drawable.ic_night // not the Sleep action's own moon: the two often stand side by side
        "sun", "wake", "morning" -> R.drawable.ic_wake
        "power", "shutdown", "off" -> R.drawable.ic_power
        "restart" -> R.drawable.ic_restart
        "lock" -> R.drawable.ic_lock
        "screen", "screen_off", "tv", "monitor" -> R.drawable.ic_screen_off
        "mute", "quiet" -> R.drawable.ic_mute
        "music", "media", "volume" -> R.drawable.ic_volume_up
        "game", "gamepad", "controller" -> R.drawable.ic_gamepad
        "film", "movie" -> R.drawable.ic_film
        "briefcase", "work" -> R.drawable.ic_briefcase
        "home" -> R.drawable.ic_home
        "coffee" -> R.drawable.ic_coffee
        "pc", "desk" -> R.drawable.ic_pc
        "terminal", "script" -> R.drawable.ic_terminal
        else -> R.drawable.ic_play
    }

    /** "Goodnight: done" / "Goodnight: 2 of 3 failed · Desk PC offline". */
    fun summary(scene: String, r: SceneRunResult, names: (String) -> String): String {
        val failed = r.results.filter { !it.ok }
        return when {
            r.results.isEmpty() -> r.message?.takeIf { it.isNotBlank() }?.let { "$scene: $it" } ?: "$scene: ${if (r.ok) "done" else "failed"}"
            failed.isEmpty() -> "$scene: done"
            else -> {
                val first = failed.first()
                val why = first.message?.takeIf { it.isNotBlank() } ?: "failed"
                "$scene: ${failed.size} of ${r.results.size} failed · ${names(first.deviceId)} $why"
            }
        }
    }

    /** First scene per id: lists are keyed by scene id (a PC sending one id twice must not crash a list). */
    fun unique(scenes: List<Scene>): List<Scene> = scenes.distinctBy { it.id }
}
