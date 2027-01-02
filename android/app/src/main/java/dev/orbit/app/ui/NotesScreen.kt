// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalMaterial3Api::class)

package dev.orbit.app.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.shrinkVertically
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.pulltorefresh.PullToRefreshDefaults
import androidx.compose.material3.pulltorefresh.rememberPullToRefreshState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import dev.orbit.app.R
import dev.orbit.app.notes.NotesPicker
import dev.orbit.app.notes.NotesVault
import dev.orbit.shared.ApiResult
import dev.orbit.shared.Checklists
import dev.orbit.shared.Crm
import dev.orbit.shared.CrmValue
import dev.orbit.shared.Format
import dev.orbit.shared.Markdown
import dev.orbit.shared.MdBlock
import dev.orbit.shared.MdTarget
import dev.orbit.shared.Vault
import dev.orbit.shared.VaultBases
import dev.orbit.shared.VaultDb
import dev.orbit.shared.VaultEntry
import dev.orbit.shared.VaultFiles
import dev.orbit.shared.VaultLocal
import dev.orbit.shared.VaultLocalHit
import dev.orbit.shared.VaultLocalNote
import dev.orbit.shared.VaultRow
import dev.orbit.shared.VaultSearch
import dev.orbit.shared.VaultSync
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.time.Instant
import java.time.LocalDate

// Orbit Notes on the phone (docs/NOTES.md): the vault every paired PC holds, read from the phone's own copy
// (notes/NotesVault.kt) — so browsing, reading, searching and editing work with no PC in reach. Search, recent notes,
// folders, a note in reading view, an editor that saves by itself, quick capture to the Inbox, files (fetched when
// opened), bulk import (files, a folder, a .zip), the CRM (NotesCrm.kt), databases and bases (NotesBases.kt; these two
// need a PC).

private sealed interface NotesPage {
    data object Home : NotesPage
    data class Folder(val path: String) : NotesPage
    data class Note(val path: String, val terms: List<String> = emptyList()) : NotesPage
    data class Edit(val path: String) : NotesPage
    data object Dbs : NotesPage
    data class Db(val db: VaultDb) : NotesPage
    data object Bases : NotesPage
    data class Base(val path: String) : NotesPage
    data object Crm : NotesPage
    data class CrmRecord(val path: String) : NotesPage
}

private class Snack(val text: String, val action: String? = null, val onAction: (() -> Unit)? = null)

/** Where an import started from the Add sheet goes. */
private fun uploadFolder(folder: String) = folder.ifEmpty { Vault.FILES }
private fun importFolder(folder: String) = folder.ifEmpty { "Imported" }

/**
 * [preferredPc]: the PC whose screen Notes was opened from (asked first); null from Home — any paired PC serves,
 * they all hold the same vault. [openNote]: show just this note (a report opened from the agent inbox); Back leaves.
 */
