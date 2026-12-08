package app.foldersync

import android.content.ContentUris
import android.content.Context
import android.net.Uri
import android.provider.MediaStore
import android.provider.OpenableColumns
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale

/** A room folder this phone keeps chosen files of (foldersync.keptFolder). */
data class KeptFolder(
  val id: String, val name: String, val path: String,
  val files: Int, val pending: Int, val incoming: Int,
) {
  companion object {
    fun parse(json: JSONObject) = KeptFolder(
      json.optString("id"), json.optString("name"), json.optString("path"),
      json.optInt("files"), json.optInt("pending"), json.optInt("incoming"),
    )
  }
}

/** A folder of the room (foldersync.RoomFolders). */
data class RoomFolder(
  val id: String, val name: String, val devices: List<String>,
  val held: Boolean, val whole: Boolean, val chosen: Int, val path: String,
) {
  companion object {
    fun parse(text: String): List<RoomFolder> {
      val list = JSONArray(text)
      return List(list.length()) {
        val json = list.getJSONObject(it)
        val devices = json.optJSONArray("devices")
        RoomFolder(
          json.optString("id"), json.optString("name"),
          List(devices?.length() ?: 0) { i -> devices!!.getString(i) },
          json.optBoolean("held"), json.optBoolean("whole"), json.optInt("chosen"), json.optString("path"),
        )
      }
    }
  }
}

/** One level of a room folder as the computers have it (foldersync.Browse). */
data class BrowseView(
  val ready: Boolean = false, val online: Boolean = false, val held: Boolean = false, val whole: Boolean = false,
  val items: List<BrowseItem> = emptyList(),
) {
  companion object {
    fun parse(text: String): BrowseView {
      val json = JSONObject(text)
      val items = json.optJSONArray("items")
      return BrowseView(
        json.optBoolean("ready"), json.optBoolean("online"), json.optBoolean("held"), json.optBoolean("whole"),
        List(items?.length() ?: 0) {
          val item = items!!.getJSONObject(it)
          BrowseItem(
            item.optString("name"), item.optString("path"), item.optBoolean("dir"), item.optLong("size"),
            item.optInt("files"), item.optString("chosen", "none"), item.optBoolean("here"),
          )
        },
      )
    }
  }
}

data class BrowseItem(
  val name: String, val path: String, val dir: Boolean, val size: Long,
  val files: Int, val chosen: String, val here: Boolean,
)

/**
 * Photos and videos the user picked to send (instead of all of them): each
 * is copied into the picked folder as year/month/its name, sent to the
 * computers as a folder of its own ("<phone> 選取的相片"), and its copy
 * deleted once a computer has it (Core.delivered).
 */
object Picked {
  fun folder(context: Context) = File(context.filesDir, "picked")

