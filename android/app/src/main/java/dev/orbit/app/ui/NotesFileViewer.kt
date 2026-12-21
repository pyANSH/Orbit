// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.graphics.Bitmap
import android.graphics.pdf.PdfRenderer
import android.os.ParcelFileDescriptor
import android.util.LruCache
import android.view.SurfaceHolder
import android.view.SurfaceView
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.calculatePan
import androidx.compose.foundation.gestures.calculateZoom
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import dev.orbit.app.R
import dev.orbit.app.notes.NotesFiles
import dev.orbit.app.notes.NotesVault
import dev.orbit.shared.Format
import dev.orbit.shared.MediaControl
import dev.orbit.shared.VaultEntry
import dev.orbit.shared.VaultFiles
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.Closeable
import java.util.concurrent.Executors

// Orbit Notes: a file of the vault opened inside Orbit (docs/NOTES.md 4). Sound plays in a player docked under the note
// (the note stays readable and scrolls), video and PDF and text open full screen, anything else gets a sheet with its
// name, size and "Download". Nothing is written to the phone's Download folder unless "Download".

/** What the person can do with a file instead of looking at it here. */
internal class FileActions(val save: (VaultEntry) -> Unit)

/** Fetching a file: what the screen says meanwhile and after. */
private sealed interface Load {
    class Getting(val got: Long) : Load
    class Ready(val source: NotesFiles.Source) : Load
    data object Away : Load
    class Failed(val why: String) : Load
    class TooBig(val size: Long) : Load
}

private fun NotesFiles.Got.load(): Load = when (this) {
    is NotesFiles.Got.Ok -> Load.Ready(source)
    NotesFiles.Got.Away -> Load.Away
    is NotesFiles.Got.Failed -> Load.Failed(why)
    is NotesFiles.Got.TooBig -> Load.TooBig(size)
}

// ---- sound -------------------------------------------------------------------------------------------------------

/**
 * The player docked under the note: the file's name, where it plays from, a seek bar with times, back 10 s,
 * play / pause, forward 10 s, speed. It stops when closed, when Notes is left and when Orbit goes to the background.
 */
@Composable
internal fun SoundPanel(entry: VaultEntry, actions: FileActions, onClose: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val vault = remember { NotesVault.get(context) }
    val files = remember { NotesFiles.get(context) }
    val player = remember { NotesPlayer(context) }
    var tries by remember { mutableIntStateOf(0) }
    var load by remember { mutableStateOf<Load>(Load.Getting(0)) }
    LaunchedEffect(entry.path, tries) {
        load = Load.Getting(0)
        load = files.media(vault, entry) { n -> load = Load.Getting(n) }.load()
        (load as? Load.Ready)?.let { player.open(it.source, video = false) }
    }
    DisposableEffect(Unit) { onDispose { player.release() } }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { player.pause() }
    LaunchedEffect(player.playing) { while (player.playing) { player.tick(); delay(250) } }

    Column(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp)).background(c.surface)
            .padding(start = 16.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(36.dp).clip(ButtonShape).background(c.raised), contentAlignment = Alignment.Center) { Glyph(R.drawable.ic_headphones, c.text, 18.dp) }
            Column(Modifier.weight(1f).padding(start = 12.dp)) {
                Text(entry.name, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                val where = when (val l = load) {
                    is Load.Getting -> if (l.got > 0) "Getting it · ${Format.bytes(l.got)} of ${Format.bytes(entry.size)}" else "Getting it…"
                    is Load.Ready -> when (val s = l.source) {
                        is NotesFiles.Source.Stream -> if (s.pc.isNotBlank()) "Playing from ${s.pc}" else "Playing from your PC"
                        else -> "On this phone"
                    }
                    else -> ""
                }
                if (where.isNotEmpty()) Text(where, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
            }
            IconBtn(R.drawable.ic_close, "Close player", { player.release(); onClose() }, tint = c.text)
        }
        val l = load
        when {
            l is Load.Ready && player.state == NotesPlayer.State.Ready -> Controls(player, c.text, c.line, c.accent, c.accentText, Modifier.padding(end = 12.dp))
            l is Load.Ready && player.state == NotesPlayer.State.Preparing || l is Load.Getting -> Box(Modifier.fillMaxWidth().height(112.dp), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(Modifier.size(24.dp).semantics { contentDescription = "Loading ${entry.name}" }, color = c.muted, strokeWidth = 2.dp)
            }
            else -> Trouble(l, player.state, entry, actions, Modifier.padding(end = 12.dp, top = 4.dp, bottom = 8.dp)) { tries++ }
        }
    }
}