@Composable
fun NotesScreen(preferredPc: String?, openNote: String? = null, onBack: () -> Unit) {
    val context = LocalContext.current
    val vault = remember { NotesVault.get(context) }
    val state by vault.state.collectAsStateWithLifecycle()
    val importing by vault.importing.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    val stack = remember { mutableStateListOf<NotesPage>(NotesPage.Home) }
    val lists = remember { HashMap<NotesPage, LazyListState>() }
    var query by rememberSaveable { mutableStateOf("") }
    var snack by remember { mutableStateOf<Snack?>(null) }
    var adding by remember { mutableStateOf<String?>(null) } // the Add sheet, for this folder ("" = from Home)
    var naming by remember { mutableStateOf<String?>(null) } // "New note" in this folder
    var target by rememberSaveable { mutableStateOf("") } // the folder a running picker was opened for
    var zipAsk by remember { mutableStateOf<NotesVault.ImportItem?>(null) }
    var acting by remember { mutableStateOf<VaultEntry?>(null) } // long-pressed: rename or delete
    var renaming by remember { mutableStateOf<VaultEntry?>(null) }
    var deleting by remember { mutableStateOf<VaultEntry?>(null) }
    var viewing by remember { mutableStateOf<Pair<String, String>?>(null) } // a picture full screen: its path, caption
    var sound by remember { mutableStateOf<VaultEntry?>(null) } // playing in the panel under the page
    var opened by remember { mutableStateOf<VaultEntry?>(null) } // a video, PDF or text full screen, or the sheet for anything else
    var refreshing by remember { mutableStateOf(false) }
    var now by remember { mutableStateOf(Instant.now()) }
    var keeping by remember { mutableStateOf<String?>(null) } // "Keep longer" for this checklist
    val checklists by vault.checklists.collectAsStateWithLifecycle()
    // Checklists (docs/NOTES.md, Checklists): an expired one is never shown, even before a PC took its removal.
    val liveLists = remember(checklists, now) { checklists.live.filter { !it.list.expired(now) } }
    val gone = remember(checklists, now) { checklists.gone + checklists.live.filter { it.list.expired(now) }.map { it.note.path } }
    val page = stack.last()
    val c = Orbit.colors
    val reduced = Orbit.reducedMotion
    val crm = remember { CrmPlace() }
    val crmOps = remember { CrmOps(vault, scope) { text, action, run -> snack = Snack(text, action, run) } }
    val today = remember(now) { LocalDate.now().toString() }

    LaunchedEffect(Unit) { vault.load() }
    LaunchedEffect(openNote) {
        val path = openNote ?: return@LaunchedEffect
        vault.load()
        // A report written a moment ago may not be in the copy yet: fetch first.
        if (path !in vault.state.value.notes) { snack = Snack("Getting the note…"); vault.sync(preferredPc); snack = null }
        if (path in vault.state.value.notes) { stack.clear(); stack.add(NotesPage.Note(path)) }
        else snack = Snack("That note isn't on this phone yet. It arrives when one of your PCs is in reach.")
    }
    // Opening Notes (and coming back to the app) brings the copy up to date and sends what was waiting.
    LifecycleEventEffect(Lifecycle.Event.ON_RESUME) { vault.requestSync(preferredPc); scope.launch { vault.checkChecklists() } }
    LaunchedEffect(Unit) { vault.notices.collect { snack = Snack(it) } }
    LaunchedEffect(Unit) { while (true) { delay(30_000); now = Instant.now() } }
    LaunchedEffect(snack) { if (snack != null) { delay(if (snack?.action != null) 8000 else 5000); snack = null } }

    fun push(p: NotesPage) { if (stack.last() != p) stack.add(p) }
    fun pop() {
        if (stack.size > 1) lists.remove(stack.removeAt(stack.lastIndex)) else onBack()
    }
    BackHandler(enabled = true) { if (page == NotesPage.Home && query.isNotEmpty()) query = "" else pop() }

    fun refresh() {
        if (refreshing) return
        scope.launch { refreshing = true; vault.sync(preferredPc); now = Instant.now(); refreshing = false }
    }

    // A tap on a file opens it here (docs/NOTES.md 4, NotesFileViewer.kt); nothing goes to Downloads unless "Download".
    fun openFile(e: VaultEntry) {
        when (VaultFiles.kind(e.path)) {
            VaultFiles.Kind.PICTURE -> viewing = e.path to ""
            VaultFiles.Kind.SOUND -> sound = e
            else -> opened = e
        }
    }
    // Download (also Meetings' sound player): vaultFileActions below.
    val fileActions = remember { vaultFileActions(context, vault, scope) { text, action, run -> snack = text?.let { Snack(it, action, run) } } }
    fun open(path: String, terms: List<String> = emptyList()) {
        val file = state.entries.firstOrNull { it.path == path }
        when {
            path in state.notes -> push(NotesPage.Note(path, terms))
            VaultBases.isBase(path) && file?.isFolder != true -> push(NotesPage.Base(path))
            (file != null && file.isFolder) || path == Vault.FILES || path == Vault.INBOX -> push(NotesPage.Folder(path))
            file != null -> openFile(file)
            else -> snack = Snack("That isn't on this phone yet. Pull down to sync.")
        }
    }

    fun rename(e: VaultEntry, name: String) {
        scope.launch {
            snack = Snack("Renaming…")
            vault.rename(e, name).onSuccess { to ->
                // Pages showing the old name follow it.
                for (i in stack.indices) {
                    val p = stack[i]
                    if (p is NotesPage.Note && p.path == e.path) stack[i] = NotesPage.Note(to)
                    if (p is NotesPage.CrmRecord && p.path == e.path) stack[i] = NotesPage.CrmRecord(to)
                    if (p is NotesPage.Folder && (p.path == e.path || p.path.startsWith(e.path + "/"))) stack[i] = NotesPage.Folder(to + p.path.removePrefix(e.path))
                }
                snack = Snack("Renamed to ${to.substringAfterLast('/').removeSuffix(".md")}")
            }.onFailure { snack = Snack(it.message ?: "Couldn't rename it") }
        }
    }
    fun delete(e: VaultEntry) {
        val removing = checklists.live.any { it.note.path == e.path } // a checklist is "removed"
        scope.launch {
            snack = Snack(if (removing) "Removing…" else "Deleting…")
            val why = vault.delete(e)
            if (why != null) { snack = Snack(why); return@launch }
            while (stack.size > 1 && stack.last().let { p -> (p is NotesPage.CrmRecord && p.path == e.path) || (p is NotesPage.Note && (p.path == e.path || p.path.startsWith(e.path + "/"))) || (p is NotesPage.Folder && (p.path == e.path || p.path.startsWith(e.path + "/"))) }) {
                lists.remove(stack.removeAt(stack.lastIndex))
            }
            snack = Snack("${if (removing) "Removed" else "Deleted"} ${e.label}. It is in the vault's trash on your PCs.")
            if (stack.size == 1 && stack.last().let { it is NotesPage.Note && it.path == e.path }) onBack()
        }
    }
    /** An edit of a note while it is read (a checklist's tick): an ordinary save, queued for the PCs (same conflict rules). */
    fun change(path: String, edit: (String) -> String?) {
        scope.launch {
            val cur = vault.text(path) ?: return@launch
            val next = edit(cur) ?: return@launch
            if (next != cur) { vault.save(path, next, cur); vault.requestSync() }
        }
    }
    fun checklistActions(path: String) = ChecklistActions(
        step = { s, done -> change(path) { Checklists.setStep(it, s.line, done, s.text) } },
        keep = { change(path) { Checklists.setKeep(it, 0) } },
        add = { t -> change(path) { Checklists.addStep(it, t) } },
        removeNow = { state.notes[path]?.entry()?.let(::delete) },
        remove = { deleting = state.notes[path]?.entry() },
        keepLonger = { keeping = path },
        editAsNote = { push(NotesPage.Edit(path)) },
    )

    val pickFiles = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        if (uris.isEmpty()) return@rememberLauncherForActivityResult
        val items = NotesPicker.files(context, uris)
        if (items.isEmpty()) { snack = Snack("Orbithread can't read those files"); return@rememberLauncherForActivityResult }
        scope.launch {
            // One .zip: probably an export to unpack. Ask, since it could just as well be a file to keep.
            if (items.size == 1 && NotesPicker.isZip(context, uris.first(), items.first().path)) zipAsk = items.first()
            else vault.importFiles(items, uploadFolder(target))
        }
    }
    val pickFolder = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocumentTree()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            snack = Snack("Reading the folder…")
            val items = NotesPicker.folder(context, uri)
            snack = null
            when {
                items == null -> snack = Snack("Orbithread can't read that folder")
                items.isEmpty() -> snack = Snack("That folder has no files to import")
                else -> vault.importFiles(items, importFolder(target), "Importing “${items.first().path.substringBefore('/')}” · ${items.size} ${if (items.size == 1) "file" else "files"}")
            }
        }
    }
    val pickZip = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        val item = NotesPicker.files(context, listOf(uri)).firstOrNull() ?: run { snack = Snack("Orbithread can't read that file"); return@rememberLauncherForActivityResult }
        scope.launch {
            if (!NotesPicker.isZip(context, uri, item.path)) snack = Snack("${item.path} isn't a .zip. Export from Notion or zip your Obsidian vault, then pick that file.")
            else vault.importZip(item, if (target.isEmpty()) "" else target + "/" + item.path.substringBeforeLast('.'))
        }
    }

    Box(Modifier.fillMaxSize().background(c.bg)) {
        Column(Modifier.fillMaxSize().navigationBarsPadding().imePadding()) {
            if (page !is NotesPage.Edit) {
                val title = when (page) {
                    NotesPage.Home -> "Notes"
                    is NotesPage.Folder -> page.path.substringAfterLast('/')
                    is NotesPage.Note -> page.path.substringBeforeLast('/', "").substringAfterLast('/').ifEmpty { "Notes" }
                    NotesPage.Dbs -> "Databases"
                    is NotesPage.Db -> page.db.name.ifBlank { page.db.path.substringAfterLast('/') }
                    NotesPage.Bases -> "Bases"
                    is NotesPage.Base -> page.path.substringAfterLast('/').removeSuffix(VaultBases.EXT)
                    NotesPage.Crm, is NotesPage.CrmRecord -> "CRM"
                    is NotesPage.Edit -> ""
                }
                NotesHeader(title, VaultSync.statusText(state.status, now), statusTint(state.status, c), onBack = ::pop) {
                    when (page) {
                        NotesPage.Home -> IconBtn(R.drawable.ic_plus, "New note or import", { adding = "" }, tint = c.text)
                        NotesPage.Crm -> IconBtn(R.drawable.ic_plus, "New person, company, deal, project or follow-up", { crm.adding = true }, tint = c.text)
                        is NotesPage.Folder -> IconBtn(R.drawable.ic_plus, "Add to this folder", { adding = page.path }, tint = c.text)
                        is NotesPage.Note -> if (page.path in state.notes && liveLists.any { it.note.path == page.path }) {
                            val list = liveLists.first { it.note.path == page.path }.list
                            IconBtn(R.drawable.ic_edit, "Edit as note", { push(NotesPage.Edit(page.path)) }, tint = c.text)
                            Box {
                                var menu by remember { mutableStateOf(false) }
                                IconBtn(R.drawable.ic_more, "More: download, rename or remove", { menu = true }, tint = c.text)
                                OrbitMenu(menu, { menu = false }) {
                                    if (list.expires != null) MenuItem("Keep longer", R.drawable.ic_pin) { menu = false; keeping = page.path }
                                    MenuItem("Download", R.drawable.ic_download) { menu = false; state.notes[page.path]?.entry()?.let(fileActions.save) }
                                    MenuItem("Rename", R.drawable.ic_edit) { menu = false; renaming = state.notes[page.path]?.entry() }
                                    MenuItem("Remove", R.drawable.ic_trash, danger = true) { menu = false; deleting = state.notes[page.path]?.entry() }
                                }
                            }
                        } else if (page.path in state.notes) {
                            IconBtn(R.drawable.ic_copy, "Copy the note's text", {
                                scope.launch {
                                    vault.text(page.path)?.let { t ->
                                        context.getSystemService(ClipboardManager::class.java)?.setPrimaryClip(ClipData.newPlainText("Note", t))
                                        if (android.os.Build.VERSION.SDK_INT < 33) snack = Snack("Copied")
                                    }
                                }
                            }, tint = c.text)
                            IconBtn(R.drawable.ic_edit, "Edit", { push(NotesPage.Edit(page.path)) }, tint = c.text)
                            Box {
                                var menu by remember { mutableStateOf(false) }
                                // Its properties, read again when the note changes: whether it is a record of the CRM.
                                val props by produceState<Map<String, CrmValue>?>(null, page.path, state.revision) { value = vault.heads(listOf(page.path))[page.path]?.let(Crm::props) }
                                IconBtn(R.drawable.ic_more, "More: CRM, download, rename or delete", { menu = true }, tint = c.text)
                                OrbitMenu(menu, { menu = false }) {
                                    props?.let { p ->
                                        val type = Crm.shown(Crm.prop(p, "type"))
                                        if (Crm.recordKind(page.path, p) != null) MenuItem("Open in CRM", R.drawable.ic_briefcase) { menu = false; push(NotesPage.CrmRecord(page.path)) }
                                        else if (!page.path.substringAfterLast('/').startsWith("_")) MenuItem("Add to CRM", R.drawable.ic_briefcase) {
                                            menu = false
                                            if (type.isEmpty()) crm.typing = page.path else snack = Snack(hasType(type))
                                        }
                                    }
                                    MenuItem("Download", R.drawable.ic_download) { menu = false; state.notes[page.path]?.entry()?.let(fileActions.save) }
                                    MenuItem("Rename", R.drawable.ic_edit) { menu = false; renaming = state.notes[page.path]?.entry() }
                                    MenuItem("Delete", R.drawable.ic_trash, danger = true) { menu = false; deleting = state.notes[page.path]?.entry() }
                                }
                            }
                        }
                        else -> {}
                    }
                }
                ProgressLine(state.status.syncing && !refreshing)
            }
            importing?.let { p ->
                Box(Modifier.padding(horizontal = 16.dp, vertical = 6.dp)) { ImportCard(p, onCancel = vault::cancelImport, onDismiss = vault::clearImport) }
            }
            AnimatedContent(
                page, Modifier.weight(1f), label = "notes",
                transitionSpec = { fadeIn(tween(if (reduced) 100 else 180)) togetherWith fadeOut(tween(if (reduced) 100 else 120)) },
            ) { shown ->
                val list = lists.getOrPut(shown) { LazyListState() }
                when (shown) {
                    NotesPage.Home -> Refreshable(refreshing, ::refresh) {
                        HomePage(
                            vault, state, list, query, { query = it }, liveLists, gone, now, onOpen = ::open, onRetry = ::refresh,
                            onRetryEdits = { scope.launch { vault.retryFailed() } }, onNew = { naming = "" }, onImport = { adding = "" },
                            onCrm = { push(NotesPage.Crm) }, onDbs = { push(NotesPage.Dbs) }, onBases = { push(NotesPage.Bases) }, onCaptured = { snack = Snack(it) }, onMore = { acting = it },
                        )
                    }
                    is NotesPage.Folder -> Refreshable(refreshing, ::refresh) { FolderPage(state, shown.path, list, gone, onOpen = ::open, onAdd = { adding = shown.path }, onMore = { acting = it }) }
                    is NotesPage.Note -> NotePage(
                        vault, state, shown, list, now, checklistActions(shown.path), onOpen = ::open, onBack = ::pop, onPicture = { p, alt -> viewing = p to alt },
                        onLink = { t ->
                            when (t) {
                                is MdTarget.Url -> runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(t.href))) }
                                    .onFailure { snack = Snack("No app can open that link") }
                                // A link to a picture opens it here, like a picture in the text.
                                is MdTarget.Note -> state.links.resolve(t.target, shown.path)?.let { if (Vault.isImage(it)) viewing = it to "" else open(it) }
                                    ?: run { snack = Snack("There's no note called “${t.target}” yet") }
                                is MdTarget.Picture -> state.links.picture(t, shown.path)?.let { viewing = it to t.alt } ?: run { snack = Snack("Couldn't load this picture") }
                                is MdTarget.Tag -> { query = "#${t.name}"; while (stack.size > 1) lists.remove(stack.removeAt(stack.lastIndex)) }
                            }
                        },
                    )
                    is NotesPage.Edit -> EditPage(vault, state, shown.path, onDone = ::pop, onMoved = { to -> stack[stack.lastIndex] = NotesPage.Edit(to) })
                    NotesPage.Dbs -> DbsPage(vault, list) { push(NotesPage.Db(it)) }
                    is NotesPage.Db -> DbPage(vault, shown.db, list, onOpen = ::open)
                    NotesPage.Bases -> BasesPage(vault, list) { push(NotesPage.Base(it.path)) }
                    is NotesPage.Base -> BasePage(vault, shown.path, list, onOpen = ::open)
                    NotesPage.Crm -> Refreshable(refreshing, ::refresh) { CrmPage(vault, state, crm, list, today, crmOps) { push(NotesPage.CrmRecord(it)) } }
                    is NotesPage.CrmRecord -> Refreshable(refreshing, ::refresh) {
                        CrmRecordPage(vault, state, crm, shown.path, list, today, crmOps, context, onRecord = { push(NotesPage.CrmRecord(it)) }, onNote = { open(it) }, onBack = ::pop)
                    }
                }
            }
            // Sound plays under the page, so a meeting's notes stay readable while listening.
            val playing = remember { arrayOfNulls<VaultEntry>(1) }
            sound?.let { playing[0] = it }
            AnimatedVisibility(
                sound != null,
                enter = expandVertically(tween(if (reduced) 100 else 220)) + fadeIn(tween(if (reduced) 100 else 180)),
                exit = shrinkVertically(tween(if (reduced) 100 else 180)) + fadeOut(tween(120)),
            ) {
                playing[0]?.let { e -> key(e.path) { SoundPanel(e, fileActions) { sound = null } } }
            }
        }
        AnimatedVisibility(
            snack != null, Modifier.align(Alignment.BottomCenter).navigationBarsPadding().imePadding().padding(start = 16.dp, end = 16.dp, bottom = if (sound != null) 200.dp else 12.dp),
            enter = fadeIn(tween(140)), exit = fadeOut(tween(140)),
        ) {
            val shown = remember { arrayOfNulls<Snack>(1) }
            snack?.let { shown[0] = it }
            shown[0]?.let { s -> SnackBar(s) { snack = null } }
        }
    }

    CrmSheets(vault, state, crm, today, crmOps) { push(NotesPage.CrmRecord(it)) }
    viewing?.let { (path, alt) -> PictureViewer(path, alt, state) { viewing = null } }
    opened?.let { e ->
        when (VaultFiles.kind(e.path)) {
            VaultFiles.Kind.VIDEO -> VideoViewer(e, fileActions) { opened = null }
            VaultFiles.Kind.PDF -> PdfViewer(e, fileActions) { opened = null }
            VaultFiles.Kind.TEXT -> TextViewer(e, fileActions) { opened = null }
            else -> FileSheet(e, fileActions) { opened = null }
        }
    }
    adding?.let { folder ->
        AddSheet(
            folder, onDismiss = { adding = null },
            onNote = { adding = null; naming = folder },
            onFiles = { adding = null; target = folder; runCatching { pickFiles.launch(arrayOf("*/*")) }.onFailure { snack = Snack("No file picker on this phone") } },
            onFolder = { adding = null; target = folder; runCatching { pickFolder.launch(null) }.onFailure { snack = Snack("No folder picker on this phone") } },
            onZip = {
                adding = null; target = folder
                runCatching { pickZip.launch(arrayOf("application/zip", "application/x-zip-compressed", "application/octet-stream")) }.onFailure { snack = Snack("No file picker on this phone") }
            },
        )
    }
    acting?.let { e ->
        OrbitSheet({ acting = null }, toast = null) {
            Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 24.dp)) {
                Text(e.label, style = MaterialTheme.typography.headlineSmall, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.padding(start = 8.dp, bottom = 8.dp).semantics { heading() })
                if (!e.isFolder) SheetRow(R.drawable.ic_download, "Download", "To this phone's Download folder") { acting = null; fileActions.save(e) }
                SheetRow(R.drawable.ic_edit, "Rename", if (e.isNote) "Links to it in other notes follow" else "On all your PCs") { acting = null; renaming = e }
                SheetRow(R.drawable.ic_trash, "Delete", "To the vault's trash on your PCs") { acting = null; deleting = e }
            }
        }
    }
    renaming?.let { e ->
        TextDialog(
            "Rename", "Name", if (e.isNote) e.name.removeSuffix(".md") else e.name, "Rename",
            keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
            validate = { name ->
                val clean = VaultSync.safeName(name.removeSuffix(".md"))
                val to = (if (e.parent.isEmpty()) "" else e.parent + "/") + clean + if (e.isNote) ".md" else ""
                when {
                    clean.isEmpty() -> "Give it a name"
                    state.entries.any { it.path.equals(to, ignoreCase = true) && !it.path.equals(e.path, ignoreCase = true) } -> "That name is taken here"
                    else -> null
                }
            },
            onConfirm = { name -> renaming = null; rename(e, name) },
            onDismiss = { renaming = null },
        )
    }
    keeping?.let { path ->
        val item = checklists.live.firstOrNull { it.note.path == path }
        if (item == null) { keeping = null; return@let }
        OrbitSheet({ keeping = null }, toast = null) {
            Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 24.dp)) {
                Text("Keep longer", style = MaterialTheme.typography.headlineSmall, color = c.text, modifier = Modifier.padding(start = 8.dp, bottom = 8.dp).semantics { heading() })
                val longer = item.list.keep?.let { item.list.copy(keep = it + Checklists.MORE_DAYS) }
                if (longer != null) SheetRow(R.drawable.ic_pin, "${Checklists.MORE_DAYS} more days", Checklists.goes(longer, now)) {
                    keeping = null
                    change(path) { Checklists.keepLonger(it) }
                    snack = Snack("Kept for ${Checklists.MORE_DAYS} more days")
                }
                SheetRow(R.drawable.ic_pin, "Until I delete it", "It stays until you remove it") {
                    keeping = null
                    change(path) { Checklists.setKeep(it, 0) }
                    snack = Snack("Kept until you delete it")
                }
            }
        }
    }
    deleting?.let { e ->
        if (checklists.live.any { it.note.path == e.path }) ConfirmDialog(
            "Remove “${e.label}”?", "Remove",
            text = "It goes to the trash of your vault on your PCs, where it can be brought back.",
            onConfirm = { deleting = null; delete(e) }, onDismiss = { deleting = null },
        ) else ConfirmDialog(
            "Delete “${e.label}”?", "Delete",
            text = (if (e.isFolder) "The folder and everything in it go" else "It goes") + " to the trash of your vault on your PCs (.trash), where it can be brought back. It disappears from this phone.",
            onConfirm = { deleting = null; delete(e) }, onDismiss = { deleting = null },
        )
    }
    naming?.let { folder ->
        TextDialog(
            "New note", "Name", "", "Create", placeholder = "Shopping list",
            keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
            validate = { name ->
                val path = VaultSync.newNotePath(folder, name)
                when {
                    path == null -> "Give the note a name"
                    state.entries.any { it.path.equals(path, ignoreCase = true) } -> "There's already a note with that name here"
                    else -> null
                }
            },
            onConfirm = { name ->
                naming = null
                scope.launch { vault.create(folder, name).onSuccess { push(NotesPage.Edit(it)) }.onFailure { snack = Snack(it.message ?: "Couldn't create the note") } }
            },
            onDismiss = { naming = null },
        )
    }
    zipAsk?.let { item ->
        // Three ways out: unpack it, keep the .zip as a file, or (Back, a tap outside) do nothing.
        AlertDialog(
            onDismissRequest = { zipAsk = null },
            confirmButton = { TextBtn("Import notes", { zipAsk = null; vault.importZip(item, if (target.isEmpty()) "" else target + "/" + item.path.substringBeforeLast('.')) }) },
            dismissButton = { TextBtn("Keep as a file", { zipAsk = null; vault.importFiles(listOf(item), uploadFolder(target)) }, c.muted) },
            title = { Text("Unpack this .zip as notes?", style = MaterialTheme.typography.titleLarge) },
            text = {
                Text(
                    "${item.path} looks like an export (Notion, Obsidian). Importing unpacks its notes and files into your vault; keeping it stores the .zip itself in ${uploadFolder(target)}.",
                    style = MaterialTheme.typography.bodyMedium,
                )
            },
            containerColor = c.surface, titleContentColor = c.text, textContentColor = c.muted, shape = IslandShape, tonalElevation = 0.dp,
        )
    }
}

