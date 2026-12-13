package app.foldersync

import android.content.Context
import android.os.Build
import android.provider.Settings
import foldersync.Foldersync
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.io.File

/**
 * The sync (the Go package foldersync, shared with the computers' app). One
 * per process; the screen in front and the background runs each ask for it
 * while they need it, and it stops when nobody does.
 */
object Core {
  /**
   * The sync's calls can take a while (stopping waits for its last save,
   * a change restarts it, the state counts the photos): never on the
   * screen's thread, and the screen's ones in order.
   */
  val serial = Dispatchers.IO.limitedParallelism(1)
  private val scope = CoroutineScope(SupervisorJob() + serial)

  /** Runs on [serial], whatever happens to the screen that asked. */
  fun later(action: () -> Unit) {
    scope.launch { runCatching(action) }
  }

  private var users = 0
  @Volatile private var opened = false

  fun open(context: Context) {
    if (opened) return
    synchronized(this) {
      if (opened) return
      // The sync's own messages in the language the app shows.
      Foldersync.setLanguage(context.resources.configuration.locales.toLanguageTags())
      Foldersync.open(File(context.filesDir, "foldersync").path, deviceName(context), BuildConfig.VERSION_NAME)
      // The files kept of the room's folders (the app's document provider shows them in Files).
      Foldersync.setFilesRoot(filesRoot(context).path)
      opened = true
    }
  }

  /** Where the files chosen of the room's folders are kept (FilesProvider's root). */
  fun filesRoot(context: Context) = File(context.filesDir, "files")

  /** The phone's name as its owner set it (Settings → About), else its model. */
  fun deviceName(context: Context): String =
    Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)?.trim()?.takeIf { it.isNotEmpty() }
      ?: Build.MODEL

  /**
   * A newer version on the website ("" if none, or offline). Asks the
   * network: off the screen's thread (not on [serial] either, so the sync's
   * calls do not wait for it).
   */
  fun newerVersion(context: Context): String = runCatching {
    open(context)
    Foldersync.newerVersion("foldersync-manifest-android.json")
  }.getOrDefault("")

  @Synchronized
  fun acquire(context: Context) {
    open(context)
    if (users++ == 0) Foldersync.start()
  }

  @Synchronized
  fun release() {
    if (users > 0 && --users == 0) Foldersync.stop()
  }

  /** The state at the last look. */
  @Volatile var last = PhoneState()
    private set

  fun state(): PhoneState = PhoneState.parse(Foldersync.state()).also { last = it }

  fun setMetered(metered: Boolean) = runCatching { Foldersync.setMetered(metered) }
  fun setMobileDataLimit(bytes: Long) = runCatching { Foldersync.setMobileDataLimit(bytes) }

  /** Runs a change; its error, if any, as text for the screen. */
  fun change(action: () -> Unit): String? =
    try {
      action(); null
    } catch (error: Exception) {
      error.message ?: error.toString()
    }

  fun join(entered: String) = change { Foldersync.join(entered) }
  /** The room code in a code, a room link or a QR code's link; "" when none. */
  fun roomOf(entered: String): String = Foldersync.roomOf(entered)
  fun leave() = change { Foldersync.leave() }
  fun setDeviceName(name: String) = change { Foldersync.setDeviceName(name) }
  fun setErrorReports(on: Boolean) = change { Foldersync.setErrorReports(on) }
  fun setPhotoFolders(json: String) = change { Foldersync.setPhotoFolders(json) }
  /** The photo folders show every photo (all photos allowed): one gone was deleted. */
  fun setPhotosComplete(complete: Boolean) = runCatching { Foldersync.setPhotosComplete(complete) }
  fun saveCrash(text: String) = Foldersync.saveNativeCrash(text)
  /** Photo copies a computer now has in full (the picked ones' copies can go). */
  fun delivered(): List<String> = runCatching {
    val list = org.json.JSONArray(Foldersync.delivered())
    List(list.length()) { list.getString(it) }
  }.getOrDefault(emptyList())

  /** The first screen: the room's folders and the phone's own. */
  fun home(): HomeView = runCatching { HomeView.parse(Foldersync.home()) }.getOrDefault(HomeView())
  /** One level of a folder of the first screen. */
  fun list(folderId: String, dir: String): FolderList = runCatching { FolderList.parse(Foldersync.list(folderId, dir)) }.getOrDefault(FolderList())
  /** A file ready to open, or on its way (ask again while it loads). */
  fun fetch(folderId: String, path: String): Fetched =
    runCatching { Fetched.parse(Foldersync.fetch(folderId, path)) }.getOrElse { Fetched("", false, 0, 0, it.message ?: "") }
  /** Keeps a file or folder on the phone (synced both ways), or stops keeping it. */
  fun keep(folderId: String, path: String, dir: Boolean, on: Boolean) = change { Foldersync.keep(folderId, path, dir, on) }
  /** Deletes a file or folder that is on the phone (on the computers too). */
  fun delete(folderId: String, path: String) = change { Foldersync.delete(folderId, path) }
}