  /** Copies the picked items in; returns how many could be. */
  fun add(context: Context, uris: List<Uri>): Int {
    val root = folder(context)
    var copied = 0
    for (uri in uris) {
      runCatching {
        var name = "photo"
        var taken = 0L
        context.contentResolver.query(uri, null, null, null, null)?.use { cursor ->
          if (cursor.moveToFirst()) {
            cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME).takeIf { it >= 0 }?.let { name = cursor.getString(it) ?: name }
            // The picker's columns (Android 13 and later) or the media store's.
            for (column in listOf("date_taken_ms", "datetaken")) {
              val index = cursor.getColumnIndex(column)
              if (index >= 0 && !cursor.isNull(index)) {
                taken = cursor.getLong(index)
                break
              }
            }
          }
        }
        if (taken <= 0) taken = System.currentTimeMillis()
        // The picker names items by number: the photo's own name if the app
        // may read it, or one after when it was taken.
        if (Regex("""\d+(\.\w+)?""").matches(name)) {
          name = libraryName(context, uri) ?: dated(context, uri, name, taken)
        }
        val month = SimpleDateFormat("yyyy/MM", Locale.ROOT).format(Date(taken))
        val target = unique(File(root, month), clean(name))
        target.parentFile?.mkdirs()
        val part = File(root, ".incoming-" + System.nanoTime())
        part.parentFile?.mkdirs()
        context.contentResolver.openInputStream(uri)?.use { input -> part.outputStream().use { input.copyTo(it) } }
          ?: error("unreadable")
        part.setLastModified(taken)
        if (!part.renameTo(target)) {
          part.delete()
          error("not moved")
        }
        copied++
      }
    }
    return copied
  }

  /** Deletes the copies a computer now has (others the sync lists are not ours). */
  fun cleanup(context: Context) {
    val root = folder(context).canonicalPath + File.separator
    for (path in Core.delivered()) {
      val file = File(path)
      if (runCatching { file.canonicalPath.startsWith(root) }.getOrDefault(false)) {
        file.delete()
        var parent = file.parentFile
        while (parent != null && parent.canonicalPath + File.separator != root && parent.list()?.isEmpty() == true) {
          parent.delete()
          parent = parent.parentFile
        }
      }
    }
  }

  /** Copies still waiting for a computer. */
  fun waiting(context: Context): Int =
    folder(context).walkTopDown().onEnter { !it.name.startsWith(".") || it == folder(context) }
      .count { it.isFile && !it.name.startsWith(".") }

  /** The name in the phone's library of a picked item (with the permission to read it). */
  private fun libraryName(context: Context, uri: Uri): String? {
    val id = runCatching { ContentUris.parseId(uri) }.getOrNull()?.takeIf { it > 0 } ?: return null
    for (collection in listOf(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, MediaStore.Video.Media.EXTERNAL_CONTENT_URI)) {
      val name = runCatching {
        context.contentResolver.query(ContentUris.withAppendedId(collection, id),
          arrayOf(MediaStore.MediaColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
          if (cursor.moveToFirst()) cursor.getString(0) else null
        }
      }.getOrNull()
      if (!name.isNullOrBlank()) return name
    }
    return null
  }

  /** IMG_20260822_063912.jpg (VID_ for a video), from when it was taken. */
  private fun dated(context: Context, uri: Uri, name: String, taken: Long): String {
    val video = context.contentResolver.getType(uri)?.startsWith("video/") == true
    val ext = name.substringAfterLast('.', "").let { if (it.isEmpty()) if (video) "mp4" else "jpg" else it }
    return (if (video) "VID_" else "IMG_") + SimpleDateFormat("yyyyMMdd_HHmmss", Locale.ROOT).format(Date(taken)) + "." + ext
  }

  private fun clean(name: String): String {
    val cleaned = name.map { if (it < ' ' || it in "/\\:*?\"<>|") '_' else it }.joinToString("").trimStart('.').trim()
    return cleaned.ifEmpty { "photo" }
  }

  private fun unique(dir: File, name: String): File {
    val dot = name.lastIndexOf('.')
    val base = if (dot > 0) name.substring(0, dot) else name
    val ext = if (dot > 0) name.substring(dot) else ""
    var file = File(dir, name)
    var n = 2
    while (file.exists()) {
      file = File(dir, "$base ($n)$ext")
      n++
    }
    return file
  }
}

/** The kept files on the phone (the file manager's own operations). */
object LocalFiles {
  /** A folder's visible entries: folders first, then files, by name. */
  fun list(dir: File): List<File> =
    (dir.listFiles() ?: emptyArray()).filter { !it.name.startsWith(".") }
      .sortedWith(compareBy<File>({ !it.isDirectory }, { it.name.lowercase() }))

  /** A name another device could write too (no path separators, not hidden). */
  fun validName(name: String) =
    name.isNotBlank() && name.trim() == name && !name.startsWith(".") && name.none { it < ' ' || it in "/\\:*?\"<>|" }

  /** Copies documents the user picked into dir; returns how many were. */
  fun importInto(context: Context, dir: File, uris: List<Uri>): Int {
    var copied = 0
    for (uri in uris) {
      runCatching {
        var name = "file"
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
          if (cursor.moveToFirst()) name = cursor.getString(0) ?: name
        }
        name = name.map { if (it < ' ' || it in "/\\:*?\"<>|") '_' else it }.joinToString("").trimStart('.').ifEmpty { "file" }
        var target = File(dir, name)
        var n = 2
        while (target.exists()) {
          val dot = name.lastIndexOf('.')
          target = File(dir, if (dot > 0) "${name.substring(0, dot)} ($n)${name.substring(dot)}" else "$name ($n)")
          n++
        }
        // Written beside it under a hidden name, then renamed: the sync never sees half a file.
        val part = File(dir, ".importing-" + System.nanoTime() + ".tmp")
        context.contentResolver.openInputStream(uri)?.use { input -> part.outputStream().use { input.copyTo(it) } }
          ?: error("unreadable")
        if (!part.renameTo(target)) {
          part.delete()
          error("not moved")
        }
        copied++
      }
    }
    return copied
  }
}