/**
 * What a vault file's player and viewers offer (FileActions): Download, into the phone's own Download folder (the
 * person's copy, used first from then on). [say] shows a line with an optional action, or clears it (null). Notes and
 * Meetings use the same.
 */
internal fun vaultFileActions(
    context: Context, vault: NotesVault, scope: kotlinx.coroutines.CoroutineScope, say: (String?, String?, (() -> Unit)?) -> Unit,
): FileActions = FileActions(
    save = { e ->
        scope.launch {
            say("Downloading ${e.name}…", null, null)
            val d = vault.download(e)
            when {
                d.error != null -> say(d.error, null, null)
                d.canOpen && d.uri != null && d.mime == Vault.APK_MIME -> say("${e.name} is in your Download folder", "Install") { viewFile(context, d.uri, d.mime) }
                d.canOpen && d.uri != null -> say("${e.name} is in your Download folder", "Open") { viewFile(context, d.uri, d.mime) }
                else -> say("${e.name} is in your Download folder", null, null)
            }
        }
    },
)

/** Opens a downloaded file in another app; false when it is gone or nothing can show it. */
private fun viewFile(context: Context, uri: Uri, mime: String): Boolean {
    val there = runCatching { context.contentResolver.openFileDescriptor(uri, "r")?.use { true } }.getOrNull() == true
    if (!there) return false
    return runCatching {
        context.startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK))
    }.isSuccess
}