/** The player's controls for another full-screen video (a Home camera clip), white on black as here. */
@Composable
internal fun PlayerControls(player: NotesPlayer, modifier: Modifier = Modifier) =
    Controls(player, Color.White, Color.White.copy(alpha = 0.3f), Color.White, Color.Black, modifier)

/** Seek bar with times, then back 10 s · play / pause · forward 10 s · speed. */
@Composable
private fun Controls(player: NotesPlayer, fg: Color, track: Color, accent: Color, onAccent: Color, modifier: Modifier = Modifier) {
    var drag by remember { mutableStateOf<Float?>(null) }
    val d = player.duration
    val frac = drag ?: if (d > 0) player.position.toFloat() / d else 0f
    val time = MaterialTheme.typography.labelSmall.merge(Tabular)
    Column(modifier.fillMaxWidth()) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(MediaControl.clock(if (drag != null) (frac * d).toLong() else player.position), style = time, color = fg.copy(alpha = 0.72f), modifier = Modifier.widthIn(min = 40.dp))
            Slider(
                value = frac.coerceIn(0f, 1f), onValueChange = { drag = it },
                onValueChangeFinished = { drag?.let { player.seekTo((it * d).toLong()) }; drag = null },
                enabled = d > 0,
                colors = SliderDefaults.colors(thumbColor = fg, activeTrackColor = fg, inactiveTrackColor = track),
                modifier = Modifier.weight(1f).height(40.dp).semantics {
                    contentDescription = "Position"
                    stateDescription = "${MediaControl.clock(player.position)} of ${MediaControl.clock(d)}"
                },
            )
            Text(MediaControl.clock(d), style = time, color = fg.copy(alpha = 0.72f), modifier = Modifier.padding(start = 8.dp))
        }
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly, verticalAlignment = Alignment.CenterVertically) {
            Spacer(Modifier.size(48.dp))
            IconBtn(R.drawable.ic_rotate_ccw, "Back 10 seconds", { player.skip(-10_000) }, tint = fg)
            Box(
                Modifier.size(56.dp).clip(CircleShape).background(accent)
                    .clickable(role = Role.Button, onClickLabel = if (player.playing) "Pause" else "Play") { player.toggle() }
                    .semantics { contentDescription = if (player.playing) "Pause" else "Play" },
                contentAlignment = Alignment.Center,
            ) { Glyph(if (player.playing) R.drawable.ic_pause else R.drawable.ic_play, onAccent, 24.dp) }
            IconBtn(R.drawable.ic_restart, "Forward 10 seconds", { player.skip(10_000) }, tint = fg)
            val label = VaultFiles.speedLabel(player.speed)
            Box(
                Modifier.size(48.dp).clip(CircleShape).clickable(role = Role.Button, onClickLabel = "Change speed") { player.nextSpeed() }
                    .semantics(mergeDescendants = true) { contentDescription = "Playback speed $label" },
                contentAlignment = Alignment.Center,
            ) { Text(label, style = MaterialTheme.typography.labelLarge.merge(Tabular), color = fg, modifier = Modifier.clearAndSetSemantics {}) }
        }
    }
}

