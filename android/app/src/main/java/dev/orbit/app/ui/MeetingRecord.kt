// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.SystemClock
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.content.edit
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.data.OrbitRepository
import dev.orbit.app.meeting.MeetingQueue
import dev.orbit.app.meeting.MeetingRecordService
import dev.orbit.app.meeting.MeetingRecordService.Companion.ACTION_MARK
import dev.orbit.app.meeting.MeetingRecordService.Companion.ACTION_NOTE
import dev.orbit.app.meeting.MeetingRecordService.Companion.ACTION_PAUSE
import dev.orbit.app.meeting.MeetingRecordService.Companion.ACTION_RESUME
import dev.orbit.app.meeting.MeetingRecordService.Companion.ACTION_STOP
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Meetings
import dev.orbit.shared.PhoneMeetings
import dev.orbit.shared.PhoneMeetings.State
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

// Phone meetings on the Meetings screen: Record (what to record and which PC reads it), the recording while it runs
// (time, Pause / Resume, Mark or Issue with a note, Stop), and the recordings on their way to a PC with Retry and
// Delete. The recording itself is MeetingRecordService's; the sending MeetingSendWorker's.

private const val PREFS = "phone_meetings"
private const val PREF_PC = "pc"
private const val PREF_CALL_HINT = "callHint"

/** The top of the meetings list: Record, or the recording running now, then the recordings being sent. */
@Composable
internal fun PhoneRecordings(onRecord: () -> Unit, onSnack: (String) -> Unit) {
    val context = LocalContext.current
    val live by MeetingRecordService.live.collectAsStateWithLifecycle()
    val problem by MeetingRecordService.problem.collectAsStateWithLifecycle()
    val queue = remember { MeetingQueue.get(context) }
    val jobs by queue.jobs.collectAsStateWithLifecycle()
    val progress by queue.progress.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    LaunchedEffect(Unit) {
        queue.load()
        // a recording finished from its files after the app stopped, or one waiting: sent now that Orbithread is open
        val now = System.currentTimeMillis()
        if (queue.jobs.value.any { PhoneMeetings.Queue.due(it, now) }) dev.orbit.app.meeting.MeetingSendWorker.kick(context)
    }
    LaunchedEffect(problem) { problem?.let { onSnack(it); MeetingRecordService.clearProblem() } }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        val l = live
        if (l != null) RecordingCard(l) else PrimaryButton("Record", onRecord, Modifier.fillMaxWidth(), icon = R.drawable.ic_mic)
        // Sent and read ones stay a day, as a receipt; the rest until they are sent or thrown away.
        val now = System.currentTimeMillis()
        jobs.filter { !it.recording && (it.state != State.DONE || now - it.created < 24 * 3600_000L) }.forEach { j ->
            QueueCard(
                j, progress[j.client],
                onRetry = { scope.launch { queue.retry(j.client) } },
                onDelete = { scope.launch { queue.delete(j.client) } },
            )
        }
    }
}

@Composable
private fun RecordingCard(l: MeetingRecordService.Live) {
    val context = LocalContext.current
    val c = Orbit.colors
    var now by remember { mutableLongStateOf(SystemClock.elapsedRealtime()) }
    LaunchedEffect(l.paused) { while (!l.paused) { now = SystemClock.elapsedRealtime(); delay(500) } }
    var noteFor by remember { mutableStateOf<Long?>(null) }
    val test = l.kind == PhoneMeetings.KIND_TEST
    Panel {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(
                        if (l.finishing) "Saving the recording…" else if (l.paused) "Paused" else "Recording",
                        style = MaterialTheme.typography.labelLarge, color = if (l.paused || l.finishing) c.muted else c.live,
                        modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                    )
                    Text(l.label, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                Text(MeetingRecordService.clockText(l.elapsed(now)), style = MaterialTheme.typography.headlineSmall.merge(Tabular), color = c.text)
            }
            Text(
                listOfNotNull(
                    "Goes to ${l.pcName.ifBlank { "your PC" }} when you stop",
                    "${l.marks.size} ${if (test) "issue" else "mark"}${if (l.marks.size == 1) "" else "s"}".takeIf { l.marks.isNotEmpty() },
                    "${l.photos} photo${if (l.photos == 1) "" else "s"}".takeIf { l.camera == PhoneMeetings.CAMERA_PHOTOS },
                    "Video on".takeIf { l.camera == PhoneMeetings.CAMERA_VIDEO },
                ).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = c.muted,
            )
            if (!l.finishing) Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                GhostButton(if (test) "Issue" else "Mark", {
                    MeetingRecordService.command(context, ACTION_MARK)
                    noteFor = l.elapsed(SystemClock.elapsedRealtime())
                }, icon = R.drawable.ic_alert)
                if (l.paused) GhostButton("Resume", { MeetingRecordService.command(context, ACTION_RESUME) }, icon = R.drawable.ic_play)
                else GhostButton("Pause", { MeetingRecordService.command(context, ACTION_PAUSE) }, icon = R.drawable.ic_pause)
                PrimaryButton("Stop", { MeetingRecordService.command(context, ACTION_STOP) }, Modifier.weight(1f))
            }
        }
    }
    noteFor?.let { tapped ->
        TextDialog(
            if (test) "Issue marked" else "Mark added", "Note (optional)", "", "Save",
            onConfirm = { text ->
                // the mark the service made for that tap: the last one at or before it
                val at = MeetingRecordService.live.value?.marks?.lastOrNull { it.at <= tapped + 1000 }?.at
                if (text.isNotBlank() && at != null) MeetingRecordService.command(context, ACTION_NOTE, note = text, at = at)
                noteFor = null
            },
            onDismiss = { noteFor = null },
            placeholder = if (test) "What went wrong" else "What happened",
        )
    }
}