/** The Notes header: back, a one-line title, and where the copy stands (a dot and "Synced · 2 min ago via Desk"). */
@Composable
internal fun NotesHeader(title: String, status: String, dot: androidx.compose.ui.graphics.Color, onBack: () -> Unit, actions: @Composable () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().statusBarsPadding().heightIn(min = 56.dp).padding(start = 4.dp, end = 8.dp, top = 4.dp, bottom = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        IconBtn(R.drawable.ic_chevron_left, "Back", onBack, tint = c.text)
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleLarge, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.semantics { heading() })
            Row(Modifier.semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }, verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(6.dp).clip(CircleShape).background(dot))
                Spacer(Modifier.width(6.dp))
                Text(status, style = MaterialTheme.typography.bodySmall.merge(Tabular), color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
        actions()
    }
}

@Composable
internal fun Refreshable(refreshing: Boolean, onRefresh: () -> Unit, content: @Composable () -> Unit) {
    val c = Orbit.colors
    val pull = rememberPullToRefreshState()
    PullToRefreshBox(
        refreshing, onRefresh, Modifier.fillMaxSize(), state = pull,
        indicator = { PullToRefreshDefaults.Indicator(pull, refreshing, Modifier.align(Alignment.TopCenter), containerColor = c.raised, color = c.text) },
    ) { content() }
}

