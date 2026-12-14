package app.foldersync

import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.media.ThumbnailUtils
import android.text.format.Formatter
import android.util.LruCache
import android.util.Size
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.Image
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FloatingActionButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

/** One level of a folder of the first screen ("" its top). */
@Composable
fun FolderScreen(activity: MainActivity, folder: HomeFolder, dir: String, go: (Page) -> Unit) {
  var list by remember(folder.id, dir) { mutableStateOf<FolderList?>(null) }
  // The file tapped, until it is here to open.
  var opening by remember(folder.id, dir) { mutableStateOf<String?>(null) }
  var deleting by remember { mutableStateOf<FolderItem?>(null) }
  var problem by remember { mutableStateOf<String?>(null) }
  var tick by remember { mutableIntStateOf(0) }
  val scope = rememberCoroutineScope()
  val open: suspend (String) -> Unit = { path ->
    val fetched = withContext(Dispatchers.IO) { Core.fetch(folder.id, path) }
    if (opening == path) {
      if (fetched.local.isNotEmpty()) {
        opening = null
        activity.openFile(File(fetched.local))
      } else if (fetched.error.isNotEmpty()) {
        opening = null
        problem = fetched.error
      }
    }
  }
  LaunchedEffect(folder.id, dir, tick) {
    while (true) {
      list = withContext(Dispatchers.IO) { Core.list(folder.id, dir) }
      opening?.let { open(it) }
      delay(1_500)
    }
  }
  val change: (() -> String?) -> Unit = { action ->
    scope.launch {
      problem = withContext(Core.serial) { action() }
      activity.settingsChanged()
      tick++
    }
  }
  val current = list
  Box(Modifier.fillMaxSize()) {
    if (current == null || !current.known && current.items.isEmpty()) {
      CircularProgressIndicator(Modifier.align(Alignment.Center))
    } else {
      LazyColumn(Modifier.fillMaxSize()) {
        if (!folder.phone && !current.online) item {
          Text(t(R.string.folder_offline_note), Modifier.padding(16.dp), style = MaterialTheme.typography.bodySmall)
        }
        if (current.items.isEmpty()) item {
          Text(t(R.string.empty_here), Modifier.padding(16.dp), color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        items(current.items, key = { it.path }) { item ->
          ItemRow(
            item, folder.phone, opening == item.path,
            tap = {
              if (item.dir) go(Page.Folder(folder, item.path))
              else {
                opening = item.path
                scope.launch { open(item.path) }
              }
            },
            share = { activity.shareFile(File(item.local)) },
            keep = { on -> change { Core.keep(folder.id, item.path, item.dir, on) } },
            delete = { deleting = item },
          )
        }
        item { Box(Modifier.padding(48.dp)) }
      }
    }
    AddButton(activity, folder.id, dir, Modifier.align(Alignment.BottomEnd)) { tick++ }
  }
  deleting?.let { item ->
    AlertDialog(
      onDismissRequest = { deleting = null },
      title = { Text(t(R.string.delete_title, item.name)) },
      text = { Text(t(R.string.delete_body)) },
      confirmButton = {
        TextButton(onClick = {
          deleting = null
          change { Core.delete(folder.id, item.path) }
        }, modifier = Modifier.testTag("delete-confirm")) { Text(t(R.string.delete), color = MaterialTheme.colorScheme.error) }
      },
      dismissButton = { TextButton(onClick = { deleting = null }) { Text(t(R.string.cancel)) } },
    )
  }
  problem?.let {
    AlertDialog(
      onDismissRequest = { problem = null },
      title = { Text(t(R.string.cannot_finish)) },
      text = { Text(it) },
      confirmButton = { TextButton(onClick = { problem = null }) { Text(t(R.string.ok)) } },
    )
  }
}

/** The folder's own menu (top bar): keep all of it on the phone, or stop. */
@Composable
fun FolderMenu(activity: MainActivity, folder: HomeFolder, dir: String) {
  if (folder.phone) return
  var open by remember { mutableStateOf(false) }
  var kept by remember(folder.id, dir) { mutableStateOf("none") }
  val scope = rememberCoroutineScope()
  LaunchedEffect(folder.id, dir, open) {
    kept = withContext(Dispatchers.IO) { Core.list(folder.id, dir).kept }
  }
  Box {
    IconButton(onClick = { open = true }, modifier = Modifier.testTag("folder-menu")) {
      Icon(painterResource(R.drawable.ic_more), null)
    }
    DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
      val on = kept != "all"
      DropdownMenuItem(
        text = { Text(if (on) t(R.string.keep_folder_here) else t(R.string.unkeep_here)) },
        onClick = {
          open = false
          scope.launch {
            withContext(Core.serial) { Core.keep(folder.id, dir, true, on) }?.let {
              Toast.makeText(activity, it, Toast.LENGTH_LONG).show()
            }
            activity.settingsChanged()
          }
        },
      )
    }
  }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ItemRow(
  item: FolderItem, phone: Boolean, opening: Boolean,
  tap: () -> Unit, share: () -> Unit, keep: (Boolean) -> Unit, delete: () -> Unit,
) {
  var menu by remember { mutableStateOf(false) }
  val context = LocalContext.current
  Box {
    Row(
      Modifier.fillMaxWidth().combinedClickable(onClick = tap, onLongClick = { menu = true })
        .padding(horizontal = 16.dp, vertical = 8.dp).testTag("file-${item.name}"),
      verticalAlignment = Alignment.CenterVertically,
      horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
      Thumbnail(item)
      Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Text(item.name, maxLines = 2, overflow = TextOverflow.Ellipsis)
        if (item.loading || opening) {
          if (item.total > 0 && item.done > 0) {
            LinearProgressIndicator(progress = { item.done.toFloat() / item.total }, modifier = Modifier.fillMaxWidth())
          } else {
            LinearProgressIndicator(Modifier.fillMaxWidth())
          }
        } else {
          val size = Formatter.formatShortFileSize(context, item.size)
          Text(
            when {
              item.dir -> t(R.string.dir_summary, item.files, size)
              item.uploading -> t(R.string.uploading)
              item.mtime > 0 -> size + "・" + modified(item.mtime)
              else -> size
            },
            style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
          )
        }
      }
      if (!phone && item.kept == "all") {
        Icon(painterResource(R.drawable.ic_phone), t(R.string.keep_here), Modifier.size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
      }
    }
    DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
      if (!item.dir && item.local.isNotEmpty()) {
        DropdownMenuItem(text = { Text(t(R.string.share)) }, onClick = { menu = false; share() })
      }
      if (!phone) {
        if (item.kept == "all") {
          DropdownMenuItem(text = { Text(t(R.string.unkeep_here)) }, onClick = { menu = false; keep(false) }, modifier = Modifier.testTag("unkeep"))
        } else {
          DropdownMenuItem(text = { Text(t(R.string.keep_here)) }, onClick = { menu = false; keep(true) }, modifier = Modifier.testTag("keep"))
        }
      }
      if (phone || item.kept == "all") {
        DropdownMenuItem(text = { Text(t(R.string.delete), color = MaterialTheme.colorScheme.error) }, onClick = { menu = false; delete() })
      }
    }
  }
}

private val thumbs = LruCache<String, Bitmap>(200)

/** A picture of the file: the phone's own of a file here, a computer's of a picture there, else an icon of its kind. */
@Composable
private fun Thumbnail(item: FolderItem) {
  val key = if (item.local.isNotEmpty()) item.local + "|" + item.mtime else item.thumb
  val bitmap by produceState(thumbs.get(key), key) {
    if (value == null && !item.dir && key.isNotEmpty()) {
      value = withContext(Dispatchers.IO) { makeThumb(item) }?.also { thumbs.put(key, it) }
    }
  }
  Box(Modifier.size(44.dp).clip(RoundedCornerShape(6.dp)), contentAlignment = Alignment.Center) {
    val image = bitmap
    if (image != null) {
      Image(image.asImageBitmap(), null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
    } else {
      val mime = FilesProvider.mimeOf(item.name)
      Icon(
        painterResource(
          when {
            item.dir -> R.drawable.ic_folder
            mime.startsWith("image/") -> R.drawable.ic_image
            mime.startsWith("video/") -> R.drawable.ic_movie
            else -> R.drawable.ic_file
          },
        ),
        null, Modifier.size(28.dp),
        tint = if (item.dir) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
      )
    }
  }
}

private fun makeThumb(item: FolderItem): Bitmap? = runCatching {
  if (item.local.isEmpty()) return@runCatching if (item.thumb.isEmpty()) null else BitmapFactory.decodeFile(item.thumb)
  val file = File(item.local)
  val mime = FilesProvider.mimeOf(item.name)
  val size = Size(132, 132)
  when {
    mime.startsWith("image/") -> ThumbnailUtils.createImageThumbnail(file, size, null)
    mime.startsWith("video/") -> ThumbnailUtils.createVideoThumbnail(file, size, null)
    else -> null
  }
}.getOrNull()

/** "+": photos or videos, or files, into a folder (folderId null: the phone's own). */
@Composable
fun AddButton(activity: MainActivity, folderId: String?, dir: String, modifier: Modifier, added: () -> Unit) {
  var choosing by remember { mutableStateOf(false) }
  val scope = rememberCoroutineScope()
  val add: (List<android.net.Uri>) -> Unit = { uris ->
    if (uris.isNotEmpty()) scope.launch {
      val message = withContext(Core.serial) { Adding.add(activity, uris, folderId, dir) }
      Toast.makeText(activity, message, Toast.LENGTH_SHORT).show()
      activity.settingsChanged()
      added()
    }
  }
  val photos = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(), add)
  val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments(), add)
  Box(modifier.padding(20.dp)) {
    FloatingActionButton(onClick = { choosing = true }, modifier = Modifier.testTag("add")) {
      Icon(painterResource(R.drawable.ic_add), t(R.string.add))
    }
    DropdownMenu(expanded = choosing, onDismissRequest = { choosing = false }) {
      // On the first screen: every photo, now and to come, goes to the computer.
      if (folderId == null && !Prefs.backup(activity)) {
        DropdownMenuItem(text = { Text(t(R.string.sync_all_photos)) }, modifier = Modifier.testTag("sync-all-photos"), onClick = {
          choosing = false
          activity.syncAllPhotos()
          added()
        })
      }
      DropdownMenuItem(text = { Text(t(R.string.add_photos)) }, modifier = Modifier.testTag("add-photos"), onClick = {
        choosing = false
        photos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo))
      })
      DropdownMenuItem(text = { Text(t(R.string.add_files_choice)) }, modifier = Modifier.testTag("add-files"), onClick = {
        choosing = false
        files.launch(arrayOf("*/*"))
      })
    }
  }
}

