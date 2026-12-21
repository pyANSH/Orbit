// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.tel

import android.Manifest.permission.CALL_PHONE
import android.Manifest.permission.READ_PHONE_STATE
import android.annotation.SuppressLint
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.telecom.TelecomManager
import android.telephony.PhoneStateListener
import android.telephony.TelephonyCallback
import android.telephony.TelephonyManager
import androidx.annotation.RequiresApi
import androidx.core.content.ContextCompat
import dev.orbit.app.data.LiveEvents
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notify.Notifier
import dev.orbit.app.sync.granted
import dev.orbit.shared.ApiResult
import dev.orbit.shared.CallActionBody
import dev.orbit.shared.CallBody
import dev.orbit.shared.Msg
import dev.orbit.shared.Msgs
import dev.orbit.shared.Parked
import dev.orbit.shared.PcGrants
import dev.orbit.shared.Times
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch

/**
 * This phone's call state → `call` Msgs to every device (PROTOCOL 14). Lives in OrbitService; start/stop on the main
 * thread. State comes from TelephonyCallback (API 31+) or PhoneStateListener; the number from PhoneStateListener,
 * the PHONE_STATE broadcast (both need READ_CALL_LOG) or the number Orbit dialled itself.
 */
class CallWatcher(private val context: Context, private val scope: CoroutineScope) {
    private data class Snap(val state: String, val callId: String = "", val incoming: Boolean = false, val number: String? = null)

    private val snap = MutableStateFlow(Snap(Msgs.CALL_IDLE))
    private var listener: Any? = null
    private var numbers: BroadcastReceiver? = null
    private var job: Job? = null

    val running: Boolean get() = listener != null

    @SuppressLint("MissingPermission") // READ_PHONE_STATE checked; SecurityException caught
    fun start() {
        if (listener != null || !Tel.hasFeature(context) || !granted(context, READ_PHONE_STATE)) return
        val tm = context.getSystemService(TelephonyManager::class.java) ?: return
        listener = runCatching {
            if (Build.VERSION.SDK_INT >= 31) Callback().also { tm.registerTelephonyCallback(context.mainExecutor, it) }
            else legacyListener().also { @Suppress("DEPRECATION") tm.listen(it, PhoneStateListener.LISTEN_CALL_STATE) }
        }.getOrNull() ?: return
        val r = object : BroadcastReceiver() {
            override fun onReceive(c: Context, i: Intent) {
                @Suppress("DEPRECATION") val n = i.getStringExtra(TelephonyManager.EXTRA_INCOMING_NUMBER)
                if (!n.isNullOrBlank()) snap.value.let { s -> if (s.state != Msgs.CALL_IDLE && s.number == null) snap.value = s.copy(number = n) }
            }
        }
        ContextCompat.registerReceiver(context, r, IntentFilter(TelephonyManager.ACTION_PHONE_STATE_CHANGED), ContextCompat.RECEIVER_NOT_EXPORTED)
        numbers = r
        // v3: every change goes out at once (no settle delay): the number, when it arrives a moment later in its own
        // broadcast, is sent as an update of the same call. StateFlow conflates, so a slow send never queues stale states.
        job = scope.launch {
            var sent = snap.value
            snap.collect { s ->
                if (s != sent && !(s.state == Msgs.CALL_IDLE && sent.state == Msgs.CALL_IDLE)) { sent = s; emit(s) }
            }
        }
    }

    fun stop() {
        val tm = context.getSystemService(TelephonyManager::class.java)
        when (val l = listener) {
            null -> return
            is PhoneStateListener -> @Suppress("DEPRECATION") runCatching { tm?.listen(l, PhoneStateListener.LISTEN_NONE) }
            else -> if (Build.VERSION.SDK_INT >= 31) runCatching { tm?.unregisterTelephonyCallback(l as TelephonyCallback) }
        }
        numbers?.let { runCatching { context.unregisterReceiver(it) } }
        listener = null; numbers = null
        job?.cancel(); job = null
        LiveEvents.ownCall.value = null
    }

    private fun onState(state: Int, number: String?) {
        val cur = snap.value
        val n = number?.takeIf { it.isNotBlank() }
        snap.value = when (state) {
            TelephonyManager.CALL_STATE_RINGING ->
                if (cur.state == Msgs.CALL_IDLE) Snap(Msgs.CALL_RINGING, Msgs.newId(), true, n)
                else cur.copy(state = Msgs.CALL_RINGING, number = cur.number ?: n)
            TelephonyManager.CALL_STATE_OFFHOOK ->
                if (cur.state == Msgs.CALL_IDLE) Snap(Msgs.CALL_OFFHOOK, Msgs.newId(), false, n ?: dialled.takeIf { System.currentTimeMillis() - dialledAt < 60_000 })
                else cur.copy(state = Msgs.CALL_OFFHOOK, number = cur.number ?: n)
            else -> if (cur.state == Msgs.CALL_IDLE) return else cur.copy(state = Msgs.CALL_IDLE)
        }
    }

