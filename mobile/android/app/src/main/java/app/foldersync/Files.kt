package app.foldersync

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import foldersync.Foldersync
import org.json.JSONObject
import java.io.File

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

/** The first screen (foldersync.Home). */
data class HomeView(
  val room: String = "",
  val computers: List<String> = emptyList(),
  /** No computer connected yet, but one may be on its way. */
  val connecting: Boolean = false,
  val folders: List<HomeFolder> = emptyList(),
  val photosOn: Boolean = false,
  val photosWaiting: Int = 0,
) {
  companion object {
    fun parse(text: String): HomeView {
      val json = JSONObject(text)
      val computers = json.optJSONArray("computers")
      val folders = json.optJSONArray("folders")
      val photos = json.optJSONObject("photos")
      return HomeView(
        room = json.optString("room"),
        computers = List(computers?.length() ?: 0) { computers!!.getString(it) },
        connecting = json.optBoolean("connecting"),
        folders = List(folders?.length() ?: 0) { HomeFolder.parse(folders!!.getJSONObject(it)) },
        photosOn = photos?.optBoolean("on") ?: false,
        photosWaiting = photos?.optInt("waiting") ?: 0,
      )
    }
  }
}

/** A folder of the first screen: the computers' ("computer") or the phone's own ("phone"). */
data class HomeFolder(
  val id: String, val name: String, val kind: String,
  val online: Boolean, val kept: String, val pending: Int,
) {
  val phone: Boolean get() = kind == "phone"

  companion object {
    fun parse(json: JSONObject) = HomeFolder(
      json.optString("id"), json.optString("name"), json.optString("kind", "computer"),
      json.optBoolean("online"), json.optString("kept", "none"), json.optInt("pending"),
    )
  }
}

/** One level of a folder (foldersync.List). */
data class FolderList(
  val known: Boolean = false,
  val online: Boolean = false,
  val kept: String = "none",
  val items: List<FolderItem> = emptyList(),
) {
  companion object {
    fun parse(text: String): FolderList {
      val json = JSONObject(text)
      val items = json.optJSONArray("items")
      return FolderList(
        json.optBoolean("known"), json.optBoolean("online"), json.optString("kept", "none"),
        List(items?.length() ?: 0) { FolderItem.parse(items!!.getJSONObject(it)) },
      )
    }
  }
}

data class FolderItem(
  val name: String, val path: String, val dir: Boolean, val size: Long, val files: Int, val mtime: Long,
  /** "all" (kept on the phone), "some" (a folder of which some is) or "none". */
  val kept: String,
  /** The file on the phone, to open. */
  val local: String,
  val loading: Boolean, val done: Long, val total: Long,
  /** On the phone, not yet on a computer. */
  val uploading: Boolean,
  /** A thumbnail a computer made. */
  val thumb: String,
) {
  companion object {
    fun parse(json: JSONObject) = FolderItem(
      json.optString("name"), json.optString("path"), json.optBoolean("dir"), json.optLong("size"), json.optInt("files"),
      json.optLong("mtime"), json.optString("kept", "none"), json.optString("local"), json.optBoolean("loading"),
      json.optLong("done"), json.optLong("total"), json.optBoolean("uploading"), json.optString("thumb"),
    )
  }
}

/** Fetch's answer. */
data class Fetched(val local: String, val loading: Boolean, val done: Long, val total: Long, val error: String) {
  companion object {
    fun parse(text: String): Fetched {
      val json = JSONObject(text)
      return Fetched(json.optString("local"), json.optBoolean("loading"), json.optLong("done"), json.optLong("total"), json.optString("error"))
    }
  }
}

/** Files the user adds: copied into a folder of the first screen, for the computers. */
object Adding {
  /**
   * Copies [uris] into a folder (dir in it), or the phone's own (folderId
   * null); returns the message to show. On [Core.serial].
   */
  fun add(context: Context, uris: List<Uri>, folderId: String?, dir: String): String {
    Core.open(context)
    if (Core.state().room.isEmpty()) return t(R.string.share_not_in_room)
    var copied = 0
    var problem: String? = null
    val inbox = if (folderId == null) File(Foldersync.inbox(t(R.string.inbox_name))) else null
    for (uri in uris) {
      runCatching {
        val name = displayName(context, uri)
        val target = File(
          if (inbox != null) Foldersync.inboxPlace(inbox.path, name) else Foldersync.place(folderId, dir, name),
        )
        target.parentFile?.mkdirs()
        // Written beside it under a hidden name, then renamed: the sync never sees half a file.
        val part = File(target.parentFile, ".importing-" + System.nanoTime() + ".tmp")
        context.contentResolver.openInputStream(uri)?.use { input -> part.outputStream().use { input.copyTo(it) } }
          ?: error(t(R.string.share_failed))
        if (!part.renameTo(target)) {
          part.delete()
          error(t(R.string.share_failed))
        }
        copied++
      }.onFailure { problem = it.message }
    }
    if (copied == 0) return problem ?: t(R.string.share_failed)
    Backup.soon(context)
    return if (Core.state().connected.isEmpty()) t(R.string.added_later) else t(R.string.added)
  }

  private fun displayName(context: Context, uri: Uri): String {
    var name = "file"
    runCatching {
      context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
        if (cursor.moveToFirst()) name = cursor.getString(0) ?: name
      }
    }
    return name.map { if (it < ' ' || it in "/\\:*?\"<>|") '_' else it }.joinToString("").trimStart('.').ifEmpty { "file" }
  }
}

/** The kept files on the phone (shared text, files shared from other apps). */
object LocalFiles {
  /** A folder's visible entries: folders first, then files, by name. */
  fun list(dir: File): List<File> =
    (dir.listFiles() ?: emptyArray()).filter { !it.name.startsWith(".") }
      .sortedWith(compareBy<File>({ !it.isDirectory }, { it.name.lowercase() }))

  /** A name another device could write too (no path separators, not hidden). */
  fun validName(name: String) =
    name.isNotBlank() && name.trim() == name && !name.startsWith(".") && name.none { it < ' ' || it in "/\\:*?\"<>|" }

  /** Copies documents into dir; returns how many were. */
  fun importInto(context: Context, dir: File, uris: List<Uri>): Int {
    var copied = 0
    for (uri in uris) {
      runCatching {
        var name = "file"
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { cursor ->
          if (cursor.moveToFirst()) name = cursor.getString(0) ?: name
        }
        name = name.map { if (it < ' ' || it in "/\\:*?\"<>|") '_' else it }.joinToString("").trimStart('.').ifEmpty { "file" }
        val target = File(Foldersync.inboxPlace(dir.path, name))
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
