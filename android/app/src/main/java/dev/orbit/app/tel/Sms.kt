// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.tel

import android.Manifest.permission.READ_SMS
import android.Manifest.permission.SEND_SMS
import android.annotation.SuppressLint
import android.app.Activity
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.Build
import android.provider.Telephony
import android.telephony.SmsManager
import dev.orbit.app.data.OrbitSettings
import dev.orbit.app.msg.Messenger
import dev.orbit.app.sync.granted
import dev.orbit.shared.Msgs
import dev.orbit.shared.Otp
import dev.orbit.shared.SmsBody
import dev.orbit.shared.SmsMessage
import dev.orbit.shared.SmsSendBody
import dev.orbit.shared.SmsSyncBody
import dev.orbit.shared.SmsThread
import dev.orbit.shared.Times
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * SMS side of PROTOCOL 14: `sms` on every received/sent message, `sms_sync` from the system SMS provider,
 * `sms_send` through SmsManager. Android itself writes messages sent by a non-default SMS app into the provider.
 */
object Sms {
    private const val MAX_ROWS = 6000
    internal val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    suspend fun enabled(context: Context) = OrbitSettings.get(context).snapshot().shareTelephony

    /** Newest [Msgs.SMS_THREADS] threads × last [Msgs.SMS_PER_THREAD] messages, newest first ([redact] one-time codes). */
    fun sync(context: Context, redact: Boolean = true): SmsSyncBody {
        if (!granted(context, READ_SMS)) return SmsSyncBody()
        val threads = LinkedHashMap<Long, Pair<String, MutableList<SmsMessage>>>()
        val proj = arrayOf(Telephony.Sms.THREAD_ID, Telephony.Sms.ADDRESS, Telephony.Sms.BODY, Telephony.Sms.DATE, Telephony.Sms.TYPE)
        runCatching {
            context.contentResolver.query(Telephony.Sms.CONTENT_URI, proj, null, null, "${Telephony.Sms.DATE} DESC")?.use { c ->
                var rows = 0
                while (c.moveToNext() && rows++ < MAX_ROWS) {
                    val type = c.getInt(4)
                    if (type == Telephony.Sms.MESSAGE_TYPE_DRAFT) continue
                    val tid = c.getLong(0)
                    val t = threads[tid] ?: if (threads.size < Msgs.SMS_THREADS) (c.getString(1).orEmpty() to mutableListOf<SmsMessage>()).also { threads[tid] = it } else null
                    if (t == null || t.second.size >= Msgs.SMS_PER_THREAD) {
                        if (threads.size >= Msgs.SMS_THREADS && threads.values.all { it.second.size >= Msgs.SMS_PER_THREAD }) break
                        continue
                    }
                    val text = c.getString(2).orEmpty()
                    t.second += SmsMessage(if (redact) Otp.redact(text) else text, Times.formatMillis(c.getLong(3)), type == Telephony.Sms.MESSAGE_TYPE_INBOX)
                }
            }
        }
        val names = HashMap<String, String?>()
        return SmsSyncBody(threads.map { (tid, t) ->
            SmsThread(tid.toString(), t.first, names.getOrPut(t.first) { Tel.contactName(context, t.first) }, t.second)
        })
    }

    /**
     * `sms` to every device, or once a read list is stored only to the PCs on it (PROTOCOL 19.6); one-time codes
     * redacted unless "Forward one-time codes" is on.
     */
    suspend fun emit(context: Context, address: String, body: String, timeMs: Long, inbound: Boolean) {
        val s = OrbitSettings.get(context).snapshot()
        if (!s.shareTelephony || s.agents.isEmpty()) return
        val text = if (s.forwardOtp) body else Otp.redact(body)
        val b = SmsBody(threadId(context, address), address, Tel.contactName(context, address), text, Times.formatMillis(timeMs), inbound)
        for (to in dev.orbit.shared.PcGrants.pushTargets(s.telReadPcs)) runCatching { Messenger.send(context, Messenger.create(context, Msgs.SMS, to, b)) }
    }