/** Why a file isn't showing, and what can be done: try again, or the two other ways. */
@Composable
private fun Trouble(l: Load, player: NotesPlayer.State?, entry: VaultEntry, actions: FileActions, modifier: Modifier = Modifier, fg: Color = Orbit.colors.text, onRetry: () -> Unit) {
    val away = l is Load.Away || player == NotesPlayer.State.Away
    val (title, text) = when {
        away -> "The PC isn't reachable" to "${entry.name} isn't on this phone. It opens when one of your PCs is in reach."
        l is Load.TooBig -> "Too big to show here" to "${entry.name} is ${Format.bytes(l.size)}."
        l is Load.Failed -> "Couldn't open ${entry.name}" to l.why
        else -> "This phone can't play ${entry.name}" to "Download it to open it in another app."
    }
    Column(modifier.fillMaxWidth().semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }, horizontalAlignment = Alignment.CenterHorizontally) {
        Text(title, style = MaterialTheme.typography.titleMedium, color = fg, textAlign = TextAlign.Center)
        Spacer(Modifier.height(4.dp))
        Text(text, style = MaterialTheme.typography.bodyMedium, color = fg.copy(alpha = 0.72f), textAlign = TextAlign.Center)
        Spacer(Modifier.height(12.dp))
        Column(verticalArrangement = Arrangement.spacedBy(8.dp), horizontalAlignment = Alignment.CenterHorizontally) {
            if (away || l is Load.Failed) PrimaryButton("Try again", onRetry, icon = R.drawable.ic_refresh)
            else GhostButton("Download", { actions.save(entry) }, icon = R.drawable.ic_download)
        }
    }
}

// ---- video -------------------------------------------------------------------------------------------------------

/** A full-screen viewer's own window: its status and navigation bar icons follow what's behind them. */
@Composable
private fun DialogBarIcons(light: Boolean = !Orbit.colors.isDark) {
    val window = (LocalView.current.parent as? DialogWindowProvider)?.window ?: return
    SideEffect {
        androidx.core.view.WindowCompat.getInsetsController(window, window.decorView).run {
            isAppearanceLightStatusBars = light
            isAppearanceLightNavigationBars = light
        }
    }
}

/** A video full screen: black, the picture as large as fits, the same controls as sound underneath. */
@Composable
internal fun VideoViewer(entry: VaultEntry, actions: FileActions, onClose: () -> Unit) {
    val context = LocalContext.current
    val vault = remember { NotesVault.get(context) }
    val files = remember { NotesFiles.get(context) }
    val player = remember { NotesPlayer(context) }
    var tries by remember { mutableIntStateOf(0) }
    var load by remember { mutableStateOf<Load>(Load.Getting(0)) }
    LaunchedEffect(entry.path, tries) {
        load = Load.Getting(0)
        load = files.media(vault, entry) { n -> load = Load.Getting(n) }.load()
        (load as? Load.Ready)?.let { player.open(it.source, video = true) }
    }
    DisposableEffect(Unit) { onDispose { player.release() } }
    LifecycleEventEffect(Lifecycle.Event.ON_STOP) { player.pause() }
    LaunchedEffect(player.playing) { while (player.playing) { player.tick(); delay(250) } }

    Dialog({ player.release(); onClose() }, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        DialogBarIcons(light = false)
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            val l = load
            if (l is Load.Ready && player.state != NotesPlayer.State.Away && player.state != NotesPlayer.State.CantPlay) {
                val ratio = player.videoSize?.let { (w, h) -> w.toFloat() / h } ?: (16f / 9f)
                AndroidView(
                    factory = { ctx ->
                        SurfaceView(ctx).apply {
                            holder.addCallback(object : SurfaceHolder.Callback {
                                override fun surfaceCreated(h: SurfaceHolder) = player.setDisplay(h)
                                override fun surfaceChanged(h: SurfaceHolder, format: Int, width: Int, height: Int) {}
                                override fun surfaceDestroyed(h: SurfaceHolder) = player.setDisplay(null)
                            })
                        }
                    },
                    modifier = Modifier.align(Alignment.Center).fillMaxWidth().aspectRatio(ratio)
                        .pointerInput(Unit) { detectTapGestures(onTap = { player.toggle() }) }
                        .semantics { contentDescription = "Video: ${entry.name}" },
                )
                if (player.state == NotesPlayer.State.Ready) {
                    Controls(player, Color.White, Color.White.copy(alpha = 0.3f), Color.White, Color.Black,
                        Modifier.align(Alignment.BottomCenter).background(Color.Black.copy(alpha = 0.55f)).navigationBarsPadding().padding(horizontal = 16.dp, vertical = 8.dp))
                } else CircularProgressIndicator(Modifier.align(Alignment.Center).size(32.dp).semantics { contentDescription = "Loading ${entry.name}" }, color = Color.White, strokeWidth = 2.dp)
            } else if (l is Load.Getting) {
                Getting(entry, l, Color.White, Modifier.align(Alignment.Center))
            } else {
                Trouble(l, player.state, entry, actions, Modifier.align(Alignment.Center).padding(24.dp), fg = Color.White) { tries++ }
            }
            ViewerBar(entry.name, Color.White, Color.Black.copy(alpha = 0.55f), actions, entry) { player.release(); onClose() }
        }
    }
}