@Composable
private fun SnackBar(s: Snack, onDismiss: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().clip(CardShape).background(c.raised).padding(start = 16.dp, end = 4.dp).heightIn(min = 52.dp)
            .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(s.text, style = MaterialTheme.typography.bodyMedium, color = c.text, modifier = Modifier.weight(1f).padding(vertical = 12.dp))
        if (s.action != null && s.onAction != null) TextBtn(s.action, { s.onAction.invoke(); onDismiss() }) else Spacer(Modifier.width(12.dp))
    }
}

// ---- pages ---------------------------------------------------------------------------------------------------

private val ListPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 4.dp, bottom = 88.dp)

@Composable
private fun HomePage(
    vault: NotesVault, state: NotesVault.State, list: LazyListState, query: String, onQuery: (String) -> Unit,
    checklists: List<NotesVault.ChecklistNote>, gone: Set<String>, now: Instant,
    onOpen: (String, List<String>) -> Unit, onRetry: () -> Unit, onRetryEdits: () -> Unit, onNew: () -> Unit, onImport: () -> Unit,
    onCrm: () -> Unit, onDbs: () -> Unit, onBases: () -> Unit, onCaptured: (String) -> Unit, onMore: (VaultEntry) -> Unit,
) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val mark = markColor()
    var capture by rememberSaveable { mutableStateOf("") }
    var hits by remember { mutableStateOf<List<VaultLocalHit>?>(null) }
    val terms = remember(query) { VaultSearch.parse(query).terms }
    LaunchedEffect(query, state.revision) {
        if (query.isBlank()) { hits = null; return@LaunchedEffect }
        delay(120) // typing: search once the fingers pause
        hits = vault.search(query.trim()).filter { it.path !in gone }
    }
    val recent = remember(state.notes, gone) { state.notes.values.filter { it.path !in gone }.sortedByDescending { it.mtime }.take(8) }
    val root = remember(state.entries) { Vault.children(state.entries, "") }
    val counts = remember(state.entries) { state.entries.groupingBy { it.parent }.eachCount() }
    val status = state.status
    val empty = state.notes.isEmpty() && state.others.isEmpty()

    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = ListPadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item("search") {
            val clear: (@Composable () -> Unit)? = if (query.isEmpty()) null else ({ IconBtn(R.drawable.ic_close, "Clear the search", { onQuery("") }) })
            NotesInput(query, onQuery, "Search notes and files", R.drawable.ic_search, trailing = clear)
        }
        if (query.isNotBlank()) {
            val found = hits
            when {
                found == null -> {}
                found.isEmpty() -> item("none") {
                    NotesEmpty(R.drawable.ic_search, "Nothing matches “${query.trim()}”", "Try fewer words, a \"whole phrase\", #tag, or in:folder.")
                }
                else -> {
                    item("count") { SectionLabel(if (found.size == 1) "1 match" else "${found.size} matches") }
                    items(found, key = { "h:" + it.path }, contentType = { "row" }) { h ->
                        val folder = h.path.substringBeforeLast('/', "")
                        val sub = if (h.kind != "note") AnnotatedString(folder.ifEmpty { "File" })
                        else if (h.snippet.isBlank()) AnnotatedString(folder) else marked(h.snippet, h.snippetMatches, mark)
                        NotesRow(
                            if (h.kind == "note") R.drawable.ic_notes else R.drawable.ic_file, marked(h.title, h.titleMatches, mark), sub,
                            waiting = state.pending(h.path) != null, subtitleLines = 3, onClickLabel = "Open",
                        ) { onOpen(h.path, terms) }
                    }
                }
            }
            return@LazyColumn
        }
        status.error?.let { e -> item("error") { NotesBanner(e, action = "Retry", onAction = onRetry) } }
        state.queue.firstOrNull { it.error != null }?.let { e ->
            item("failed") {
                NotesBanner(
                    "“${e.path.substringAfterLast('/').removeSuffix(".md")}” couldn't be sent: ${e.error}. Your text is safe on this phone.",
                    tint = c.bad, action = "Retry", onAction = onRetryEdits,
                )
            }
        }
        item("capture") {
            fun add() {
                val text = capture.trim()
                if (text.isEmpty()) return
                capture = ""
                scope.launch {
                    val path = vault.capture(text)
                    onCaptured("Added to ${path.removeSuffix(".md")}")
                    vault.requestSync()
                }
            }
            NotesInput(
                capture, { capture = it }, "Capture a thought, a link, a to-do…", R.drawable.ic_edit, single = false, action = ImeAction.Default,
                trailing = { IconBtn(R.drawable.ic_send, "Add to today's Inbox note", ::add, tint = c.text, enabled = capture.isNotBlank()) },
            )
        }
        item("chips") {
            Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                TextChip("New note", icon = R.drawable.ic_plus, onClick = onNew)
                TextChip("CRM", icon = R.drawable.ic_briefcase, onClick = onCrm)
                TextChip("Files", icon = R.drawable.ic_folder) { onOpen(Vault.FILES, emptyList()) }
                TextChip("Inbox", icon = R.drawable.ic_notes) { onOpen(Vault.INBOX, emptyList()) }
                TextChip("Databases", icon = R.drawable.ic_table, onClick = onDbs)
                TextChip("Bases", icon = R.drawable.ic_layout, onClick = onBases)
                TextChip("Import", icon = R.drawable.ic_upload, onClick = onImport)
            }
        }
        if (empty) {
            item("empty") {
                when {
                    !state.loaded -> {}
                    status.syncing -> NotesEmpty(
                        R.drawable.ic_notes, "Getting your notes…",
                        if (status.total > 0) "${status.done} of ${status.total}" else "Looking for one of your PCs",
                        progress = if (status.total > 0) status.done.toFloat() / status.total else null,
                    )
                    status.error != null -> NotesEmpty(R.drawable.ic_alert, "Can't get your notes yet", "See above for what to change, then try again.", "Try again", tint = c.warn, onAction = onRetry)
                    status.online == false -> NotesEmpty(
                        R.drawable.ic_cloud_off, "No PC in reach",
                        "Your notes are copied to this phone the first time one of your PCs is reachable. After that they work offline. What you capture now is sent later.",
                        "Try again", onAction = onRetry,
                    )
                    else -> NotesEmpty(R.drawable.ic_notes, "No notes yet", "Capture a thought above, start a new note, or import the notes you already have.", "Import", onAction = onImport)
                }
            }
            return@LazyColumn
        }
        // Checklists (docs/NOTES.md, Checklists): only while there is one, newest first, each with its progress.
        if (checklists.isNotEmpty()) {
            item("lists-label") { SectionLabel("Checklists") }
            items(checklists, key = { "c:" + it.note.path }, contentType = { "row" }) { cl ->
                NotesRow(
                    R.drawable.tour_list_checks, cl.note.label, Checklists.shortProgress(cl.list) + " · " + Checklists.goes(cl.list, now),
                    waiting = state.pending(cl.note.path) != null, onClickLabel = "Open", onLongClick = { onMore(cl.note.entry()) },
                ) { onOpen(cl.note.path, emptyList()) }
            }
        }
        if (recent.isNotEmpty()) {
            item("recent-label") { SectionLabel("Recent") }
            items(recent, key = { "r:" + it.path }, contentType = { "row" }) { n ->
                NotesRow(
                    R.drawable.ic_notes, n.label, noteSub(n, showFolder = true), meta = ago(n.mtime),
                    waiting = state.pending(n.path) != null, onClickLabel = "Open", onLongClick = { onMore(n.entry()) },
                ) { onOpen(n.path, emptyList()) }
            }
        }
        if (root.isNotEmpty()) {
            item("all-label") { SectionLabel("Browse") }
            items(root, key = { "e:" + it.path }, contentType = { "row" }) { e -> EntryRow(e, state, counts, onMore) { onOpen(e.path, emptyList()) } }
        }
    }
}

