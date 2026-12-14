package app.foldersync

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.provider.MediaStore
import androidx.core.app.NotificationCompat
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.ForegroundInfo
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.OutOfQuotaPolicy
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
  private const val FILES_CHANGED = "files-changed"
  private const val CONTINUE = "continue"
  private const val CHANNEL = "sending"
  private const val NOTIFICATION = 1

  private fun constraints(context: Context) =
    Constraints.Builder()
      .setRequiredNetworkType(if (Prefs.mobileData(context)) NetworkType.CONNECTED else NetworkType.UNMETERED)
      .build()

  /** Sets the background runs up for the current settings (or removes them). */
  fun schedule(context: Context) {
    val work = WorkManager.getInstance(context)
    if (!Photos.anything(context)) {
      work.cancelUniqueWork(PERIODIC)
      work.cancelUniqueWork(NEW_PHOTOS)
      return
    }
    work.enqueueUniquePeriodicWork(
      PERIODIC, ExistingPeriodicWorkPolicy.UPDATE,
      PeriodicWorkRequestBuilder<BackupWorker>(15, TimeUnit.MINUTES).setConstraints(constraints(context)).build(),
    )
    if (Photos.ready(context)) watchNewPhotos(context, ExistingWorkPolicy.REPLACE)
    else work.cancelUniqueWork(NEW_PHOTOS)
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

  /** A run shortly after a kept file changed outside the app (in the system's Files app). */
  fun soon(context: Context) {
    WorkManager.getInstance(context).enqueueUniqueWork(
      FILES_CHANGED, ExistingWorkPolicy.KEEP,
      OneTimeWorkRequestBuilder<BackupWorker>().setConstraints(constraints(context))
        // A burst of changes (a folder copied in) is one run.
        .setInitialDelay(10, TimeUnit.SECONDS).build(),
    )
  }

  fun isNewPhotosRun(tags: Set<String>) = NEW_PHOTOS in tags

  /**
   * The app was left with files still on their way: they go on now (shown
   * in the notifications), not at the next run.
   */
  fun continueNow(context: Context) {
    WorkManager.getInstance(context).enqueueUniqueWork(
      CONTINUE, ExistingWorkPolicy.KEEP,
      OneTimeWorkRequestBuilder<BackupWorker>().setConstraints(constraints(context))
        .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST).addTag(CONTINUE).build(),
    )
  }

  fun isContinueRun(tags: Set<String>) = CONTINUE in tags

  /** Files on their way, either way: the photos, the kept files, the phone's own folder. */
  fun busy(state: PhoneState = Core.state()): Boolean =
    state.pending > 0 || state.keptBusy > 0 || Core.home().folders.any { it.pending > 0 }

  /** The notification while files go on after the app was left. */
  fun foregroundInfo(context: Context): ForegroundInfo {
    val manager = context.getSystemService(NotificationManager::class.java)
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
      manager.createNotificationChannel(
        NotificationChannel(CHANNEL, context.getString(R.string.uploading), NotificationManager.IMPORTANCE_LOW),
      )
    }
    val open = PendingIntent.getActivity(
      context, 0, Intent(context, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )
    val notification = NotificationCompat.Builder(context, CHANNEL)
      .setSmallIcon(R.drawable.ic_computer)
      .setContentTitle(context.getString(R.string.app_name))
      .setContentText(context.getString(R.string.uploading))
      .setContentIntent(open)
      .setOngoing(true)
      .setSilent(true)
      .build()
    return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
      ForegroundInfo(NOTIFICATION, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
    } else {
      ForegroundInfo(NOTIFICATION, notification)
    }
  }
}

class BackupWorker(context: Context, parameters: WorkerParameters) : CoroutineWorker(context, parameters) {
  override suspend fun getForegroundInfo(): ForegroundInfo = Backup.foregroundInfo(applicationContext)

  override suspend fun doWork(): Result {
    val context = applicationContext
    val continuing = Backup.isContinueRun(tags)
    try {
      if (!continuing && !Photos.anything(context) || !Network.allowed(context)) return Result.success()
      Core.open(context)
      if (Core.state().room.isEmpty()) return Result.success()
      Photos.apply(context)
      // Going on after the app was left: as long as it takes (shown in the
      // notifications), not only the system's 10 minutes.
      val shown = continuing && runCatching { setForeground(Backup.foregroundInfo(context)) }.isSuccess
      val limit = if (shown) 3 * 60 * 60_000L else 9 * 60_000L
      Core.acquire(context)
      try {
        val started = System.currentTimeMillis()
        var lastDevice = started
        var lastMoved = started
        var moved = Triple(-1, -1L, -1)
        while (!isStopped) {
          delay(3_000)
          val now = System.currentTimeMillis()
          val state = Core.state()
          if (state.connected.isNotEmpty()) lastDevice = now
          if (Triple(state.backed, state.served, state.keptBusy) != moved) {
            moved = Triple(state.backed, state.served, state.keptBusy)
            lastMoved = now
          }
          when {
            // Nothing sent or confirmed for 2 minutes (the sync has asked the
            // computers again by then): the next run tries again.
            now - lastMoved > 120_000 -> break
            // Done: every photo is on a computer, and the kept files are in step
            // (after the computers have said what they have).
            now - started > 20_000 && !Backup.busy(state) -> break
            // No computer in reach for a minute: the next run tries again.
            now - lastDevice > 60_000 -> break
            // The system allows about 10 minutes (more while shown).
            now - started > limit -> break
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