/** What the sync reports (foldersync.State). */
data class PhoneState(
  val started: Boolean = false,
  val running: Boolean = false,
  val runningFor: Long = 0,
  val error: String = "",
  val room: String = "",
  val web: String = "",
  val device: String = "",
  val version: String = "",
  val errorReports: Boolean = true,
  val connected: List<String> = emptyList(),
  val relayQuota: Boolean = false,
  /** Photo pieces sent in this run: whether it moves on. */
  val served: Long = 0,
  /** Sent on mobile data today, the day's limit (0: none), and whether it is reached. */
  val mobileDataUsed: Long = 0,
  val mobileDataLimit: Long = 0,
  val mobileDataOver: Boolean = false,
  val photoFolders: List<String> = emptyList(),
  val files: Int = 0,
  val backed: Int = 0,
  val pending: Int = 0,
  val pendingBytes: Long = 0,
  /** The room folders whose chosen files this phone keeps. */
  val kept: List<KeptFolder> = emptyList(),
  // Looked up by the screen (off its main thread), not by the sync:
  /** On a network not to use now (see Network.held). */
  val held: Boolean = false,
) {
  /** Files of the kept folders still on their way, either way. */
  val keptBusy: Int get() = kept.sumOf { it.pending + it.incoming }

  companion object {
    fun parse(text: String): PhoneState {
      val json = JSONObject(text)
      val photos = json.optJSONObject("photos")
      val progress = photos?.optJSONObject("progress")
      val folders = photos?.optJSONArray("folders")
      val connected = json.optJSONArray("connected")
      val kept = json.optJSONArray("files")
      return PhoneState(
        started = json.optBoolean("started"),
        running = json.optBoolean("running"),
        runningFor = json.optLong("runningFor"),
        error = json.optString("error"),
        room = json.optString("room"),
        web = json.optString("web"),
        device = json.optString("device"),
        version = json.optString("version"),
        errorReports = json.optBoolean("errorReports", true),
        connected = List(connected?.length() ?: 0) { connected!!.getString(it) },
        relayQuota = json.optBoolean("relayQuota"),
        served = json.optLong("served"),
        mobileDataUsed = json.optJSONObject("mobileData")?.optLong("used") ?: 0,
        mobileDataLimit = json.optJSONObject("mobileData")?.optLong("limit") ?: 0,
        mobileDataOver = json.optJSONObject("mobileData")?.optBoolean("over") ?: false,
        photoFolders = List(folders?.length() ?: 0) { folders!!.getJSONObject(it).optString("name") },
        files = progress?.optInt("files") ?: 0,
        backed = progress?.optInt("backed") ?: 0,
        pending = progress?.optInt("pending") ?: 0,
        pendingBytes = progress?.optLong("pendingBytes") ?: 0,
        kept = List(kept?.length() ?: 0) { KeptFolder.parse(kept!!.getJSONObject(it)) },
      )
    }
  }
}
