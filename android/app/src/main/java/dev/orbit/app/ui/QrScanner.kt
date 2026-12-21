// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.app.ui

import android.util.Size
import androidx.camera.core.Camera
import androidx.camera.core.CameraSelector
import androidx.camera.core.CameraState
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.core.resolutionselector.ResolutionSelector
import androidx.camera.core.resolutionselector.ResolutionStrategy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.core.content.ContextCompat
import androidx.lifecycle.Observer
import androidx.lifecycle.compose.LocalLifecycleOwner
import dev.orbit.app.R
import dev.orbit.app.medialink.PcMedia
import dev.orbit.shared.MediaLinks
import java.util.concurrent.Executors
import kotlinx.coroutines.delay

/**
 * Orbit's own scanner for pairing QR codes, full screen over whatever opened it: CameraX for the preview and frames,
 * ZXing ([QrDecode]) for decoding, nothing from Google Play services. The first code [accept] takes closes it and goes
 * to [onCode]; any other QR code says so and scanning goes on. Close and Back are silent ([onClose]). The caller asks
 * for the camera first (MainActivity).
 */
@Composable
fun QrScannerDialog(accept: (String) -> Boolean, onCode: (String) -> Unit, onClose: () -> Unit) {
    Dialog(onClose, DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        QrScanner(accept, onCode, onClose)
    }
}

