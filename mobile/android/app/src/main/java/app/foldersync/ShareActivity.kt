package app.foldersync

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.widget.Toast
import foldersync.Foldersync
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * What other apps share with FolderSync (a chat app's files before they
 * expire, say): copied into the inbox ("Received files"), which goes to the
 * room's computers and stays on the phone too. No screen of its own: a
 * message says where the files went.
 */
class ShareActivity : Activity() {
  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)
    val uris = shared(intent)
    val text = if (uris.isEmpty()) intent.getStringExtra(Intent.EXTRA_TEXT) else null
    if (uris.isEmpty() && text.isNullOrEmpty()) {
      finish()
      return
    }
    Toast.makeText(this, t(R.string.share_saving), Toast.LENGTH_SHORT).show()
    val context = applicationContext
    CoroutineScope(Dispatchers.Main).launch {
      val message = withContext(Dispatchers.IO) {
        runCatching { save(context, uris, text) }.getOrElse { t(R.string.share_failed) }
      }
      Toast.makeText(context, message, Toast.LENGTH_LONG).show()
    }
    finish()
  }

  private fun shared(intent: Intent): List<Uri> {
    val list = when (intent.action) {
      Intent.ACTION_SEND -> listOfNotNull(
        if (Build.VERSION.SDK_INT >= 33) intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
        else @Suppress("DEPRECATION") intent.getParcelableExtra(Intent.EXTRA_STREAM),
      )
      Intent.ACTION_SEND_MULTIPLE ->
        (if (Build.VERSION.SDK_INT >= 33) intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java)
        else @Suppress("DEPRECATION") intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM)) ?: emptyList()
      else -> emptyList()
    }
    // Some apps give the files as clip data only.
    if (list.isNotEmpty()) return list
    val clip = intent.clipData ?: return emptyList()
    return (0 until clip.itemCount).mapNotNull { clip.getItemAt(it).uri }
  }

  companion object {
    /** Copies what was shared into the inbox; returns the message to show. */
    fun save(context: android.content.Context, uris: List<Uri>, text: String?): String {
      Core.open(context)
      if (Core.state().room.isEmpty()) return t(R.string.share_not_in_room)
      if (uris.isNotEmpty()) return Adding.add(context, uris, null, "")
      val name = t(R.string.inbox_name)
      val inbox = File(Foldersync.inbox(name))
      val copied = run {
        // Shared text (a link, a message): kept as a text file.
        val stamp = SimpleDateFormat("yyyy-MM-dd HHmmss", Locale.ROOT).format(Date())
        val target = File(Foldersync.inboxPlace(inbox.path, t(R.string.share_text_name, stamp)))
        val part = File(inbox, ".importing-" + System.nanoTime() + ".tmp")
        part.writeText(text.orEmpty())
        if (part.renameTo(target)) 1 else { part.delete(); 0 }
      }
      if (copied == 0) return t(R.string.share_failed)
      Backup.soon(context)
      // The sync sends them the next time it runs (now, if the network allows).
      return if (Core.state().connected.isEmpty()) t(R.string.added_later) else t(R.string.added)
    }
  }
}
