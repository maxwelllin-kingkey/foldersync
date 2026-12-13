package app.foldersync

import android.app.Application

class FolderSyncApp : Application() {
  override fun onCreate() {
    super.onCreate()
    Strings.context = this
    Prefs.migrate(this)
    // A crash of the app's own code is kept and sent at the next start, as
    // the sync's own are (unless error reports are turned off).
    val previous = Thread.getDefaultUncaughtExceptionHandler()
    Thread.setDefaultUncaughtExceptionHandler { thread, error ->
      runCatching { Core.saveCrash("${error.javaClass.name}: ${error.message}\n${error.stackTraceToString()}") }
      previous?.uncaughtException(thread, error)
    }
    runCatching { Core.open(this) }
    Backup.schedule(this)
  }
}