@Composable
private fun QrScanner(accept: (String) -> Boolean, onCode: (String) -> Unit, onClose: () -> Unit) {
    val context = LocalContext.current
    val lifecycle = LocalLifecycleOwner.current
    val acceptNow by rememberUpdatedState(accept)
    val onCodeNow by rememberUpdatedState(onCode)
    var camera by remember { mutableStateOf<Camera?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var torch by remember { mutableStateOf(false) }
    // Last time a QR code that isn't Orbit's was in view: its hint stays while it is.
    var otherCodeAt by remember { mutableLongStateOf(0L) }
    var otherCode by remember { mutableStateOf(false) }
    val preview = remember {
        PreviewView(context).apply {
            implementationMode = PreviewView.ImplementationMode.COMPATIBLE // a TextureView: drawn inside the dialog's window
            scaleType = PreviewView.ScaleType.FILL_CENTER
        }
    }

    DisposableEffect(lifecycle) {
        val main = ContextCompat.getMainExecutor(context)
        val worker = Executors.newSingleThreadExecutor()
        var disposed = false
        var bound: ProcessCameraProvider? = null
        var stateSource: Camera? = null
        val stateObserver = Observer<CameraState> { st ->
            val e = st.error
            error = when {
                e != null -> cameraError(e.code)
                st.type == CameraState.Type.OPEN -> null // opened after all (the other app let go)
                else -> error
            }
        }
        val useCasePreview = Preview.Builder().build().also { it.surfaceProvider = preview.surfaceProvider }
        // Keep only the newest frame: a decode never queues behind older ones. 1280×720 reads a code on a PC screen from
        // arm's length without making each decode slow.
        val analysis = ImageAnalysis.Builder()
            .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
            .setResolutionSelector(
                ResolutionSelector.Builder().setResolutionStrategy(
                    ResolutionStrategy(Size(1280, 720), ResolutionStrategy.FALLBACK_RULE_CLOSEST_HIGHER_THEN_LOWER),
                ).build(),
            )
            .build()
        val analyzer = QrAnalyzer { text ->
            main.execute {
                if (disposed) return@execute
                if (acceptNow(text)) {
                    disposed = true
                    analysis.clearAnalyzer()
                    onCodeNow(text)
                } else {
                    val now = System.currentTimeMillis()
                    if (now - otherCodeAt > 500) otherCodeAt = now
                }
            }
        }
        analysis.setAnalyzer(worker, analyzer)
        val future = ProcessCameraProvider.getInstance(context)
        future.addListener({
            if (disposed) return@addListener
            val provider = runCatching { future.get() }.getOrNull() ?: run { error = CANT_OPEN; return@addListener }
            bound = provider
            try {
                if (!provider.hasCamera(CameraSelector.DEFAULT_BACK_CAMERA)) { error = "This phone has no camera on the back."; return@addListener }
                val cam = provider.bindToLifecycle(lifecycle, CameraSelector.DEFAULT_BACK_CAMERA, useCasePreview, analysis)
                cam.cameraInfo.cameraState.observe(lifecycle, stateObserver)
                stateSource = cam
                camera = cam
            } catch (_: Exception) {
                error = CANT_OPEN
            }
        }, main)
        onDispose {
            disposed = true
            analyzer.stop()
            analysis.clearAnalyzer()
            stateSource?.cameraInfo?.cameraState?.removeObserver(stateObserver)
            runCatching { bound?.unbind(useCasePreview, analysis) } // also turns the torch off
            worker.shutdown()
            camera = null
        }
    }
    LaunchedEffect(otherCodeAt) {
        if (otherCodeAt == 0L) return@LaunchedEffect
        otherCode = true
        delay(1500)
        otherCode = false
    }
    DisposableEffect(camera) {
        val cam = camera ?: return@DisposableEffect onDispose {}
        val torchObserver = Observer<Int> { torch = it == androidx.camera.core.TorchState.ON }
        cam.cameraInfo.torchState.observe(lifecycle, torchObserver)
        onDispose { cam.cameraInfo.torchState.removeObserver(torchObserver) }
    }

    val c = Orbit.colors
    Box(Modifier.fillMaxSize().background(Color.Black)) {
        AndroidView({ preview }, Modifier.fillMaxSize())
        // Keeps Close, the title and the status bar readable over a bright picture.
        Box(Modifier.fillMaxWidth().background(Brush.verticalGradient(listOf(Color.Black.copy(alpha = 0.6f), Color.Transparent)))
            .statusBarsPadding().height(88.dp))
        Column(Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding()) {
            Row(Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                IconBtn(R.drawable.ic_close, "Close", onClose, tint = Color.White)
                Text("Scan pairing code", style = MaterialTheme.typography.titleLarge, color = Color.White,
                    modifier = Modifier.weight(1f).semantics { heading() })
                val cam = camera
                if (cam != null && error == null && cam.cameraInfo.hasFlashUnit()) {
                    IconBtn(R.drawable.ic_flashlight, if (torch) "Turn off the flashlight" else "Turn on the flashlight",
                        { cam.cameraControl.enableTorch(!torch) }, tint = if (torch) c.accent else Color.White)
                }
            }
            Column(Modifier.weight(1f).fillMaxWidth().padding(horizontal = 32.dp), verticalArrangement = Arrangement.Center,
                horizontalAlignment = Alignment.CenterHorizontally) {
                val msg = error
                if (msg != null) {
                    Text(msg, style = MaterialTheme.typography.bodyLarge, color = Color.White, textAlign = TextAlign.Center,
                        modifier = Modifier.background(Color.Black.copy(alpha = 0.6f), CardShape).padding(16.dp))
                } else {
                    // The framing hint: where to hold the code (any spot in view works).
                    Box(Modifier.size(240.dp).border(2.dp, Color.White.copy(alpha = 0.85f), RoundedCornerShape(24.dp)))
                    Spacer(Modifier.height(20.dp))
                    Text(
                        if (otherCode) "That's not an Orbithread pairing code" else "Point the camera at the code in Orbithread on your PC",
                        style = MaterialTheme.typography.bodyLarge, color = Color.White, textAlign = TextAlign.Center,
                        modifier = Modifier.background(Color.Black.copy(alpha = 0.45f), PillShape).padding(horizontal = 14.dp, vertical = 8.dp),
                    )
                }
            }
        }
    }
}

private const val CANT_OPEN = "Can't open the camera. Close this and try again."

/** Why the camera didn't open, in words (CameraState error codes). */
private fun cameraError(code: Int): String = when (code) {
    CameraState.ERROR_CAMERA_IN_USE, CameraState.ERROR_MAX_CAMERAS_IN_USE ->
        PcMedia.running.value[MediaLinks.CAMERA]?.let { "The camera is in use as ${it.pcName}'s camera. Stop that first, then scan." }
            ?: "Another app is using the camera. Close it, then scan."
    CameraState.ERROR_CAMERA_DISABLED -> "The camera is turned off on this phone."
    CameraState.ERROR_DO_NOT_DISTURB_MODE_ENABLED -> "The camera can't open while Do Not Disturb is on."
    else -> CANT_OPEN
}

/**
 * Reads each frame's luminance plane with [QrDecode] on the analysis thread and hands every QR text it finds to
 * [onText]. The Y plane of a YUV_420_888 frame has one byte per pixel, but its rows can be longer than the width.
 */
private class QrAnalyzer(private val onText: (String) -> Unit) : ImageAnalysis.Analyzer {
    @Volatile private var stopped = false
    private var buf = ByteArray(0)

    fun stop() { stopped = true }

    override fun analyze(image: ImageProxy) {
        image.use {
            if (stopped) return
            val plane = it.planes[0]
            val stride = plane.rowStride
            val data = plane.buffer.duplicate().apply { rewind() }
            val size = minOf(data.remaining(), stride * it.height)
            if (buf.size < size) buf = ByteArray(size)
            data.get(buf, 0, size)
            QrDecode.decode(buf, it.width, it.height, stride)?.takeIf { t -> t.isNotBlank() && !stopped }?.let(onText)
        }
    }
}