@Composable
private fun QueueCard(j: PhoneMeetings.Job, percent: Int?, onRetry: () -> Unit, onDelete: () -> Unit) {
    val c = Orbit.colors
    var confirm by remember { mutableStateOf(false) }
    val bad = j.state == State.FAILED || j.state == State.UPDATE
    Panel {
        Column(Modifier.padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 8.dp)) {
            Text(j.label, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(
                listOf(MeetingRecordService.clockText(j.duration), j.pcName.ifBlank { "your PC" }).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = c.faint,
            )
            Text(
                PhoneMeetings.Queue.statusText(j, percent), style = MaterialTheme.typography.bodySmall,
                color = when { bad -> c.bad; j.state == State.DONE -> c.ok; else -> c.muted },
                modifier = Modifier.padding(top = 2.dp).semantics { liveRegion = LiveRegionMode.Polite },
            )
            if (j.local && !j.active || j.canRetry) Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                if (j.canRetry) TextBtn("Retry", onRetry, c.live)
                if (j.local) TextBtn("Delete", { confirm = true }, c.danger)
            }
        }
    }
    if (confirm) ConfirmDialog(
        "Delete this recording?", "Delete", { confirm = false; onDelete() }, { confirm = false },
        text = "It hasn't reached ${j.pcName.ifBlank { "your PC" }} yet. The sound and pictures are deleted from this phone.",
    )
}

/** A PC that can read a phone's recording: paired, and a Windows PC or a Mac. */
private data class RecordPc(val id: String, val name: String)