private fun ago(mtime: Long): String? = if (mtime <= 0) null else Format.relativeTime(Instant.ofEpochMilli(mtime)).removeSuffix(" ago")

private fun noteSub(n: VaultLocalNote, showFolder: Boolean): String? =
    listOfNotNull(n.parent.takeIf { showFolder && it.isNotEmpty() }, n.tags.takeIf { it.isNotEmpty() }?.take(4)?.joinToString(" ") { "#$it" })
        .joinToString(" · ").ifBlank { null }

@Composable
private fun EntryRow(e: VaultEntry, state: NotesVault.State, counts: Map<String, Int>, onMore: (VaultEntry) -> Unit, onClick: () -> Unit) {
    val more = { onMore(e) }
    when {
        e.isFolder -> {
            val n = counts[e.path] ?: 0
            NotesRow(R.drawable.ic_folder, e.name, if (n == 0) "Empty" else if (n == 1) "1 item" else "$n items", onClickLabel = "Open the folder", onLongClick = more, onClick = onClick)
        }
        e.isNote -> NotesRow(
            R.drawable.ic_notes, e.label, state.notes[e.path]?.let { noteSub(it, showFolder = false) }, meta = ago(e.mtime),
            waiting = state.pending(e.path) != null, onClickLabel = "Open", onLongClick = more, onClick = onClick,
        )
        VaultBases.isBase(e.path) -> NotesRow(
            R.drawable.ic_layout, e.name.removeSuffix(VaultBases.EXT), "Base", meta = ago(e.mtime), onClickLabel = "Open", onLongClick = more, onClick = onClick,
        )
        else -> NotesRow(R.drawable.ic_file, e.name, Format.bytes(e.size), meta = ago(e.mtime), onClickLabel = "Open", onLongClick = more, onClick = onClick)
    }
}

@Composable
private fun FolderPage(
    state: NotesVault.State, path: String, list: LazyListState, gone: Set<String>, onOpen: (String, List<String>) -> Unit, onAdd: () -> Unit,
    onMore: (VaultEntry) -> Unit,
) {
    val entries = remember(state.entries, path, gone) { Vault.children(state.entries, path).filter { it.path !in gone } }
    val counts = remember(state.entries) { state.entries.groupingBy { it.parent }.eachCount() }
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = ListPadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (entries.isEmpty() && state.loaded) item("empty") {
            NotesEmpty(
                R.drawable.ic_folder, "Nothing here yet",
                if (path == Vault.FILES || path.startsWith(Vault.FILES + "/")) "Put files here and they are on every PC you paired." else "Start a note here, or import files into this folder.",
                "Add", onAction = onAdd,
            )
        }
        items(entries, key = { it.path }, contentType = { "row" }) { e -> EntryRow(e, state, counts, onMore) { onOpen(e.path, emptyList()) } }
    }
}

@Composable
private fun NotePage(
    vault: NotesVault, state: NotesVault.State, page: NotesPage.Note, list: LazyListState, now: Instant, checklist: ChecklistActions,
    onOpen: (String, List<String>) -> Unit, onBack: () -> Unit, onPicture: (String, String) -> Unit, onLink: (MdTarget) -> Unit,
) {
    val c = Orbit.colors
    val path = page.path
    val note = state.notes[path]
    val scope = rememberCoroutineScope()
    val link by rememberUpdatedState(onLink)
    var loaded by remember(path) { mutableStateOf(false) }
    var text by remember(path) { mutableStateOf<String?>(null) }
    var backlinks by remember(path) { mutableStateOf<List<VaultLocalNote>>(emptyList()) }
    LaunchedEffect(path, state.revision) {
        text = vault.text(path)
        loaded = true
        backlinks = vault.backlinks(path)
    }
    LaunchedEffect(path) { vault.freshen(path) }
    // A checklist note opens as its full page (docs/NOTES.md, Checklists).
    val asList = remember(text) { text?.let { Checklists.parse(it) } }
    val blocks by produceState<List<MdBlock>?>(null, text, asList) { value = if (asList != null) null else text?.let { withContext(Dispatchers.Default) { Markdown.parse(it) } } }
    val props = remember(text) { text?.let { VaultLocal.props(it) }.orEmpty().filter { it.first != "title" && it.first != "tags" && it.first != "tag" && it.second.isNotBlank() } }

    if (note == null || (loaded && text == null)) {
        if (state.loaded) NotesEmpty(R.drawable.ic_notes, "This note isn't here any more", "It was deleted or moved on one of your PCs.", "Back", onAction = onBack)
        return
    }
    val waiting = state.pending(path)
    if (asList != null) {
        if (asList.expired(now)) NotesEmpty(R.drawable.tour_list_checks, "This checklist has ended", "Checklists are kept for a few days, then go to the vault's trash on your PCs.", "Back", onAction = onBack)
        else ChecklistPage(
            note.label, asList, now,
            when {
                waiting?.error != null -> "couldn't be sent"
                waiting != null -> "waiting to reach your PCs"
                else -> null
            },
            list, checklist, picture = { p -> NotePicture(p, path, state, onPicture) }, onLink = { link(it) },
        )
        return
    }
    val shown = blocks ?: return
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = PaddingValues(start = 20.dp, end = 20.dp, top = 4.dp, bottom = 96.dp)) {
        item("title") {
            Text(note.label, style = MaterialTheme.typography.headlineMedium, color = c.text, modifier = Modifier.semantics { heading() })
        }
        item("meta") {
            val state1 = when {
                waiting?.error != null -> "couldn't be sent"
                waiting != null -> "waiting to reach your PCs"
                else -> null
            }
            Text(
                listOfNotNull("Changed ${Format.relativeTime(Instant.ofEpochMilli(note.mtime))}".takeIf { note.mtime > 0 }, state1).joinToString(" · "),
                style = MaterialTheme.typography.bodySmall, color = if (waiting != null) c.warn else c.faint, modifier = Modifier.padding(top = 4.dp, bottom = 12.dp),
            )
        }
        if (props.isNotEmpty() || note.tags.isNotEmpty()) item("props") {
            Column(Modifier.fillMaxWidth().padding(bottom = 16.dp).clip(CardShape).background(c.surface).padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                props.forEach { (k, v) ->
                    Row(Modifier.semantics(mergeDescendants = true) {}) {
                        Text(k, style = MaterialTheme.typography.bodySmall, color = c.muted, modifier = Modifier.width(112.dp).padding(end = 8.dp), maxLines = 2, overflow = TextOverflow.Ellipsis)
                        Text(v, style = MaterialTheme.typography.bodySmall, color = c.text)
                    }
                }
                if (note.tags.isNotEmpty()) Text(note.tags.joinToString("  ") { "#$it" }, style = MaterialTheme.typography.bodySmall, color = c.live)
            }
        }
        // The title is shown above: a first "# Title" line that only repeats it is left out.
        val body = if ((shown.firstOrNull() as? MdBlock.Heading)?.let { h -> h.level == 1 && h.spans.joinToString("") { it.text }.trim() == note.label.trim() } == true) shown.drop(1) else shown
        if (body.isEmpty()) item("blank") { Text("This note is empty. Tap the pencil to write.", style = readingStyle(), color = c.faint) }
        markdownItems(body, page.terms, onTask = { n ->
            // A to-do ticked while reading: an ordinary edit of the note (saved here, queued for the PCs).
            scope.launch {
                val cur = vault.text(path) ?: return@launch
                Markdown.toggleTask(cur, n)?.let { vault.save(path, it, cur); vault.requestSync() }
            }
        }, picture = { p -> NotePicture(p, path, state, onPicture) }) { link(it) }
        if (backlinks.isNotEmpty()) {
            item("back-label") { SectionLabel("Linked from", Modifier.padding(top = 12.dp)) }
            items(backlinks, key = { "bl:" + it.path }) { b ->
                Box(Modifier.padding(bottom = 8.dp)) { NotesRow(R.drawable.ic_link, b.label, b.parent.ifEmpty { null }, onClickLabel = "Open") { onOpen(b.path, emptyList()) } }
            }
        }
    }
}