    /** Sends [b] for [requester]; the outcome arrives in [SmsSentReceiver]. Returns an error text or null. */
    @SuppressLint("MissingPermission") // SEND_SMS checked below; SecurityException caught
    fun send(context: Context, requester: String, b: SmsSendBody): String? {
        if (!Tel.hasFeature(context)) return "This phone can't send SMS"
        if (!granted(context, SEND_SMS)) return "Orbithread has no SMS permission on this phone"
        if (dev.orbit.shared.PhoneNumbers.sanitize(b.address) != b.address || b.body.isEmpty()) return "Bad number or empty message"
        val sm = (if (Build.VERSION.SDK_INT >= 31) context.getSystemService(SmsManager::class.java) else null)
            ?: @Suppress("DEPRECATION") SmsManager.getDefault()
        return try {
            val parts = sm.divideMessage(b.body)
            val id = b.requestId.ifBlank { Msgs.newId() }
            val intents = ArrayList(parts.indices.map { i ->
                val intent = Intent(context, SmsSentReceiver::class.java).setAction(SmsSentReceiver.ACTION)
                    .putExtra(SmsSentReceiver.EXTRA_ID, id).putExtra(SmsSentReceiver.EXTRA_TO, requester)
                    .putExtra(SmsSentReceiver.EXTRA_ADDRESS, b.address).putExtra(SmsSentReceiver.EXTRA_BODY, b.body)
                    .putExtra(SmsSentReceiver.EXTRA_PARTS, parts.size)
                PendingIntent.getBroadcast(context, "$id|$i".hashCode(), intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_ONE_SHOT)
            })
            if (parts.size == 1) sm.sendTextMessage(b.address, null, b.body, intents[0], null)
            else sm.sendMultipartTextMessage(b.address, null, parts, intents, null)
            null
        } catch (e: SecurityException) {
            "SMS permission denied"
        } catch (e: Exception) {
            e.message ?: "SMS failed"
        }
    }

    /** Thread id the provider uses for [address] ("" when it can't be read). */
    private fun threadId(context: Context, address: String): String =
        if (!granted(context, READ_SMS)) "" else runCatching { Telephony.Threads.getOrCreateThreadId(context, address).toString() }.getOrDefault("")
}

/** SMS_RECEIVED (any app with RECEIVE_SMS gets it, not only the default SMS app) → `sms` inbound. */
class SmsReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Telephony.Sms.Intents.SMS_RECEIVED_ACTION || dev.orbit.shared.OrbitOff.off) return
        val parts = runCatching { Telephony.Sms.Intents.getMessagesFromIntent(intent) }.getOrNull().orEmpty().filterNotNull()
        if (parts.isEmpty()) return
        // One broadcast can carry the parts of one long message (or several messages): join per sender.
        val msgs = parts.groupBy { it.originatingAddress.orEmpty() }.filterKeys { it.isNotBlank() }
            .map { (addr, p) -> Triple(addr, p.joinToString("") { it.messageBody.orEmpty() }, p.first().timestampMillis) }
        val app = context.applicationContext
        val pending = goAsync()
        Sms.scope.launch {
            try { msgs.forEach { (addr, body, time) -> Sms.emit(app, addr, body, time, inbound = true) } } finally { pending.finish() }
        }
    }
}

/** Per-part sent results of [Sms.send]: all parts OK → `sms` outbound; first failure → `alert` to the requester. */
class SmsSentReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != ACTION) return
        val id = intent.getStringExtra(EXTRA_ID) ?: return
        val to = intent.getStringExtra(EXTRA_TO).orEmpty()
        val address = intent.getStringExtra(EXTRA_ADDRESS).orEmpty()
        val body = intent.getStringExtra(EXTRA_BODY).orEmpty()
        val ok = resultCode == Activity.RESULT_OK
        val done = synchronized(remaining) {
            val left = remaining[id] ?: intent.getIntExtra(EXTRA_PARTS, 1)
            when {
                left <= 0 -> null                                  // already reported (failure)
                !ok -> { remaining[id] = 0; false }
                left == 1 -> { remaining.remove(id); true }
                else -> { remaining[id] = left - 1; null }
            }
        } ?: return
        val app = context.applicationContext
        val pending = goAsync()
        Sms.scope.launch {
            try {
                if (done) Sms.emit(app, address, body, System.currentTimeMillis(), inbound = false)
                else if (to.isNotEmpty()) Tel.alert(app, to, "SMS not sent", "To $address: ${errorText(resultCode)}")
            } finally { pending.finish() }
        }
    }

    private fun errorText(code: Int) = when (code) {
        SmsManager.RESULT_ERROR_NO_SERVICE -> "no mobile service"
        SmsManager.RESULT_ERROR_RADIO_OFF -> "mobile radio is off"
        SmsManager.RESULT_ERROR_NULL_PDU, SmsManager.RESULT_ERROR_GENERIC_FAILURE -> "the carrier rejected it"
        else -> "error $code"
    }

    companion object {
        const val ACTION = "dev.orbit.SMS_SENT"
        const val EXTRA_ID = "id"
        const val EXTRA_TO = "to"
        const val EXTRA_ADDRESS = "address"
        const val EXTRA_BODY = "body"
        const val EXTRA_PARTS = "parts"
        private val remaining = HashMap<String, Int>()
    }
}
