package app.foldersync

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.MultiFormatReader
import com.google.zxing.PlanarYUVLuminanceSource
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import java.nio.ByteBuffer
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Scans a room's QR code with the camera, on the device (no service): the
 * computer's FolderSync settings and the web version show one. [onCode] gets
 * the code's text once; [onCancel] closes the scanner.
 */
@Composable
fun RoomScanner(onCode: (String) -> Unit, onCancel: () -> Unit, withCode: Boolean = false) {
  val context = LocalContext.current
  var allowed by remember {
    mutableStateOf(ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED)
  }
  var refused by remember { mutableStateOf(false) }
  var problem by remember { mutableStateOf<String?>(null) }
  var typing by remember { mutableStateOf(false) }
  var code by remember { mutableStateOf("") }
  val scope = rememberCoroutineScope()
  val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
    allowed = granted
    refused = !granted
  }
  // A picture of the QR code (a screenshot someone sent): read from the picture.
  val picture = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
    if (uri != null) scope.launch {
      val text = withContext(Dispatchers.IO) { decodePicture(context, uri) }
      if (text != null) onCode(text) else problem = t(R.string.qr_not_found)
    }
  }
  LaunchedEffect(Unit) { if (!allowed) ask.launch(Manifest.permission.CAMERA) }
  Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
    when {
      allowed -> {
        Text(t(R.string.scan_aim))
        CameraPreview(onCode)
      }
      refused -> Text(t(R.string.scan_no_camera))
    }
    problem?.let { Text(it, color = MaterialTheme.colorScheme.error) }
    OutlinedButton(
      onClick = { problem = null; picture.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) },
      modifier = Modifier.fillMaxWidth().testTag("qr-from-photos"),
    ) { Text(t(R.string.qr_from_photos)) }
    if (withCode) {
      if (typing) {
        OutlinedTextField(
          value = code, onValueChange = { code = it }, label = { Text(t(R.string.connect_code)) }, singleLine = true,
          keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false),
          modifier = Modifier.fillMaxWidth().testTag("scanner-code"),
        )
        Button(onClick = { onCode(code.trim()) }, enabled = code.isNotBlank(), modifier = Modifier.testTag("scanner-join")) {
          Text(t(R.string.connect))
        }
      } else {
        TextButton(onClick = { typing = true }, modifier = Modifier.testTag("scanner-enter-code")) { Text(t(R.string.enter_code)) }
      }
    }
    TextButton(onClick = onCancel, modifier = Modifier.testTag("scan-cancel")) { Text(t(if (withCode) R.string.cancel else R.string.scan_cancel)) }
  }
}

/** The QR code in a picture (scaled down to a size the reader handles quickly), or null. */
private fun decodePicture(context: Context, uri: Uri): String? = runCatching {
  val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
  context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
  var sample = 1
  while (maxOf(bounds.outWidth, bounds.outHeight) / sample > 2000) sample *= 2
  val bitmap = context.contentResolver.openInputStream(uri)?.use {
    BitmapFactory.decodeStream(it, null, BitmapFactory.Options().apply { inSampleSize = sample })
  } ?: return null
  val pixels = IntArray(bitmap.width * bitmap.height)
  bitmap.getPixels(pixels, 0, bitmap.width, 0, 0, bitmap.width, bitmap.height)
  val reader = qrReader()
  try {
    reader.decodeWithState(BinaryBitmap(HybridBinarizer(RGBLuminanceSource(bitmap.width, bitmap.height, pixels)))).text
  } catch (_: Exception) {
    null
  } finally {
    reader.reset()
  }
}.getOrNull()

@Composable
private fun CameraPreview(onCode: (String) -> Unit) {
  val context = LocalContext.current
  val lifecycle = LocalLifecycleOwner.current
  val done = remember { AtomicBoolean(false) }
  val analyzer = remember { Executors.newSingleThreadExecutor() }
  // The picture is larger than its square: cut to it (a texture can be, a surface
  // cannot), or it covers the text above and the button below.
  val preview = remember { PreviewView(context).apply { implementationMode = PreviewView.ImplementationMode.COMPATIBLE } }
  DisposableEffect(lifecycle) {
    val future = ProcessCameraProvider.getInstance(context)
    future.addListener({
      val provider = future.get()
      val shown = Preview.Builder().build().also { it.surfaceProvider = preview.surfaceProvider }
      val analysis = ImageAnalysis.Builder()
        .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
        .build()
      val reader = qrReader()
      analysis.setAnalyzer(analyzer) { image ->
        val text = decode(reader, image)
        image.close()
        if (text != null && done.compareAndSet(false, true)) {
          ContextCompat.getMainExecutor(context).execute { onCode(text) }
        }
      }
      runCatching {
        provider.unbindAll()
        provider.bindToLifecycle(lifecycle, CameraSelector.DEFAULT_BACK_CAMERA, shown, analysis)
      }
    }, ContextCompat.getMainExecutor(context))
    onDispose {
      runCatching { future.get().unbindAll() }
      analyzer.shutdown()
    }
  }
  AndroidView({ preview }, Modifier.fillMaxWidth().aspectRatio(1f).clipToBounds().testTag("scanner"))
}

/** The QR code in a camera frame's brightness (its Y plane), or null. */
private fun decode(reader: MultiFormatReader, image: ImageProxy): String? {
  val plane = image.planes[0]
  return decodeLuminance(reader, plane.buffer, plane.rowStride, image.width, image.height)
}

/** A QR code reader as the scanner sets it up: QR codes only, trying harder. */
internal fun qrReader(): MultiFormatReader = MultiFormatReader().apply {
  setHints(mapOf(DecodeHintType.POSSIBLE_FORMATS to listOf(BarcodeFormat.QR_CODE), DecodeHintType.TRY_HARDER to true))
}

/**
 * The QR code in a picture's brightness, one byte a pixel, rows rowStride
 * bytes apart (a camera's rows are often longer than the picture), or null.
 */
internal fun decodeLuminance(reader: MultiFormatReader, buffer: ByteBuffer, rowStride: Int, width: Int, height: Int): String? {
  val luminance = ByteArray(width * height)
  for (y in 0 until height) {
    buffer.position(y * rowStride)
    buffer.get(luminance, y * width, width)
  }
  return try {
    reader.decodeWithState(BinaryBitmap(HybridBinarizer(PlanarYUVLuminanceSource(luminance, width, height, 0, 0, width, height, false)))).text
  } catch (_: Exception) {
    null
  } finally {
    reader.reset()
  }
}