/** The top of a full-screen viewer: Close, the file's name, Download. */
@Composable
private fun ViewerBar(title: String, fg: Color, bg: Color, actions: FileActions, entry: VaultEntry, onClose: () -> Unit) {
    Row(Modifier.fillMaxWidth().background(bg).statusBarsPadding().padding(horizontal = 4.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        IconBtn(R.drawable.ic_close, "Close", onClose, tint = fg)
        Text(title, style = MaterialTheme.typography.titleMedium, color = fg, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f).padding(horizontal = 4.dp).semantics { heading() })
        IconBtn(R.drawable.ic_download, "Download", { actions.save(entry) }, tint = fg)
    }
}

@Composable
private fun Getting(entry: VaultEntry, l: Load.Getting, fg: Color, modifier: Modifier = Modifier) {
    Column(modifier.padding(24.dp).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }, horizontalAlignment = Alignment.CenterHorizontally) {
        CircularProgressIndicator(Modifier.size(28.dp), color = fg.copy(alpha = 0.8f), strokeWidth = 2.dp)
        Spacer(Modifier.height(12.dp))
        Text(if (l.got > 0) "Getting ${entry.name} · ${Format.bytes(l.got)} of ${Format.bytes(entry.size)}" else "Getting ${entry.name}…",
            style = MaterialTheme.typography.bodyMedium, color = fg.copy(alpha = 0.8f), textAlign = TextAlign.Center)
    }
}

// ---- PDF -----------------------------------------------------------------------------------------------------------

/** A PDF's pages with the platform's [PdfRenderer], one at a time off the main thread; a few stay in memory. */
private class PdfDoc(fd: ParcelFileDescriptor) : Closeable {
    private val renderer = PdfRenderer(fd)
    private val lock = Mutex()
    private val worker = Executors.newSingleThreadExecutor { Thread(it, "notes-pdf") }
    private val dispatcher = worker.asCoroutineDispatcher()
    private val pages = object : LruCache<Int, Bitmap>(PDF_MEMORY) {
        override fun sizeOf(key: Int, value: Bitmap) = value.byteCount
    }
    val count: Int = renderer.pageCount
    private val ratios = HashMap<Int, Float>()

    fun cached(i: Int, width: Int): Bitmap? = pages.get(i)?.takeIf { it.width == width }
    fun ratio(i: Int): Float = ratios[i] ?: (1f / 1.414f)

