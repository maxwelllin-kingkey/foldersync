package app.foldersync

import android.content.Context
import android.provider.MediaStore
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import kotlinx.coroutines.delay
import java.util.concurrent.TimeUnit

/**
 * Backing up in the background: when photos or videos are added (the
 * system wakes the app), and every 15 minutes for whatever that missed. A
 * run syncs until the computers have everything, no computer is reachable,
 * or the system's time for it is nearly up (a large video goes on at the
 * next run, from where it stopped).
 */
object Backup {
  private const val PERIODIC = "backup-periodic"
  private const val NEW_PHOTOS = "backup-new-photos"

  private fun constraints(context: Context) =
    Constraints.Builder()
      .setRequiredNetworkType(if (Prefs.mobileData(context)) NetworkType.CONNECTED else NetworkType.UNMETERED)
      .build()

  /** Sets the background runs up for the current settings (or removes them). */
  fun schedule(context: Context) {
    val work = WorkManager.getInstance(context)
    if (!Photos.ready(context)) {
      work.cancelUniqueWork(PERIODIC)
      work.cancelUniqueWork(NEW_PHOTOS)
      return
    }
    work.enqueueUniquePeriodicWork(
      PERIODIC, ExistingPeriodicWorkPolicy.UPDATE,
      PeriodicWorkRequestBuilder<BackupWorker>(15, TimeUnit.MINUTES).setConstraints(constraints(context)).build(),
    )
    watchNewPhotos(context, ExistingWorkPolicy.REPLACE)
  }

  /** One run that waits for the next added photo or video. */
  fun watchNewPhotos(context: Context, policy: ExistingWorkPolicy) {
    val constraints = Constraints.Builder()
      .setRequiredNetworkType(if (Prefs.mobileData(context)) NetworkType.CONNECTED else NetworkType.UNMETERED)
      .addContentUriTrigger(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, true)
      .addContentUriTrigger(MediaStore.Video.Media.EXTERNAL_CONTENT_URI, true)
      // A burst of photos is one run; a saved photo is complete by then.
      .setTriggerContentUpdateDelay(5, TimeUnit.SECONDS)
      .setTriggerContentMaxDelay(30, TimeUnit.SECONDS)
      .build()
    WorkManager.getInstance(context).enqueueUniqueWork(
      NEW_PHOTOS, policy,
      OneTimeWorkRequestBuilder<BackupWorker>().setConstraints(constraints).addTag(NEW_PHOTOS).build(),
    )
  }

  fun isNewPhotosRun(tags: Set<String>) = NEW_PHOTOS in tags
}

class BackupWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
  override suspend fun doWork(): Result {
    val context = applicationContext
    try {
      if (!Photos.ready(context) || !Network.allowed(context)) return Result.success()
      Core.open(context)
      if (Core.state().room.isEmpty()) return Result.success()
      Photos.apply(context)
      Core.acquire(context)
      try {
        val started = System.currentTimeMillis()
        var lastDevice = started
        var lastMoved = started
        var moved = Pair(-1, -1L)
        while (!isStopped) {
          delay(3_000)
          val now = System.currentTimeMillis()
          val state = Core.state()
          if (state.connected.isNotEmpty()) lastDevice = now
          if (Pair(state.backed, state.served) != moved) {
            moved = Pair(state.backed, state.served)
            lastMoved = now
          }
          when {
            // Nothing sent or confirmed for 2 minutes (the sync has asked the
            // computers again by then): the next run tries again.
            now - lastMoved > 120_000 -> break
            // Done: every photo is on a computer (after the computers have said what they have).
            now - started > 20_000 && state.pending == 0 -> break
            // No computer in reach for a minute: the next run tries again.
            now - lastDevice > 60_000 -> break
            // The system allows about 10 minutes.
            now - started > 9 * 60_000 -> break
            !Network.allowed(context) -> break
          }
        }
      } finally {
        Core.release()
      }
      return Result.success()
    } finally {
      // The next added photo wakes the app again (this run is the one that was waiting).
      if (Backup.isNewPhotosRun(tags) && Photos.ready(context)) {
        Backup.watchNewPhotos(context, ExistingWorkPolicy.APPEND_OR_REPLACE)
      }
    }
  }
}
