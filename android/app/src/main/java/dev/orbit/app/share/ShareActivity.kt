// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.share

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.OpenableColumns
import androidx.activity.compose.setContent
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.fragment.app.FragmentActivity
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import dev.orbit.app.R
import dev.orbit.app.data.ActionOutcome
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.data.OrbitState
import dev.orbit.app.msg.Messenger
import dev.orbit.app.notes.NotesVault
import dev.orbit.app.ui.ImportCard
import dev.orbit.shared.Vault
import dev.orbit.shared.VaultImport
import androidx.compose.foundation.background
import androidx.compose.runtime.LaunchedEffect
import dev.orbit.app.ui.ConfirmDialog
import dev.orbit.app.ui.Glyph
import dev.orbit.app.ui.KindTile
import dev.orbit.app.ui.LockGate
import dev.orbit.app.ui.LogoTile
import dev.orbit.app.ui.OrbitSheet
import dev.orbit.app.ui.OrbitTheme
import dev.orbit.app.ui.Orbit
import dev.orbit.app.ui.SectionLabel
import dev.orbit.app.ui.StatusDot
import dev.orbit.app.ui.Toast
import dev.orbit.shared.Device
import dev.orbit.shared.Format
import dev.orbit.shared.Msgs
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/**
 * Android share sheet → "Orbit" (PROTOCOL 12): text, links and files to one device or "All". Files are uploaded to
 * the target agent (or the home agent) and announced with a `share` Msg. The sheet stays open while uploading:
 * read access to shared content ends with this activity. Behind "Lock Orbit"; only content the sender granted us
 * is read (no file:// and nothing from Orbit's own providers). A single image can also go to every device's clipboard
 * ("Copy to clipboards", PROTOCOL 41).
 */
class ShareActivity : FragmentActivity() {
    private val repo by lazy { OrbitRepository.get(this) }
    private sealed interface Payload {
        data class Text(val text: String) : Payload
        /** [image]: the one shared file is an image (it can go to the clipboards too). */
        data class Files(val files: List<Messenger.OutFile>, val image: Uri? = null) : Payload
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (dev.orbit.shared.OrbitOff.off) { // Turn Orbit off: the share target says so and sends nothing
            android.widget.Toast.makeText(this, "${dev.orbit.shared.OrbitOff.MESSAGE}. Turn it on in Orbithread to send.", android.widget.Toast.LENGTH_LONG).show()
            finish()
            return
        }
        if (!dev.orbit.shared.Features.isOn(dev.orbit.shared.Features.FILES)) { // Features: Files and sending off
            android.widget.Toast.makeText(this, "Files and sending is turned off in Features.", android.widget.Toast.LENGTH_LONG).show()
            finish()
            return
        }
        val payload = parse(intent)
        if (payload == null) {
            android.widget.Toast.makeText(this, "Nothing Orbithread can send", android.widget.Toast.LENGTH_SHORT).show()
            finish()
            return
        }
        lifecycleScope.launch { repo.refresh() }
        setContent {
            OrbitTheme {
                LockGate {
                    val state by repo.state.collectAsStateWithLifecycle()
                    ShareSheet(state, payload)
                }
            }
        }
    }