    suspend fun page(i: Int, width: Int): Bitmap? = withContext(dispatcher) {
        cached(i, width)?.let { return@withContext it }
        lock.withLock {
            runCatching {
                renderer.openPage(i).use { p ->
                    ratios[i] = p.width.toFloat() / p.height
                    val h = (width.toLong() * p.height / p.width).toInt().coerceIn(1, 8192)
                    Bitmap.createBitmap(width, h, Bitmap.Config.ARGB_8888).also { b ->
                        b.eraseColor(android.graphics.Color.WHITE)
                        p.render(b, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                        pages.put(i, b)
                    }
                }
            }.getOrNull()
        }
    }

    override fun close() {
        worker.execute { runCatching { renderer.close() } }
        worker.shutdown()
    }

    companion object {
        private val PDF_MEMORY = minOf(Runtime.getRuntime().maxMemory() / 6, 64L shl 20).toInt()
    }
}

/** A PDF full screen: its pages one under the other, pinch to zoom (1 to 4 times), double-tap to zoom in and out. */
@Composable
internal fun PdfViewer(entry: VaultEntry, actions: FileActions, onClose: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val vault = remember { NotesVault.get(context) }
    val files = remember { NotesFiles.get(context) }
    var tries by remember { mutableIntStateOf(0) }
    var load by remember { mutableStateOf<Load>(Load.Getting(0)) }
    var doc by remember { mutableStateOf<PdfDoc?>(null) }
    LaunchedEffect(entry.path, tries) {
        load = Load.Getting(0)
        val l = files.copy(vault, entry, VaultFiles.PDF_MAX) { n -> load = Load.Getting(n) }.load()
        if (l is Load.Ready) {
            val opened = withContext(Dispatchers.IO) {
                runCatching {
                    val fd = when (val s = l.source) {
                        is NotesFiles.Source.Saved -> context.contentResolver.openFileDescriptor(s.uri, "r")
                        is NotesFiles.Source.Cached -> ParcelFileDescriptor.open(s.file, ParcelFileDescriptor.MODE_READ_ONLY)
                        is NotesFiles.Source.Stream -> null
                    } ?: error("no file")
                    PdfDoc(fd)
                }
            }
            doc = opened.getOrNull()
            load = if (opened.isSuccess) l else Load.Failed(if (opened.exceptionOrNull() is SecurityException) "It's locked with a password." else "It isn't a PDF this phone can read.")
        } else load = l
    }
    DisposableEffect(Unit) { onDispose { doc?.close() } }

    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        DialogBarIcons()
        Column(Modifier.fillMaxSize().background(c.bg)) {
            ViewerBar(entry.name, c.text, c.bg, actions, entry, onClose)
            Box(Modifier.weight(1f).fillMaxWidth().background(c.raised)) {
                val d = doc
                when (val l = load) {
                    is Load.Ready -> if (d != null) PdfPages(d, entry.name)
                    is Load.Getting -> Getting(entry, l, c.text, Modifier.align(Alignment.Center))
                    else -> Trouble(l, null, entry, actions, Modifier.align(Alignment.Center).padding(24.dp)) { tries++ }
                }
            }
        }
    }
}

@Composable
private fun PdfPages(doc: PdfDoc, name: String) {
    var scale by remember { mutableFloatStateOf(1f) }
    var shift by remember { mutableFloatStateOf(0f) }
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val widthPx = with(LocalDensity.current) { maxWidth.toPx() }
        // Rendered sharper than the screen so a zoomed page stays readable; never wider than 2000 px.
        val renderWidth = (widthPx * 1.5f).toInt().coerceIn(400, 2000)
        fun clamp(x: Float) = x.coerceIn(-widthPx * (scale - 1) / 2, widthPx * (scale - 1) / 2)
        LazyColumn(
            Modifier.fillMaxSize()
                .pointerInput(Unit) {
                    awaitEachGesture {
                        awaitFirstDown(requireUnconsumed = false)
                        do {
                            val event = awaitPointerEvent()
                            if (event.changes.count { it.pressed } >= 2) { // two fingers: zoom; one finger is left to scrolling
                                scale = (scale * event.calculateZoom()).coerceIn(1f, 4f)
                                shift = clamp(shift + event.calculatePan().x)
                                event.changes.forEach { it.consume() }
                            } else if (scale > 1f) shift = clamp(shift + event.calculatePan().x)
                        } while (event.changes.any { it.pressed })
                    }
                }
                .pointerInput(Unit) { detectTapGestures(onDoubleTap = { if (scale > 1f) { scale = 1f; shift = 0f } else scale = 2f }) }
                .graphicsLayer { scaleX = scale; scaleY = scale; translationX = shift; transformOrigin = TransformOrigin(0.5f, 0f) },
            contentPadding = PaddingValues(12.dp), verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            itemsIndexed(List(doc.count) { it }, key = { i, _ -> i }) { i, _ ->
                var bmp by remember { mutableStateOf(doc.cached(i, renderWidth)) }
                LaunchedEffect(i, renderWidth) { if (bmp == null) bmp = doc.page(i, renderWidth) }
                val label = "Page ${i + 1} of ${doc.count}, $name"
                val b = bmp
                if (b != null) Image(b.asImageBitmap(), label, Modifier.fillMaxWidth().aspectRatio(b.width.toFloat() / b.height).background(Color.White), contentScale = ContentScale.FillWidth)
                else Box(Modifier.fillMaxWidth().aspectRatio(doc.ratio(i)).background(Color.White).semantics { contentDescription = "Loading page ${i + 1}" })
            }
        }
    }
}