    private suspend fun emit(s: Snap) {
        val name = Tel.contactName(context, s.number)
        LiveEvents.ownCall.value = if (s.state == Msgs.CALL_IDLE) null
        else LiveEvents.OwnCall(s.state, name ?: s.number, s.incoming)
        // `starred` lets a starred caller through a PC's Do Not Disturb (omitted when not starred).
        val body = CallBody(s.callId, s.state, s.number, name, s.incoming, Times.now(), Tel.isStarred(context, s.number).takeIf { it })
        val repo = OrbitRepository.get(context)
        repo.reportOwnCall(body)
        val settings = repo.settings.snapshot()
        if (!settings.shareTelephony || settings.agents.isEmpty()) return
        // PROTOCOL 19.6: every device while there is no read list yet; else the PCs allowed to read the call log and
        // the other phones (which showed this phone's calls before), one Msg each.
        val phones = repo.state.value.let { st ->
            st.devices.filter { !it.agent && it.source == "report" && it.parentId == null && it.id != st.selfId }.map { it.id }
        }
        // A lost state leaves the PCs showing a call that ended (offhook never goes stale there), so a failed send
        // is retried with backoff until it goes through or a newer state replaces it.
        coroutineScope {
            for (to in PcGrants.pushTargets(settings.telReadPcs, phones)) launch {
                val m = Messenger.create(context, Msgs.CALL, to, body)
                for (wait in SEND_RETRIES) {
                    if (runCatching { Messenger.send(context, m) }.getOrNull() is ApiResult.Ok) break
                    if (wait == 0L || snap.value != s) break
                    delay(wait)
                    if (snap.value != s) break
                }
            }
        }
        // Parked in v3 (recents list): no call-log push after each call; contacts for dialing are still answered.
        if (Parked.RECENTS_PUSH && s.state == Msgs.CALL_IDLE) PhoneContacts.afterCall(context, scope)
    }

    @RequiresApi(31)
    private inner class Callback : TelephonyCallback(), TelephonyCallback.CallStateListener {
        override fun onCallStateChanged(state: Int) = onState(state, null)
    }

    @Suppress("DEPRECATION")
    private fun legacyListener() = object : PhoneStateListener() {
        override fun onCallStateChanged(state: Int, phoneNumber: String?) = onState(state, phoneNumber)
    }

    companion object {
        /** Waits between send attempts of one call state (ms); 0 = give up. About a minute in all. */
        private val SEND_RETRIES = longArrayOf(2_000, 4_000, 8_000, 15_000, 30_000, 0)

        /** Number of the last `call_action dial` (outgoing calls carry no number in the call state). */
        @Volatile internal var dialled: String? = null
        @Volatile internal var dialledAt = 0L
    }
}

/**
 * `call_action` on this phone: answer / decline / hang up / dial through TelecomManager; failures → `alert`. Calls are
 * always answered on this phone (V3-API 4).
 */
object CallActions {
    suspend fun run(context: Context, from: String, b: CallActionBody) {
        val err = runLocal(context, b)
        if (err != null) Tel.alert(context, from, "Call: ${b.action} failed", err)
    }

    /** Runs [b] on this phone; null = done, else the reason it failed. */
    @SuppressLint("MissingPermission") // each branch checks its permission; SecurityException caught
    @Suppress("DEPRECATION") // acceptRingingCall / endCall: still the only way for a non-dialer app
    fun runLocal(context: Context, b: CallActionBody): String? {
        val tm = context.getSystemService(TelecomManager::class.java)
        return try {
            when {
                tm == null || !Tel.hasFeature(context) -> "This phone can't make calls"
                b.action == Msgs.CALL_ANSWER ->
                    if (!granted(context, Tel.ANSWER)) "Orbithread may not answer calls on this phone" else { tm.acceptRingingCall(); null }
                b.action == Msgs.CALL_DECLINE || b.action == Msgs.CALL_HANGUP -> when {
                    Build.VERSION.SDK_INT < 28 -> "Ending calls needs Android 9 or newer"
                    !granted(context, Tel.ANSWER) -> "Orbithread may not end calls on this phone"
                    !tm.endCall() -> "No call to end"
                    else -> null
                }
                b.action == Msgs.CALL_DIAL -> {
                    val number = dev.orbit.shared.PhoneNumbers.sanitize(b.number).orEmpty()
                    when {
                        number.isEmpty() -> "Only digits and a leading + are allowed in the number"
                        !granted(context, CALL_PHONE) -> "Orbithread may not place calls on this phone"
                        else -> {
                            CallWatcher.dialled = number; CallWatcher.dialledAt = System.currentTimeMillis()
                            tm.placeCall(Uri.fromParts("tel", number, null), Bundle()); null
                        }
                    }
                }
                else -> "Unknown call action ${b.action}"
            }
        } catch (e: SecurityException) {
            "Permission denied on this phone"
        } catch (e: Exception) {
            e.message ?: "Call action failed"
        }
    }
}

/**
 * `call` Msgs from the user's other phones (PROTOCOL 14) and their buttons. The call itself goes into
 * [OrbitRepository.calls]; [CallSurface] turns that list into one CallStyle notification per phone.
 */
object RemoteCalls {
    fun tag(phoneId: String) = "call:$phoneId"

    fun show(context: Context, m: Msg, b: CallBody) {
        OrbitRepository.get(context).reportCallMsg(m.from, m.fromName.ifBlank { "Your other phone" }, b)
    }

    /** Notification / UI button → `call_action` to that phone through the home agent. */
    suspend fun act(context: Context, to: String, name: String, callId: String?, action: String): dev.orbit.app.data.ActionOutcome {
        val repo = OrbitRepository.get(context)
        repo.noteCallAction(to, action)
        val r = Messenger.send(context, Msgs.CALL_ACTION, to, CallActionBody(callId?.ifBlank { null }, action), "Sent to $name")
        if (!r.ok) {
            val n = Notifier.builder(context, Notifier.CH_ALERTS)
                .setContentTitle("Couldn't reach $name")
                .setContentText(r.message)
                .setAutoCancel(true)
                .build()
            Notifier.post(context, "callfail:$to", Notifier.ID_ITEM, n)
        }
        return r
    }
}