/** Record: what to record and which PC reads it, then the permissions it needs, asked now. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun RecordSheet(onDismiss: () -> Unit, onStarted: () -> Unit) {
    val context = LocalContext.current
    val c = Orbit.colors
    val repo = remember { OrbitRepository.get(context) }
    val st by repo.state.collectAsStateWithLifecycle()
    val agents by repo.settings.agents.collectAsStateWithLifecycle(emptyList())
    val pcs = remember(agents, st) { agents.filter { Meetings.recordsOn(st.device(it.id)?.os) }.map { RecordPc(it.id, it.name) } }
    val prefs = remember { context.getSharedPreferences(PREFS, Context.MODE_PRIVATE) }
    var title by rememberSaveable { mutableStateOf("") }
    var kind by rememberSaveable { mutableStateOf(PhoneMeetings.KIND_MEETING) }
    var camera by rememberSaveable { mutableStateOf(PhoneMeetings.CAMERA_OFF) }
    var every by rememberSaveable { mutableStateOf(PhoneMeetings.DEFAULT_EVERY_S) }
    var pcId by rememberSaveable { mutableStateOf(prefs.getString(PREF_PC, null)) }
    val pc = pcs.firstOrNull { it.id == pcId } ?: pcs.firstOrNull()
    var routine by rememberSaveable { mutableStateOf("") }
    var routines by remember { mutableStateOf<List<PhoneMeetings.Routine>>(emptyList()) }
    var tooOld by remember { mutableStateOf(false) }
    var refused by remember { mutableStateOf<String?>(null) }
    var note by remember { mutableStateOf<String?>(null) }
    val callHint = remember { !prefs.getBoolean(PREF_CALL_HINT, false) }

    LaunchedEffect(pc?.id) {
        routines = emptyList(); routine = ""; tooOld = false; refused = null
        val p = pc ?: return@LaunchedEffect
        when (val r = repo.callAgentById(p.id, 8000) { phoneMeetingRoutines() }) {
            is ApiResult.Ok -> routines = r.value.routines
            // unreachable now: recorded anyway, sent when it is back. Meetings off there, or this phone not allowed files:
            // said now (it can still record; Retry once it is fixed)
            is ApiResult.Err -> { tooOld = r.code == 404; refused = PhoneMeetings.refusedText(r.code, r.message, p.name) }
        }
    }

    fun start(withCamera: Boolean) {
        val p = pc ?: return
        prefs.edit { putString(PREF_PC, p.id); putBoolean(PREF_CALL_HINT, true) }
        MeetingRecordService.start(context, MeetingRecordService.Options(
            title = title.trim(), kind = kind, camera = if (withCamera) camera else PhoneMeetings.CAMERA_OFF, everyS = every,
            pc = p.id, pcName = p.name, routine = routine, routineName = routines.firstOrNull { it.id == routine }?.name.orEmpty(),
        ))
        onStarted()
    }
    val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { got ->
        val mic = got[Manifest.permission.RECORD_AUDIO] ?: granted(context, Manifest.permission.RECORD_AUDIO)
        val cam = camera == PhoneMeetings.CAMERA_OFF || (got[Manifest.permission.CAMERA] ?: granted(context, Manifest.permission.CAMERA))
        when {
            !mic -> note = "Orbithread needs the microphone to record. Allow it in Android's settings for Orbithread."
            else -> start(withCamera = cam)
        }
    }
    fun go() {
        val need = listOfNotNull(
            Manifest.permission.RECORD_AUDIO,
            Manifest.permission.CAMERA.takeIf { camera != PhoneMeetings.CAMERA_OFF },
            Manifest.permission.POST_NOTIFICATIONS.takeIf { Build.VERSION.SDK_INT >= 33 },
        ).filterNot { granted(context, it) }
        if (need.isEmpty()) start(withCamera = true) else ask.launch(need.toTypedArray())
    }

    OrbitSheet(onDismiss, null) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).navigationBarsPadding().padding(horizontal = 20.dp).padding(bottom = 20.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Text("Record", style = MaterialTheme.typography.titleLarge, color = c.text)
            Text("Your PC writes the notes once you stop.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
            Field(title, { title = it }, "Title (optional)", Modifier.padding(top = 8.dp))

            SectionLabel("What")
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                TextChip("Meeting", kind == PhoneMeetings.KIND_MEETING) { kind = PhoneMeetings.KIND_MEETING }
                TextChip("Test session", kind == PhoneMeetings.KIND_TEST) { kind = PhoneMeetings.KIND_TEST }
            }
            if (kind == PhoneMeetings.KIND_TEST) RecordHint("Press Issue when something goes wrong. Your PC writes a test report.")

            SectionLabel("Camera")
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                TextChip("Off", camera == PhoneMeetings.CAMERA_OFF) { camera = PhoneMeetings.CAMERA_OFF }
                TextChip("Photos", camera == PhoneMeetings.CAMERA_PHOTOS, R.drawable.ic_camera) { camera = PhoneMeetings.CAMERA_PHOTOS }
                TextChip("Video", camera == PhoneMeetings.CAMERA_VIDEO) { camera = PhoneMeetings.CAMERA_VIDEO }
            }
            when (camera) {
                PhoneMeetings.CAMERA_PHOTOS -> {
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        PhoneMeetings.PHOTO_EVERY_S.forEach { s -> TextChip("Every $s s", every == s) { every = s } }
                    }
                    RecordHint("Point the back camera at the screen or whiteboard. Photos that look the same are skipped.")
                }
                PhoneMeetings.CAMERA_VIDEO -> RecordHint("Records 720p video with the back camera. Uses more storage and takes longer to send.")
            }

            SectionLabel("Process on")
            if (pcs.isEmpty()) RecordHint("Pair a Windows PC or a Mac first. It reads the recording and writes the notes.")
            else FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                pcs.forEach { p -> TextChip(p.name, p.id == pc?.id, R.drawable.ic_pc) { pcId = p.id } }
            }
            if (tooOld && pc != null) Text(PhoneMeetings.updateText(pc.name), style = MaterialTheme.typography.bodySmall, color = c.bad)
            refused?.takeIf { pc != null }?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad) }

            if (pc != null && !tooOld) {
                SectionLabel("Routine")
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    TextChip("None", routine.isEmpty()) { routine = "" }
                    routines.forEach { r -> TextChip(r.name.ifBlank { r.id }, routine == r.id) { routine = r.id } }
                }
                routines.firstOrNull { it.id == routine }?.let { PhoneMeetings.whenLabel(it.whenText) }?.takeIf { it.isNotBlank() }?.let { RecordHint(it) }
            }

            if (callHint) RecordHint("For a phone call, use the speaker. Android doesn't let apps record the other side of a call.")
            note?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = c.bad) }
            PrimaryButton("Start recording", ::go, Modifier.fillMaxWidth().padding(top = 12.dp), icon = R.drawable.ic_mic, enabled = pc != null && !tooOld)
        }
    }
}

@Composable
private fun RecordHint(text: String) =
    Text(text, style = MaterialTheme.typography.bodySmall, color = Orbit.colors.muted, modifier = Modifier.padding(top = 2.dp))

private fun granted(context: Context, p: String) = ContextCompat.checkSelfPermission(context, p) == PackageManager.PERMISSION_GRANTED
