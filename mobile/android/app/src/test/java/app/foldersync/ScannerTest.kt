package app.foldersync

import java.awt.RenderingHints
import java.awt.image.BufferedImage
import java.nio.ByteBuffer
import javax.imageio.ImageIO
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * The scanner reads the QR code the computer's FolderSync shows (room-qr.png,
 * the logo in its middle; written by internal/app's TestPhoneQRCode) from a
 * camera-like frame: smaller than on screen, off-centre, on a grey
 * background, rows longer than the picture.
 */
class ScannerTest {
  private val link = Regex("https://example\\.test/foldersync/app/[a-z0-9]{12}")

  @Test
  fun readsTheRoomCodeFromACameraFrame() {
    val code = ImageIO.read(javaClass.getResourceAsStream("/room-qr.png")!!)
    for (side in listOf(code.width, code.width / 2, code.width / 3)) {
      val text = scan(frame(code, side))
      assertTrue("side $side: $text", text != null && link.matches(text))
    }
  }

  @Test
  fun aFrameWithoutACodeIsNothing() {
    assertEquals(null, scan(BufferedImage(640, 480, BufferedImage.TYPE_BYTE_GRAY)))
  }

  /** The code, side pixels wide, in a 640×480 grey frame. */
  private fun frame(code: BufferedImage, side: Int): BufferedImage {
    val frame = BufferedImage(640, 480, BufferedImage.TYPE_BYTE_GRAY)
    val g = frame.createGraphics()
    g.color = java.awt.Color(128, 128, 128)
    g.fillRect(0, 0, 640, 480)
    g.setRenderingHint(RenderingHints.KEY_INTERPOLATION, RenderingHints.VALUE_INTERPOLATION_BILINEAR)
    g.drawImage(code, 40, 30, side, side, null)
    g.dispose()
    return frame
  }

  /** What decodeLuminance finds in frame, its rows padded as a camera's are. */
  private fun scan(frame: BufferedImage): String? {
    val stride = frame.width + 64
    val bytes = ByteArray(stride * frame.height)
    val raster = frame.raster
    for (y in 0 until frame.height) {
      for (x in 0 until frame.width) bytes[y * stride + x] = raster.getSample(x, y, 0).toByte()
    }
    return decodeLuminance(qrReader(), ByteBuffer.wrap(bytes), stride, frame.width, frame.height)
  }
}
