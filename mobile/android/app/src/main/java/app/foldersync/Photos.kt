package app.foldersync

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Environment
import org.json.JSONArray
import org.json.JSONObject

/** The user's choices, kept on the phone. */
object Prefs {
  private fun prefs(context: Context) = context.getSharedPreferences("settings", Context.MODE_PRIVATE)

  /** Back up the photos automatically (off until the user turns it on). */
  fun backup(context: Context) = prefs(context).getBoolean("backup", false)
  fun setBackup(context: Context, on: Boolean) = prefs(context).edit().putBoolean("backup", on).apply()

  /** The phone was asked once whether its new photos go to the computer by themselves. */
  fun askedPhotos(context: Context) = prefs(context).getBoolean("askedPhotos", false)
  fun setAskedPhotos(context: Context) = prefs(context).edit().putBoolean("askedPhotos", true).apply()

  /** Asked once to allow notifications; whatever the answer, never again. */
  fun askedNotifications(context: Context) = prefs(context).getBoolean("askedNotifications", false)
  fun setAskedNotifications(context: Context) = prefs(context).edit().putBoolean("askedNotifications", true).apply()

  /**
   * Before 0.10, photos could be sent "only those I pick": that is "+" now,
   * so whoever chose it does not get every photo sent by themselves (the
   * copies made for it go: the photos themselves are in the phone's gallery).
   */
  fun migrate(context: Context) {
    val prefs = prefs(context)
    if (prefs.getString("scope", "all") == "selected") {
      prefs.edit().remove("scope").putBoolean("backup", false).putBoolean("askedPhotos", true).apply()
      java.io.File(context.filesDir, "picked").deleteRecursively()
    }
    if (backup(context)) setAskedPhotos(context)
  }

  /** Also Pictures and Movies (screenshots, screen recordings, saved images), not only the camera's DCIM. */
  fun others(context: Context) = prefs(context).getBoolean("others", true)
  fun setOthers(context: Context, on: Boolean) = prefs(context).edit().putBoolean("others", on).apply()

  /** Back up over mobile data too (off: Wi-Fi and other unmetered networks only). */
  fun mobileData(context: Context) = prefs(context).getBoolean("mobileData", false)
  fun setMobileData(context: Context, on: Boolean) = prefs(context).edit().putBoolean("mobileData", on).apply()
}

/** Whether the network now is one the user lets the backup use. */
object Network {
  fun allowed(context: Context): Boolean {
    val connectivity = context.getSystemService(ConnectivityManager::class.java)
    val capabilities = connectivity.getNetworkCapabilities(connectivity.activeNetwork) ?: return false
    if (!capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) return false
    val metered = !unmetered(capabilities)
    // What is sent on mobile data counts against the day's limit.
    Core.setMetered(metered)
    if (!metered) return true
    // Data Saver on: nothing over mobile data, whatever the setting.
    return Prefs.mobileData(context) && !Core.last.mobileDataOver &&
      connectivity.restrictBackgroundStatus != ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED
  }

  fun unmetered(capabilities: NetworkCapabilities) =
    capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED) ||
      Build.VERSION.SDK_INT >= 30 && capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_TEMPORARILY_NOT_METERED)

  /** On a network, but one not to use (mobile data not allowed, or the day's limit reached). */
  fun held(context: Context): Boolean = connected(context) && !allowed(context)

  /** On the home screen, where the mobile-data switch is further down. */
  val HELD_HERE: String get() = t(R.string.held_home)
  /** On other screens: the switch is on the home screen. */
  val HELD_TEXT: String get() = t(R.string.held_other)

  fun connected(context: Context): Boolean {
    val connectivity = context.getSystemService(ConnectivityManager::class.java)
    return connectivity.getNetworkCapabilities(connectivity.activeNetwork)
      ?.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) == true
  }
}

/** The phone's photo folders, read where they are (the system's media folders). */
object Photos {
  enum class Access { None, Partial, Full }

  /** What to ask for: the photos and videos, and where they were taken. */
  fun permissions(): Array<String> =
    when {
      Build.VERSION.SDK_INT >= 34 -> arrayOf(
        Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO,
        Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED, Manifest.permission.ACCESS_MEDIA_LOCATION,
      )
      Build.VERSION.SDK_INT >= 33 -> arrayOf(
        Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO, Manifest.permission.ACCESS_MEDIA_LOCATION,
      )
      else -> arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE, Manifest.permission.ACCESS_MEDIA_LOCATION)
    }

  private fun granted(context: Context, permission: String) =
    context.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED

  fun access(context: Context): Access =
    when {
      Build.VERSION.SDK_INT >= 33 ->
        if (granted(context, Manifest.permission.READ_MEDIA_IMAGES) && granted(context, Manifest.permission.READ_MEDIA_VIDEO)) Access.Full
        else if (Build.VERSION.SDK_INT >= 34 && granted(context, Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED)) Access.Partial
        else Access.None
      else -> if (granted(context, Manifest.permission.READ_EXTERNAL_STORAGE)) Access.Full else Access.None
    }

  /** Without it, the copies lose where each photo was taken. */
  fun locationGranted(context: Context) = granted(context, Manifest.permission.ACCESS_MEDIA_LOCATION)

  /** Sending photos by themselves is on and can work: all photos may be read. */
  fun ready(context: Context) = Prefs.backup(context) && access(context) == Access.Full

  /** Something to sync in the background: the photos, or files kept of the room's folders. */
  fun anything(context: Context) =
    ready(context) || Core.filesRoot(context).listFiles()?.any { it.isDirectory } == true

  /**
   * Tells the sync which folders to back up: the camera's (DCIM) and, if
   * chosen, Pictures and Movies; none while backing up is off. Each arrives
   * on the computers as a folder named after the phone.
   */
  fun apply(context: Context): String? {
    val folders = JSONArray()
    // With some photos allowed, the others are out of sight, not deleted.
    Core.setPhotosComplete(access(context) == Access.Full)
    if (ready(context)) {
      val name = Core.state().device.ifEmpty { Core.deviceName(context) }
      val wanted = mutableListOf(Environment.DIRECTORY_DCIM to t(R.string.folder_camera, name))
      if (Prefs.others(context)) {
        wanted += Environment.DIRECTORY_PICTURES to t(R.string.folder_pictures, name)
        wanted += Environment.DIRECTORY_MOVIES to t(R.string.folder_movies, name)
      }
      for ((directory, label) in wanted) {
        val path = Environment.getExternalStoragePublicDirectory(directory)
        if (path.isDirectory) folders.put(JSONObject().put("name", label).put("path", path.path))
      }
    }
    return Core.setPhotoFolders(folders.toString())
  }
}
