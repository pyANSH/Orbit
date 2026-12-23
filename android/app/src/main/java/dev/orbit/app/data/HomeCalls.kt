// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.data

import dev.orbit.app.BuildConfig
import dev.orbit.shared.ApiResult
import dev.orbit.shared.HomeCommand
import dev.orbit.shared.HomeDevice
import dev.orbit.shared.HomeDeviceState
import dev.orbit.shared.HomeSceneResult
import dev.orbit.shared.HomeView
import dev.orbit.shared.OrbitApi

/**
 * Home (PROTOCOL 54) of the paired PC [pcId] without a screen: its state, a device's switch and a scene, each through
 * that PC on the transport that answers now. The Home screen and the deck (deck/DeckHost) both ask here. A call is
 * null when the PC isn't paired, or Orbit is off.
 */
internal class HomeCalls(private val repo: OrbitRepository, val pcId: String) {
    suspend fun api(timeout: Int = 8000): OrbitApi? = repo.agentClient(pcId, timeout)

    suspend fun state(): ApiResult<HomeView>? {
        if (BuildConfig.DEBUG) repo.demo?.home(pcId)?.let { return ApiResult.Ok(it, 0) }
        return api()?.homeState()
    }

    suspend fun control(deviceId: String, cmd: HomeCommand): ApiResult<HomeDeviceState>? {
        if (BuildConfig.DEBUG) repo.demo?.homeControl(pcId, deviceId, cmd)?.let { return ApiResult.Ok(it, 0) }
        return api(15_000)?.homeControl(deviceId, cmd)
    }

    suspend fun scene(id: String): ApiResult<HomeSceneResult>? {
        if (BuildConfig.DEBUG && repo.demo?.home(pcId) != null) return ApiResult.Ok(HomeSceneResult(ok = true, done = 1, total = 1), 0)
        return api(30_000)?.homeScene(id)
    }

    companion object {
        /** [d] as it will be once [cmd] is done: shown at once, the PC's answer puts the real state back. */
        fun optimistic(d: HomeDevice, cmd: HomeCommand): HomeDevice {
            val s = d.state ?: return d
            return d.copy(state = s.copy(on = cmd.on ?: s.on, brightness = cmd.brightness ?: s.brightness, temp = cmd.temp ?: s.temp,
                position = cmd.position ?: s.position, locked = cmd.locked ?: s.locked, target = cmd.target ?: s.target))
        }

        /** Why a Home request failed, in words ([pcName]: how the PC names itself, when known). */
        fun explain(r: ApiResult.Err, pcName: String?): String = when {
            r.code == 0 -> "${pcName?.ifEmpty { null } ?: "The PC"} isn't reachable right now"
            r.code == 404 -> "This PC's Orbithread has no Home yet: update it"
            r.code == 409 -> "Home is starting on the PC"
            else -> r.message.ifBlank { "The PC refused (${r.code})" }
        }

        /** What a scene run that didn't fully work says; null when it did. */
        fun sceneProblem(r: ApiResult<HomeSceneResult>): String? = when (r) {
            is ApiResult.Ok -> if (r.value.ok) null else r.value.message ?: "${r.value.done} of ${r.value.total} done"
            is ApiResult.Err -> r.message
        }
    }
}