    @Composable
    private fun ShareSheet(state: OrbitState, payload: Payload) {
        val c = Orbit.colors
        val scope = rememberCoroutineScope()
        var busy by remember { mutableStateOf<String?>(null) }
        var progress by remember { mutableStateOf<Float?>(null) }
        var toast by remember { mutableStateOf<Toast?>(null) }
        var slow by remember { mutableStateOf<Triple<String, String, String>?>(null) }
        val settings by remember { repo.settings.data }.collectAsStateWithLifecycle(null)
        val last = settings?.lastShareTarget
        // Orbit Notes (docs/NOTES.md): shared text goes to today's Inbox note (also offline), files into Files/.
        val vault = remember { NotesVault.get(this) }
        val importing by vault.importing.collectAsStateWithLifecycle()
        var toNotes by remember { mutableStateOf(false) }
        val notesOn = settings?.agents?.isNotEmpty() == true
        val zip = (payload as? Payload.Files)?.files?.singleOrNull()?.takeIf { VaultImport.isZip(it.name) }
        fun saveToNotes(unpack: Boolean = false) {
            if (busy != null || toNotes) return
            when (payload) {
                is Payload.Text -> {
                    toNotes = true
                    scope.launch {
                        val path = vault.capture(payload.text)
                        vault.requestSync()
                        android.widget.Toast.makeText(this@ShareActivity, "Added to ${path.removeSuffix(".md")} in Orbithread Notes", android.widget.Toast.LENGTH_SHORT).show()
                        finish()
                    }
                }
                is Payload.Files -> {
                    toNotes = true
                    vault.clearImport()
                    val items = payload.files.map { NotesVault.ImportItem(it.name, it.size, it.open) }
                    if (unpack && zip != null) vault.importZip(items.first()) else vault.importFiles(items, Vault.FILES)
                }
            }
        }
        // Uploads read the shared content, which only this activity may: it stays until they are through.
        LaunchedEffect(importing?.finished) {
            val p = importing
            if (toNotes && p != null && p.finished && p.ok) {
                android.widget.Toast.makeText(this@ShareActivity, p.result, android.widget.Toast.LENGTH_LONG).show()
                vault.clearImport()
                finish()
            }
        }
        // PROTOCOL 41: a single image → every device's clipboard, as if copied there.
        fun copyToClipboards(uri: Uri) {
            if (busy != null) return
            busy = COPY
            scope.launch {
                val r = ClipImageSync.send(this@ShareActivity, uri, Msgs.ALL, "Copied to your devices' clipboards")
                busy = null
                if (r.ok) {
                    android.widget.Toast.makeText(this@ShareActivity, r.message, android.widget.Toast.LENGTH_SHORT).show()
                    finish()
                } else {
                    toast = Toast(r.message, false, System.nanoTime())
                    delay(4000)
                    toast = null
                }
            }
        }
        // Smart default (v2 UX): the last target comes first, marked "Last used".
        val targets = targets(state).sortedBy { it.id != last }

        fun send(to: String, name: String, confirmed: Boolean = false) {
            if (busy != null) return
            busy = to
            scope.launch {
                // PROTOCOL 20.2: ask before a big upload over Bluetooth.
                val bytes = (payload as? Payload.Files)?.files?.sumOf { it.size.coerceAtLeast(0) } ?: 0L
                if (!confirmed && Messenger.slowOverBluetooth(this@ShareActivity, to, bytes)) {
                    busy = null
                    slow = Triple(to, name, Messenger.slowText(bytes))
                    return@launch
                }
                repo.settings.setLastShareTarget(to)
                val r: ActionOutcome = when (payload) {
                    is Payload.Text -> Messenger.shareText(this@ShareActivity, to, name, payload.text)
                    is Payload.Files -> Messenger.shareFiles(this@ShareActivity, to, name, payload.files) { sent, total ->
                        progress = if (total > 0) (sent.toFloat() / total).coerceIn(0f, 1f) else null
                    }
                }
                busy = null
                progress = null
                if (r.ok) {
                    android.widget.Toast.makeText(this@ShareActivity, r.message, android.widget.Toast.LENGTH_SHORT).show()
                    finish()
                } else {
                    toast = Toast(r.message, false, System.nanoTime())
                    delay(4000)
                    toast = null
                }
            }
        }

        slow?.let { (to, name, text) ->
            ConfirmDialog("Send over Bluetooth?", "Send", onConfirm = { slow = null; send(to, name, confirmed = true) },
                onDismiss = { slow = null }, text = text, danger = false)
        }
        OrbitSheet(onDismiss = { if (toNotes) vault.cancelImport(); finish() }, toast = toast) {
            Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 16.dp)) {
                Text("Send to", style = MaterialTheme.typography.headlineSmall, color = c.text)
                Spacer(Modifier.height(4.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Glyph(if (payload is Payload.Files) R.drawable.ic_file else R.drawable.ic_link, c.muted, 16.dp)
                    Spacer(Modifier.width(8.dp))
                    Text(summary(payload), style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                if (busy != null && payload is Payload.Files) {
                    Spacer(Modifier.height(12.dp))
                    val p = progress
                    if (p != null) LinearProgressIndicator({ p }, Modifier.fillMaxWidth(), color = c.text, trackColor = c.line, strokeCap = StrokeCap.Butt, gapSize = 0.dp, drawStopIndicator = {})
                    else LinearProgressIndicator(Modifier.fillMaxWidth(), color = c.text, trackColor = c.line, strokeCap = StrokeCap.Butt, gapSize = 0.dp)
                }
                Spacer(Modifier.height(8.dp))
                val p = importing
                if (toNotes && p != null) {
                    ImportCard(p, onCancel = vault::cancelImport, onDismiss = { vault.clearImport(); finish() })
                    Spacer(Modifier.height(8.dp))
                } else if (notesOn) {
                    NotesTarget(
                        "Save to Orbithread Notes",
                        if (payload is Payload.Text) "Added to today's Inbox note · works offline" else "Into Files, on all your PCs",
                        toNotes, busy == null && !toNotes,
                    ) { saveToNotes() }
                    if (zip != null) NotesTarget("Import into Orbithread Notes", "Unpack this .zip as notes (Notion, Obsidian)", false, busy == null && !toNotes, R.drawable.ic_archive) { saveToNotes(unpack = true) }
                }
                if (toNotes) {
                    // one thing at a time: the device list is back when the upload is done or dismissed
                } else if (targets.isEmpty()) {
                    Text("No phones or PCs yet. Pair a PC first.", style = MaterialTheme.typography.bodySmall, color = c.faint,
                        modifier = Modifier.padding(vertical = 16.dp))
                } else {
                    (payload as? Payload.Files)?.image?.let { uri ->
                        NotesTarget("Copy to clipboards", "On your PCs and phones, ready to paste", busy == COPY, busy == null, R.drawable.ic_clipboard) {
                            copyToClipboards(uri)
                        }
                    }
                    TargetRow("All devices", if (last == Msgs.ALL) "Last used · every phone and PC" else "Every phone and PC", true, busy == Msgs.ALL, busy == null) {
                        send(Msgs.ALL, "all devices")
                    }
                    SectionLabel("Devices")
                    targets.forEach { d ->
                        val meta = Format.metaLine(d)
                        TargetRow(d.name, if (d.id == last) "Last used · $meta" else meta, d.online, busy == d.id, busy == null, d) { send(d.id, d.name) }
                    }
                }
                Spacer(Modifier.height(40.dp))
            }
        }
    }

    @Composable
    private fun TargetRow(
        title: String, meta: String, online: Boolean, busy: Boolean, enabled: Boolean, d: Device? = null, onClick: () -> Unit,
    ) {
        val c = Orbit.colors
        Row(
            Modifier.fillMaxWidth().heightIn(min = 56.dp).clip(MaterialTheme.shapes.small)
                .clickable(enabled = enabled, onClick = onClick).padding(vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (d != null) KindTile(d.kind, d.online, 36) else LogoTile(36.dp)
            Column(Modifier.weight(1f)) {
                Text(title, style = MaterialTheme.typography.titleSmall, color = if (online) c.text else c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(meta, style = MaterialTheme.typography.bodySmall, color = c.faint, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (busy) CircularProgressIndicator(Modifier.size(16.dp), color = c.muted, strokeWidth = 1.5.dp)
            else if (d != null) StatusDot(d.online)
        }
    }

    @Composable
    private fun NotesTarget(title: String, meta: String, busy: Boolean, enabled: Boolean, icon: Int = R.drawable.ic_notes, onClick: () -> Unit) {
        val c = Orbit.colors
        Row(
            Modifier.fillMaxWidth().heightIn(min = 56.dp).clip(MaterialTheme.shapes.small)
                .clickable(enabled = enabled, onClick = onClick).padding(vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            androidx.compose.foundation.layout.Box(
                Modifier.size(36.dp).clip(dev.orbit.app.ui.ButtonShape).background(c.raised), contentAlignment = Alignment.Center,
            ) { Glyph(icon, c.text, 19.dp) }
            Column(Modifier.weight(1f)) {
                Text(title, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(meta, style = MaterialTheme.typography.bodySmall, color = c.faint, maxLines = 2, overflow = TextOverflow.Ellipsis)
            }
            if (busy) CircularProgressIndicator(Modifier.size(16.dp), color = c.muted, strokeWidth = 1.5.dp)
        }
    }

    private fun targets(st: OrbitState): List<Device> = shareTargets(st)

    private fun summary(p: Payload): String = when (p) {
        is Payload.Text -> p.text.trim().replace(Regex("\\s+"), " ")
        is Payload.Files -> p.files.singleOrNull()?.let { f -> listOfNotNull(f.name, f.size.takeIf { it >= 0 }?.let(Format::bytes)).joinToString(" · ") }
            ?: "${p.files.size} files · ${Format.bytes(p.files.sumOf { it.size.coerceAtLeast(0) })}"
    }

    private fun parse(i: Intent?): Payload? {
        if (i == null) return null
        val uris: List<Uri> = when (i.action) {
            Intent.ACTION_SEND -> listOfNotNull(streamExtra(i))
            Intent.ACTION_SEND_MULTIPLE -> streamListExtra(i)
            else -> emptyList()
        }
        if (uris.isNotEmpty()) {
            val ok = uris.filter { allowed(i, it) }
            val image = ok.singleOrNull()?.takeIf { u ->
                (runCatching { contentResolver.getType(u) }.getOrNull() ?: i.type)?.startsWith("image/") == true
            }
            return if (ok.isEmpty()) null else Payload.Files(ok.map { outFile(this, it) }, image)
        }
        val text = i.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()?.takeIf { it.isNotBlank() } ?: return null
        return Payload.Text(text)
    }

    /**
     * Only content:// URIs from someone else's provider that the sender granted us (FLAG_GRANT_READ_URI_PERMISSION);
     * never file:// (could name Orbit's private files) or Orbit's own providers.
     */
    private fun allowed(i: Intent, uri: Uri): Boolean {
        if (!isForeignContent(this, uri)) return false
        if (i.flags and Intent.FLAG_GRANT_READ_URI_PERMISSION == 0) return false
        // The grant covers only the ClipData URIs (EXTRA_STREAM is migrated there by the system): the URI must be one.
        val clip = i.clipData ?: return false
        return (0 until clip.itemCount).any { clip.getItemAt(it).uri == uri }
    }

    private fun streamExtra(i: Intent): Uri? =
        if (Build.VERSION.SDK_INT >= 33) i.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
        else @Suppress("DEPRECATION") i.getParcelableExtra(Intent.EXTRA_STREAM)

    private fun streamListExtra(i: Intent): List<Uri> =
        (if (Build.VERSION.SDK_INT >= 33) i.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java)
        else @Suppress("DEPRECATION") i.getParcelableArrayListExtra(Intent.EXTRA_STREAM)).orEmpty()

    companion object {
        private const val COPY = "clipboards" // `busy` while copying to the clipboards

        /** Providers Orbit can read through its own permissions (SMS, contacts, call log): never shared on request. */
        private val PRIVILEGED_AUTHORITIES = setOf(
            "sms", "mms", "mms-sms", "telephony", "com.android.contacts", "contacts", "call_log", "com.android.calllogbackup",
        )

        /** content:// from someone else's provider: never Orbit's own files or the SMS / contacts / call-log providers. */
        fun isForeignContent(context: Context, uri: Uri): Boolean {
            if (uri.scheme?.lowercase() != "content") return false
            val authority = uri.authority?.lowercase() ?: return false
            val pkg = context.packageName
            // "0@dev.orbit.app.files": the resolver drops a user-id prefix, so the check must too.
            return authority.split(';').map { it.substringAfterLast('@') }
                .none { it == pkg || it.startsWith("$pkg.") || it in PRIVILEGED_AUTHORITIES }
        }

        /** Name and size from the provider (OpenableColumns); the stream is opened lazily per upload attempt. */
        fun outFile(context: Context, uri: Uri): Messenger.OutFile {
            var name: String? = null
            var size = -1L
            runCatching {
                context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
                    if (c.moveToFirst()) {
                        c.getColumnIndex(OpenableColumns.DISPLAY_NAME).takeIf { it >= 0 && !c.isNull(it) }?.let { name = c.getString(it) }
                        c.getColumnIndex(OpenableColumns.SIZE).takeIf { it >= 0 && !c.isNull(it) }?.let { size = c.getLong(it) }
                    }
                }
            }
            val n = Msgs.safeFileName(name ?: uri.lastPathSegment) ?: "file"
            return Messenger.OutFile(n, size) { runCatching { context.contentResolver.openInputStream(uri) }.getOrNull() }
        }
    }
}

/** Phones and agents other than this phone; online first. Offline phones still get it (inbox, 10 min). */
fun shareTargets(st: OrbitState): List<Device> = st.visible
    .filter { (it.agent || it.source == "report") && !it.isAccessory && it.id != st.selfId }
    .sortedBy { !it.online }