/**
 * The editor: plain Markdown in a comfortable text field. It saves by itself a moment after typing stops and when
 * it is left — to the phone first (so nothing is lost offline), then to a PC. The header says where the text is.
 */
@Composable
private fun EditPage(vault: NotesVault, state: NotesVault.State, path: String, onDone: () -> Unit, onMoved: (String) -> Unit) {
    val c = Orbit.colors
    val scope = rememberCoroutineScope()
    val focus = remember { FocusRequester() }
    var field by remember(path) { mutableStateOf(TextFieldValue("")) }
    /** The text the phone's copy holds, as this editor last read or wrote it; null = not read yet. */
    var saved by remember(path) { mutableStateOf<String?>(null) }
    var saves by remember(path) { mutableIntStateOf(0) }
    val text by rememberUpdatedState(field.text)
    val base by rememberUpdatedState(saved)
    val dirty = saved != null && field.text != saved

    // Read the note; and when the copy changes underneath (a sync) while nothing is unsaved, show the new text.
    LaunchedEffect(path, state.revision) {
        if (saved != null && field.text != saved) return@LaunchedEffect
        val disk = vault.text(path) ?: ""
        if (disk != saved) {
            val first = saved == null
            saved = disk
            field = TextFieldValue(disk, if (first) TextRange(disk.length) else TextRange(field.selection.start.coerceAtMost(disk.length)))
            if (first && disk.length < 400) runCatching { focus.requestFocus() }
        }
    }
    suspend fun save() {
        val from = base ?: return
        val now = text
        if (now == from) return
        // Not cancellable: the next keystroke restarts the caller, and a save cut short would leave this editor
        // believing in a text the phone never stored.
        withContext(NonCancellable) { vault.save(path, now, from) }
        saved = now
        saves++
    }
    LaunchedEffect(field.text) { if (dirty) { delay(900); save() } }
    // A PC gets it a little after the typing stops (not on every pause), and at once when the editor is left.
    LaunchedEffect(saves) { if (saves > 0) { delay(4000); vault.requestSync() } }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { scope.launch { save(); vault.requestSync() } }
    DisposableEffect(path) {
        onDispose {
            val from = base
            val now = text
            if (from != null && now != from) vault.saveAndSync(path, now, from) else vault.requestSync()
        }
    }
    // The PC's note changed too: this text went into a conflict copy. Carry on editing that copy, not the PC's version.
    LaunchedEffect(path) {
        vault.conflicts.collect { if (it.path == path && text == base) onMoved(it.copy) }
    }

    val waiting = state.pending(path)
    val where = when {
        saved == null -> "Opening…"
        dirty -> "Saving…"
        waiting?.error != null -> "Saved on this phone · couldn't be sent"
        waiting != null && state.status.online == false -> "Saved on this phone · sends when a PC is in reach"
        waiting != null -> "Saved on this phone · sending…"
        else -> "Saved · on your PCs"
    }
    Column(Modifier.fillMaxSize()) {
        NotesHeader(
            path.substringAfterLast('/').removeSuffix(".md"), where,
            if (dirty) c.muted else if (waiting?.error != null) c.bad else if (waiting != null) c.warn else c.live, onBack = onDone,
        ) { IconBtn(R.drawable.ic_check, "Done", onDone, tint = c.text) }
        BasicTextField(
            field, { field = it },
            Modifier.fillMaxWidth().weight(1f).padding(horizontal = 20.dp).focusRequester(focus).semantics { contentDescription = "Note text, Markdown" },
            textStyle = readingStyle(), cursorBrush = SolidColor(c.text), enabled = saved != null,
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
            decorationBox = { inner ->
                Box(Modifier.fillMaxSize().padding(top = 4.dp, bottom = 12.dp)) {
                    if (field.text.isEmpty() && saved != null) Text("Write in Markdown: # heading, - list, [[link]], #tag", style = readingStyle(), color = c.faint)
                    inner()
                }
            },
        )
        FormatBar { change -> field = change(field) }
    }
}

/** Markdown shortcuts above the keyboard. Each acts on the selection or the current line. */
@Composable
private fun FormatBar(apply: ((TextFieldValue) -> TextFieldValue) -> Unit) {
    val c = Orbit.colors
    @Composable fun key(label: String, description: String, change: (TextFieldValue) -> TextFieldValue) {
        Box(
            Modifier.heightIn(min = 44.dp).clip(ButtonShape).background(c.surface).clickable(role = Role.Button, onClickLabel = description) { apply(change) }
                .padding(horizontal = 14.dp).semantics { contentDescription = description },
            contentAlignment = Alignment.Center,
        ) { Text(label, style = MaterialTheme.typography.labelLarge.copy(fontSize = 15.sp), color = c.text) }
    }
    Row(
        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically,
    ) {
        key("H", "Heading") { NotesEdit.linePrefix(it, "# ") }
        key("•", "List item") { NotesEdit.linePrefix(it, "- ") }
        key("☐", "To-do") { NotesEdit.linePrefix(it, "- [ ] ") }
        key("B", "Bold") { NotesEdit.wrap(it, "**", "**") }
        key("I", "Italic") { NotesEdit.wrap(it, "*", "*") }
        key("[[ ]]", "Link to a note") { NotesEdit.wrap(it, "[[", "]]") }
        key("#", "Tag") { NotesEdit.wrap(it, "#", "") }
        key("`", "Code") { NotesEdit.wrap(it, "`", "`") }
    }
}