/** A file of the app's to another app: read-only, this one only. */
private fun MainActivity.contentUri(file: File) = FileProvider.getUriForFile(this, "app.foldersync.open", file)

/** Opens a file in the app that shows its kind (a photo in the gallery, a PDF in its reader). */
fun MainActivity.openFile(file: File) {
  val intent = Intent(Intent.ACTION_VIEW).setDataAndType(contentUri(file), FilesProvider.mimeOf(file.name))
    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
  runCatching { startActivity(intent) }.onFailure {
    Toast.makeText(this, t(R.string.no_app_to_open), Toast.LENGTH_SHORT).show()
  }
}

fun MainActivity.shareFile(file: File) {
  val intent = Intent(Intent.ACTION_SEND).setType(FilesProvider.mimeOf(file.name))
    .putExtra(Intent.EXTRA_STREAM, contentUri(file)).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
  runCatching { startActivity(Intent.createChooser(intent, file.name)) }
}

/** When a file was changed, in the phone's language: today's time, else the date (and the time, this year). */
fun modified(millis: Long): String {
  val then = java.time.Instant.ofEpochMilli(millis).atZone(java.time.ZoneId.systemDefault())
  val now = java.time.ZonedDateTime.now()
  val short = java.time.format.FormatStyle.SHORT
  val medium = java.time.format.FormatStyle.MEDIUM
  return when {
    then.toLocalDate() == now.toLocalDate() -> t(R.string.today_at, then.format(java.time.format.DateTimeFormatter.ofLocalizedTime(short)))
    then.year == now.year -> then.format(java.time.format.DateTimeFormatter.ofLocalizedDateTime(medium, short))
    else -> then.format(java.time.format.DateTimeFormatter.ofLocalizedDate(medium))
  }
}
