// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.deck

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.graphics.drawable.Animatable
import android.graphics.drawable.AnimatedImageDrawable
import android.graphics.drawable.BitmapDrawable
import android.graphics.drawable.Drawable
import android.net.Uri
import android.os.Build
import android.view.View
import android.widget.ImageView
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.viewinterop.AndroidView
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException

/**
 * The pictures on the deck's keys and the way to change them: which key's sheet is open, and the trip to Android's
 * photo picker and back. It lives above the deck, because the phone may be upright again when the picker returns.
 */
@Stable
class DeckPictures internal constructor(private val context: Context, private val scope: CoroutineScope, private val store: KeyPictures) {
    /** What is on which key: a loop's id or a file's name ([KeyPictures]). */
    var choices by mutableStateOf(emptyMap<String, String>())
        internal set
    /** The pencil was pressed: the next key pressed opens its sheet instead of running. */
    var editing by mutableStateOf(false)
    var sheetFor by mutableStateOf<String?>(null)
        private set
    var problem by mutableStateOf<String?>(null)
        private set
    var copying by mutableStateOf(false)
        private set
    internal var onChoice: (String, String?) -> Unit = { _, _ -> }
    internal var openPicker: (String) -> Unit = {}

    fun open(key: String) { problem = null; editing = false; sheetFor = key }
    fun close() { sheetFor = null; editing = false; problem = null }

    /** Puts a loop on [key], or takes whatever is there off (null). */
    fun choose(key: String, loop: PixelLoops.Loop?) {
        onChoice(key, loop?.id)
        scope.launch(Dispatchers.IO) { store.forgetOthers(key) }
        close()
    }

    fun pick(key: String) { problem = null; openPicker(key) }

    fun file(name: String?): File? = name?.let(store::file)

    internal fun picked(key: String, uri: Uri) {
        copying = true
        scope.launch {
            val r = withContext(Dispatchers.IO) {
                val input = runCatching { context.contentResolver.openInputStream(uri) }.getOrNull() ?: return@withContext PictureResult.Refused(KeyPictures.BROKEN)
                // A cloud photo that stops arriving, or an app that takes its permission back half way, ends here too.
                runCatching { input.use { store.save(key, it) { f -> decodePicture(f, 64, 64) != null } } }.getOrElse { PictureResult.Refused(KeyPictures.BROKEN) }
            }
            copying = false
            when (r) {
                is PictureResult.Refused -> { sheetFor = key; problem = r.why }
                is PictureResult.Saved -> {
                    onChoice(key, r.name)
                    withContext(Dispatchers.IO) { store.forgetOthers(key, keep = r.name) }
                    close()
                }
            }
        }
    }

    internal suspend fun sweep() { val used = choices.values.toSet(); withContext(Dispatchers.IO) { store.sweep(used) } }
}

/** [choices] as the settings have them (once [loaded]); [onChoice] stores a change. */
@Composable
fun rememberDeckPictures(choices: Map<String, String>, loaded: Boolean, onChoice: (String, String?) -> Unit): DeckPictures {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val pictures = remember { DeckPictures(context.applicationContext, scope, KeyPictures(File(context.filesDir, "keys"))) }
    // Kept over the picker, also when Android needed the launcher's memory meanwhile.
    var pickFor by rememberSaveable { mutableStateOf<String?>(null) }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        val key = pickFor
        pickFor = null
        if (key != null && uri != null) pictures.picked(key, uri)
    }
    SideEffect {
        pictures.choices = choices
        pictures.onChoice = onChoice
        pictures.openPicker = { key ->
            pickFor = key
            runCatching { picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) }.onFailure { pickFor = null }
        }
    }
    LaunchedEffect(loaded) { if (loaded) { pictures.choices = choices; pictures.sweep() } }
    return pictures
}

/** Larger than this in pixels isn't decoded: a small file can still unpack into all of the phone's memory. */
private const val MAX_STILL = 64_000_000L
/** An animated picture keeps whole frames in memory while it plays. */
private const val MAX_ANIMATED = 4_200_000L

/** [file] no larger than needed to cover [w] × [h] pixels; moving when it is a GIF or animated WebP (Android 9 and later). Null when it can't be drawn. */
internal fun decodePicture(file: File, w: Int, h: Int): Drawable? = runCatching {
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
        ImageDecoder.decodeDrawable(ImageDecoder.createSource(file)) { decoder, info, _ ->
            val (iw, ih) = info.size.width to info.size.height
            if (iw.toLong() * ih > if (info.isAnimated) MAX_ANIMATED else MAX_STILL) throw IOException("too many pixels")
            val scale = maxOf(w.toFloat() / iw, h.toFloat() / ih)
            if (scale < 1f) decoder.setTargetSize((iw * scale).toInt().coerceAtLeast(1), (ih * scale).toInt().coerceAtLeast(1))
        }.also { if (it is AnimatedImageDrawable) it.repeatCount = AnimatedImageDrawable.REPEAT_INFINITE }
    } else {
        val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, o)
        if (o.outWidth <= 0 || o.outHeight <= 0 || o.outWidth.toLong() * o.outHeight > MAX_STILL) return@runCatching null
        o.inSampleSize = 1
        while (o.outWidth / (o.inSampleSize * 2) >= w && o.outHeight / (o.inSampleSize * 2) >= h) o.inSampleSize *= 2
        o.inJustDecodeBounds = false
        BitmapFactory.decodeFile(file.path, o)?.let { BitmapDrawable(null, it) }
    }
}.getOrNull()

/** [file] decoded for a key of [w] × [h] pixels, off the main thread; null until then, and when it can't be. */
@Composable
internal fun rememberPicture(file: File?, w: Int, h: Int): Drawable? = produceState<Drawable?>(null, file, w, h) {
    value = null
    if (file != null && w > 0 && h > 0) value = withContext(Dispatchers.IO) { decodePicture(file, w, h) }
}.value

/** [drawable] filling its place, cut at the sides. It moves only while [moving]. */
@Composable
internal fun PictureView(drawable: Drawable, moving: Boolean, modifier: Modifier = Modifier) {
    AndroidView(
        factory = { ImageView(it).apply { scaleType = ImageView.ScaleType.CENTER_CROP; importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO } },
        update = { if (it.drawable !== drawable) it.setImageDrawable(drawable) }, modifier = modifier,
    )
    DisposableEffect(drawable, moving) {
        val a = drawable as? Animatable
        if (moving) a?.start() else a?.stop()
        onDispose { a?.stop() }
    }
}

/** A pixel loop on a [w] × [h] grid, blown up without smoothing. Only drawing reads [frame], so a frame recomposes nothing. */
@Composable
internal fun PixelPicture(w: Int, h: Int, frame: () -> Int, modifier: Modifier = Modifier, draw: (PixelGrid, Int) -> Unit) {
    val grid = remember(w, h) { PixelGrid(w, h) }
    val bitmap = remember(w, h) { Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888) }
    val image = remember(bitmap) { bitmap.asImageBitmap() }
    Canvas(modifier) {
        draw(grid, frame())
        bitmap.setPixels(grid.px, 0, w, 0, 0, w, h)
        drawImage(image, dstSize = IntSize(size.width.toInt(), size.height.toInt()), filterQuality = FilterQuality.None)
    }
}