/** The format bar's edits. */
internal object NotesEdit {
    /** Puts [open] / [close] around the selection (or the cursor); taps again to take them off. */
    fun wrap(v: TextFieldValue, open: String, close: String): TextFieldValue {
        val s = v.selection.min
        val e = v.selection.max
        val t = v.text
        if (s >= open.length && t.startsWith(open, s - open.length) && t.startsWith(close, e) && (open.isNotEmpty() && close.isNotEmpty())) {
            return TextFieldValue(t.removeRange(e, e + close.length).removeRange(s - open.length, s), TextRange(s - open.length, e - open.length))
        }
        return TextFieldValue(t.substring(0, s) + open + t.substring(s, e) + close + t.substring(e), TextRange(s + open.length, e + open.length))
    }

    /** Starts the cursor's line with [prefix] (replacing another list / heading mark); again takes it off. */
    fun linePrefix(v: TextFieldValue, prefix: String): TextFieldValue {
        val t = v.text
        val at = v.selection.min.coerceIn(0, t.length)
        val start = t.lastIndexOf('\n', at - 1) + 1
        val end = t.indexOf('\n', start).let { if (it < 0) t.length else it }
        val line = t.substring(start, end)
        val marks = listOf("- [ ] ", "- [x] ", "- ", "* ", "# ", "## ", "### ")
        val old = marks.firstOrNull { line.startsWith(it) }.orEmpty()
        val new = if (old == prefix) "" else prefix
        val out = t.substring(0, start) + new + line.removePrefix(old) + t.substring(end)
        val shift = new.length - old.length
        fun move(i: Int) = if (i < start) i else (i + shift).coerceIn(start, out.length)
        return TextFieldValue(out, TextRange(move(v.selection.start), move(v.selection.end)))
    }
}

// ---- databases: these ask a PC (rows are notes, so they are also in the copy as a folder) -----------------------

@Composable
private fun DbsPage(vault: NotesVault, list: LazyListState, onOpen: (VaultDb) -> Unit) {
    var dbs by remember { mutableStateOf<List<VaultDb>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var tries by remember { mutableIntStateOf(0) }
    LaunchedEffect(tries) {
        error = null
        val (r, pc) = vault.online { vaultDbs() }
        when (r) {
            is ApiResult.Ok -> dbs = r.value.dbs
            is ApiResult.Err -> error = vault.errorText(r, pc)
        }
    }
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = ListPadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        val shown = dbs
        when {
            error != null && shown == null -> item("error") {
                NotesEmpty(R.drawable.ic_cloud_off, "Databases need a PC", "$error Their rows are notes, so you can still read them offline under Browse.", "Try again") { tries++ }
            }
            shown == null -> item("loading") { NotesEmpty(R.drawable.ic_table, "Looking for databases…") }
            shown.isEmpty() -> item("empty") { NotesEmpty(R.drawable.ic_table, "No databases yet", "Create one in Orbithread on a PC, or ask your AI agent to.") }
            else -> items(shown, key = { it.path }, contentType = { "row" }) { d ->
                NotesRow(R.drawable.ic_table, d.name.ifBlank { d.path }, listOfNotNull(d.description?.takeIf { it.isNotBlank() }, if (d.rows == 1) "1 row" else "${d.rows} rows").joinToString(" · "), onClickLabel = "Open") { onOpen(d) }
            }
        }
    }
}

@Composable
private fun DbPage(vault: NotesVault, db: VaultDb, list: LazyListState, onOpen: (String, List<String>) -> Unit) {
    var rows by remember { mutableStateOf<List<VaultRow>?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var filter by rememberSaveable { mutableStateOf("") }
    var tries by remember { mutableIntStateOf(0) }
    LaunchedEffect(db.path, filter, tries) {
        if (filter.isNotEmpty()) delay(250)
        error = null
        val (r, pc) = vault.online { vaultQuery(db.path, filter) }
        when (r) {
            is ApiResult.Ok -> rows = r.value.rows
            is ApiResult.Err -> error = vault.errorText(r, pc)
        }
    }
    LazyColumn(Modifier.fillMaxSize(), state = list, contentPadding = ListPadding, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item("filter") { NotesInput(filter, { filter = it }, "Filter rows", R.drawable.ic_search) }
        val shown = rows
        when {
            error != null -> item("error") { NotesEmpty(R.drawable.ic_cloud_off, "Can't read this database now", error, "Try again") { tries++ } }
            shown == null -> item("loading") { NotesEmpty(R.drawable.ic_table, "Reading rows…") }
            shown.isEmpty() -> item("empty") { NotesEmpty(R.drawable.ic_table, if (filter.isBlank()) "No rows yet" else "No rows match “${filter.trim()}”") }
            else -> items(shown, key = { it.path }, contentType = { "row" }) { r ->
                val fields = db.fields.mapNotNull { f -> Vault.propText(r.props[f.name]).takeIf { it.isNotBlank() }?.let { "${f.name}: $it" } }
                NotesRow(R.drawable.ic_notes, AnnotatedString(r.title.ifBlank { r.path.substringAfterLast('/') }), AnnotatedString(fields.joinToString(" · ")), subtitleLines = 2, onClickLabel = "Open") { onOpen(r.path, emptyList()) }
            }
        }
    }
}

// ---- the Add sheet -------------------------------------------------------------------------------------------

@Composable
private fun AddSheet(folder: String, onDismiss: () -> Unit, onNote: () -> Unit, onFiles: () -> Unit, onFolder: () -> Unit, onZip: () -> Unit) {
    val c = Orbit.colors
    OrbitSheet(onDismiss, toast = null) {
        Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 24.dp)) {
            Text(
                if (folder.isEmpty()) "Add to your notes" else "Add to ${folder.substringAfterLast('/')}", style = MaterialTheme.typography.headlineSmall, color = c.text,
                modifier = Modifier.padding(start = 8.dp, bottom = 8.dp).semantics { heading() },
            )
            SheetRow(R.drawable.ic_edit, "New note", if (folder.isEmpty()) "Starts on this phone, even offline" else "In ${folder.substringAfterLast('/')}", onNote)
            SheetRow(R.drawable.ic_upload, "Upload files", "Pick one or many · they go to ${uploadFolder(folder)} on every PC", onFiles)
            SheetRow(R.drawable.ic_folder_up, "Import a folder", "Everything in it, subfolders kept · into ${importFolder(folder)}", onFolder)
            SheetRow(R.drawable.ic_archive, "Import a .zip", "A Notion export or a zipped Obsidian vault, unpacked as notes", onZip)
        }
    }
}

@Composable
private fun SheetRow(icon: Int, title: String, subtitle: String, onClick: () -> Unit) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 64.dp).clip(TileShape).clickable(role = Role.Button, onClick = onClick).padding(horizontal = 8.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(40.dp).clip(ButtonShape).background(c.raised), contentAlignment = Alignment.Center) { Glyph(icon, c.text, 20.dp) }
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = c.text)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = c.muted)
        }
    }
}