// ---- text ----------------------------------------------------------------------------------------------------------

/** A text file full screen: monospace, wrapped, selectable. */
@Composable
internal fun TextViewer(entry: VaultEntry, actions: FileActions, onClose: () -> Unit) {
    val c = Orbit.colors
    val context = LocalContext.current
    val vault = remember { NotesVault.get(context) }
    val files = remember { NotesFiles.get(context) }
    var tries by remember { mutableIntStateOf(0) }
    var load by remember { mutableStateOf<Load>(Load.Getting(0)) }
    var pieces by remember { mutableStateOf<List<String>?>(null) }
    LaunchedEffect(entry.path, tries) {
        load = Load.Getting(0)
        val l = files.copy(vault, entry, VaultFiles.TEXT_MAX) { n -> load = Load.Getting(n) }.load()
        if (l is Load.Ready) {
            val text = withContext(Dispatchers.IO) {
                runCatching {
                    when (val s = l.source) {
                        is NotesFiles.Source.Saved -> context.contentResolver.openInputStream(s.uri)?.use { it.readBytes() }
                        is NotesFiles.Source.Cached -> s.file.readBytes()
                        is NotesFiles.Source.Stream -> null
                    }
                }.getOrNull()
            }
            when {
                text == null -> load = Load.Failed("Couldn't read it.")
                text.size > VaultFiles.TEXT_MAX -> load = Load.TooBig(text.size.toLong())
                else -> { pieces = VaultFiles.pieces(VaultFiles.text(text)); load = l }
            }
        } else load = l
    }

    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        DialogBarIcons()
        Column(Modifier.fillMaxSize().background(c.bg)) {
            ViewerBar(entry.name, c.text, c.bg, actions, entry, onClose)
            Box(Modifier.weight(1f).fillMaxWidth()) {
                val p = pieces
                when (val l = load) {
                    is Load.Ready -> if (p != null) SelectionContainer {
                        LazyColumn(Modifier.fillMaxSize().navigationBarsPadding(), contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp)) {
                            itemsIndexed(p, key = { i, _ -> i }) { _, piece ->
                                Text(piece, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace, fontSize = 13.sp, lineHeight = 20.sp), color = c.text)
                            }
                        }
                    }
                    is Load.Getting -> Getting(entry, l, c.text, Modifier.align(Alignment.Center))
                    else -> Trouble(l, null, entry, actions, Modifier.align(Alignment.Center).padding(24.dp)) { tries++ }
                }
            }
        }
    }
}

// ---- anything else ---------------------------------------------------------------------------------------------------

/** A file Orbit doesn't show: its name, size and folder, and Download. */
@Composable
internal fun FileSheet(entry: VaultEntry, actions: FileActions, onDismiss: () -> Unit) {
    val c = Orbit.colors
    OrbitSheet(onDismiss, toast = null) {
        Column(Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 24.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(44.dp).clip(ButtonShape).background(c.raised), contentAlignment = Alignment.Center) { Glyph(R.drawable.ic_file, c.text, 22.dp) }
                Column(Modifier.weight(1f).padding(start = 14.dp)) {
                    Text(entry.name, style = MaterialTheme.typography.titleMedium, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.semantics { heading() })
                    Text(listOfNotNull(Format.bytes(entry.size), entry.parent.ifEmpty { null }).joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = c.muted)
                }
            }
            Spacer(Modifier.height(8.dp))
            Text("Orbithread can't show this kind of file.", style = MaterialTheme.typography.bodyMedium, color = c.muted)
            Spacer(Modifier.height(16.dp))
            PrimaryButton("Download", { onDismiss(); actions.save(entry) }, Modifier.fillMaxWidth(), icon = R.drawable.ic_download)
        }
    }
}
