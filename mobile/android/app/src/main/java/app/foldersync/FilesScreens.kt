package app.foldersync

import android.content.Intent
import android.provider.DocumentsContract
import android.text.format.Formatter
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Card
import androidx.compose.material3.Checkbox
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TriStateCheckbox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

/** The pages besides the main one. */
sealed interface Page {
  /** The room's folders, to choose files of. */
  data object Choose : Page
  /** One level of a room folder as the computers have it, with what is chosen. */
  data class Browse(val folderId: String, val name: String, val dir: String) : Page
  /** The phone's copy of a kept folder: the file manager. */
  data class Local(val name: String, val root: File, val dir: File) : Page
}

/** The main page's card: the kept folders, and choosing more. */
@Composable
fun FilesCard(activity: MainActivity, state: PhoneState, go: (Page) -> Unit) {
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Text(t(R.string.files_section), fontWeight = FontWeight.SemiBold)
      if (state.kept.isEmpty()) {
        Text(t(R.string.files_intro))
      }
      for (folder in state.kept) {
        Row(
          Modifier.fillMaxWidth().clickable { go(Page.Local(folder.name, File(folder.path), File(folder.path))) }
            .padding(vertical = 6.dp).testTag("kept-${folder.name}"),
          verticalAlignment = Alignment.CenterVertically,
        ) {
          Column(Modifier.weight(1f)) {
            Text("📁 ${folder.name}")
            val busy = folder.pending + folder.incoming
            Text(
              if (busy > 0) t(R.string.files_syncing, folder.files, busy) else t(R.string.files_count, folder.files),
              style = MaterialTheme.typography.bodySmall,
            )
          }
          Text(t(R.string.open), color = MaterialTheme.colorScheme.primary)
        }
      }
      Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedButton(onClick = { go(Page.Choose) }, modifier = Modifier.testTag("choose-files")) { Text(t(R.string.choose_files)) }
      }
      if (state.kept.isNotEmpty()) Text(
        t(R.string.files_app_note),
        style = MaterialTheme.typography.bodySmall,
      )
      Text(t(R.string.inbox_note, t(R.string.inbox_name)), style = MaterialTheme.typography.bodySmall)
    }
  }
}

@Composable
private fun PageHeader(title: String, back: () -> Unit) {
  Row(verticalAlignment = Alignment.CenterVertically) {
    TextButton(onClick = back, modifier = Modifier.testTag("back")) { Text(t(R.string.back)) }
    Text(title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold,
      maxLines = 1, overflow = TextOverflow.Ellipsis)
  }
}

/** The room's folders: which to choose files of. */
@Composable
fun ChoosePage(state: PhoneState, go: (Page) -> Unit, back: () -> Unit) {
  var folders by remember { mutableStateOf<List<RoomFolder>?>(null) }
  LaunchedEffect(Unit) {
    while (true) {
      folders = withContext(Dispatchers.IO) { Core.roomFolders() }
      delay(2_000)
    }
  }
  PageHeader(t(R.string.choose_files), back)
  Text(t(R.string.choose_intro))
  val list = folders
  when {
    list == null -> Text(t(R.string.loading))
    list.isEmpty() && state.connected.isEmpty() && state.held -> Text(Network.HELD_TEXT)
    list.isEmpty() && state.connected.isEmpty() -> Text(t(R.string.no_computer_folders))
    list.isEmpty() -> Text(t(R.string.no_room_folders))
  }
  for (folder in list.orEmpty()) {
    Card(Modifier.fillMaxWidth().clickable { go(Page.Browse(folder.id, folder.name, "")) }.testTag("room-folder-${folder.name}")) {
      Column(Modifier.padding(16.dp)) {
        Text("📁 ${folder.name}", fontWeight = FontWeight.SemiBold)
        Text(
          when {
            folder.whole -> t(R.string.folder_whole)
            folder.held -> t(R.string.folder_chosen, folder.chosen)
            else -> t(R.string.folder_none)
          } + if (folder.devices.isNotEmpty()) t(R.string.folder_on, folder.devices.joinToString(t(R.string.list_separator))) else t(R.string.folder_offline),
          style = MaterialTheme.typography.bodySmall,
        )
      }
    }
  }
}

/** One level of a room folder, each file and folder with a box to choose it. */
@Composable
fun BrowsePage(activity: MainActivity, page: Page.Browse, go: (Page) -> Unit, back: () -> Unit) {
  var view by remember(page) { mutableStateOf<BrowseView?>(null) }
  var error by remember(page) { mutableStateOf<String?>(null) }
  var tick by remember { mutableIntStateOf(0) }
  val scope = rememberCoroutineScope()
  LaunchedEffect(page, tick) {
    while (true) {
      view = withContext(Dispatchers.IO) { Core.browse(page.folderId, page.dir) }
      delay(2_000)
    }
  }
  val choose: (String, Boolean, Boolean) -> Unit = { path, dir, on ->
    scope.launch {
      error = withContext(Core.serial) { Core.choose(page.folderId, path, dir, on) }
      activity.settingsChanged()
      tick++
    }
  }
  PageHeader(if (page.dir.isEmpty()) page.name else page.name + "/" + page.dir, back)
  val current = view
  if (current == null) {
    Text(t(R.string.loading))
    return
  }
  if (!current.online) Text(t(R.string.browse_offline), color = MaterialTheme.colorScheme.error)
  else if (!current.ready) Text(t(R.string.browse_reading))
  error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
  if (page.dir.isEmpty()) {
    Row(verticalAlignment = Alignment.CenterVertically) {
      Checkbox(checked = current.whole, onCheckedChange = { choose("", true, it) }, modifier = Modifier.testTag("whole"))
      Text(t(R.string.whole_folder), Modifier.weight(1f))
    }
    HorizontalDivider()
  }
  if (current.ready && current.items.isEmpty()) Text(t(R.string.empty_here))
  for (item in current.items) {
    Row(Modifier.fillMaxWidth().testTag("item-${item.name}"), verticalAlignment = Alignment.CenterVertically) {
      val box = when (item.chosen) {
        "all" -> ToggleableState.On
        "some" -> ToggleableState.Indeterminate
        else -> ToggleableState.Off
      }
      TriStateCheckbox(state = box, onClick = { choose(item.path, item.dir, box != ToggleableState.On) },
        modifier = Modifier.testTag("check-${item.name}"))
      Column(
        Modifier.weight(1f).let { if (item.dir) it.clickable { go(Page.Browse(page.folderId, page.name, item.path)) } else it }
          .padding(vertical = 8.dp),
      ) {
        Text((if (item.dir) "📁 " else "") + item.name, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(
          if (item.dir) t(R.string.dir_summary, item.files, Formatter.formatShortFileSize(activity, item.size))
          else Formatter.formatShortFileSize(activity, item.size) + when {
            item.here -> t(R.string.file_here)
            item.chosen == "all" -> t(R.string.file_downloading)
            else -> ""
          },
          style = MaterialTheme.typography.bodySmall,
        )
      }
      if (item.dir) Text("›", Modifier.padding(horizontal = 8.dp))
    }
  }
}

/**
 * The phone's copy of a kept folder, as a file manager: open, share, rename,
 * delete, make a folder, add files. Each change is synced to the computers.
 */
@Composable
fun LocalPage(activity: MainActivity, page: Page.Local, go: (Page) -> Unit, back: () -> Unit) {
  var tick by remember { mutableIntStateOf(0) }
  var entries by remember(page) { mutableStateOf<List<File>>(emptyList()) }
  LaunchedEffect(page, tick) {
    while (true) {
      entries = withContext(Dispatchers.IO) { LocalFiles.list(page.dir) }
      delay(2_000)
    }
  }
  var renaming by remember { mutableStateOf<File?>(null) }
  var deleting by remember { mutableStateOf<File?>(null) }
  var making by remember { mutableStateOf(false) }
  val scope = rememberCoroutineScope()
  val add = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
    if (uris.isNotEmpty()) scope.launch {
      withContext(Dispatchers.IO) { LocalFiles.importInto(activity, page.dir, uris) }
      tick++
    }
  }
  val relative = page.dir.relativeTo(page.root).path.replace(File.separatorChar, '/')
  PageHeader(if (relative.isEmpty()) page.name else page.name + "/" + relative, back)
  Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
    OutlinedButton(onClick = { add.launch(arrayOf("*/*")) }, modifier = Modifier.testTag("add-files")) { Text(t(R.string.add_files)) }
    OutlinedButton(onClick = { making = true }, modifier = Modifier.testTag("new-folder")) { Text(t(R.string.new_folder)) }
  }
  if (entries.isEmpty()) Text(t(R.string.empty_here))
  for (file in entries) {
    var menu by remember(file) { mutableStateOf(false) }
    Row(
      Modifier.fillMaxWidth().clickable {
        if (file.isDirectory) go(page.copy(dir = file)) else activity.openFile(file)
      }.padding(vertical = 8.dp).testTag("file-${file.name}"),
      verticalAlignment = Alignment.CenterVertically,
    ) {
      Column(Modifier.weight(1f)) {
        Text((if (file.isDirectory) "📁 " else "") + file.name, maxLines = 2, overflow = TextOverflow.Ellipsis)
        Text(
          (if (file.isDirectory) "" else Formatter.formatShortFileSize(activity, file.length()) + "・") +
            modified(file.lastModified()),
          style = MaterialTheme.typography.bodySmall,
        )
      }
      Box {
        TextButton(onClick = { menu = true }, modifier = Modifier.testTag("menu-${file.name}")) { Text("⋮") }
        DropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
          if (!file.isDirectory) {
            DropdownMenuItem(text = { Text(t(R.string.open)) }, onClick = { menu = false; activity.openFile(file) })
            DropdownMenuItem(text = { Text(t(R.string.share)) }, onClick = { menu = false; activity.shareFile(file) })
          }
          DropdownMenuItem(text = { Text(t(R.string.rename)) }, onClick = { menu = false; renaming = file })
          DropdownMenuItem(text = { Text(t(R.string.delete)) }, onClick = { menu = false; deleting = file }, modifier = Modifier.testTag("delete"))
        }
      }
    }
  }
  if (making) NameDialog(t(R.string.new_folder), "", { making = false }) { name ->
    if (File(page.dir, name).exists()) t(R.string.name_taken) else if (File(page.dir, name).mkdirs()) null.also { tick++ } else t(R.string.cannot_create)
  }
  renaming?.let { file ->
    NameDialog(t(R.string.rename), file.name, { renaming = null }) { name ->
      val target = File(file.parentFile, name)
      if (target.exists()) t(R.string.name_taken) else if (file.renameTo(target)) null.also { tick++ } else t(R.string.cannot_rename)
    }
  }
  deleting?.let { file ->
    AlertDialog(
      onDismissRequest = { deleting = null },
      title = { Text(t(R.string.delete_title, file.name)) },
      text = { Text(t(R.string.delete_body)) },
      confirmButton = {
        TextButton(onClick = {
          val target = file
          deleting = null
          scope.launch {
            withContext(Dispatchers.IO) { target.deleteRecursively() }
            tick++
          }
        }, modifier = Modifier.testTag("confirm-delete")) { Text(t(R.string.delete), color = MaterialTheme.colorScheme.error) }
      },
      dismissButton = { TextButton(onClick = { deleting = null }) { Text(t(R.string.cancel)) } },
    )
  }
}

@Composable
private fun NameDialog(title: String, initial: String, dismiss: () -> Unit, done: (String) -> String?) {
  var name by remember { mutableStateOf(initial) }
  var error by remember { mutableStateOf<String?>(null) }
  AlertDialog(
    onDismissRequest = dismiss,
    title = { Text(title) },
    text = {
      Column {
        OutlinedTextField(value = name, onValueChange = { name = it; error = null }, singleLine = true,
          modifier = Modifier.testTag("name"))
        error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
      }
    },
    confirmButton = {
      TextButton(onClick = {
        error = if (!LocalFiles.validName(name)) t(R.string.name_invalid) else done(name)
        if (error == null) dismiss()
      }, modifier = Modifier.testTag("name-ok")) { Text(t(R.string.confirm)) }
    },
    dismissButton = { TextButton(onClick = dismiss) { Text(t(R.string.cancel)) } },
  )
}

/** The document provider's address of a kept file (to open or share it). */
fun MainActivity.documentUri(file: File) =
  DocumentsContract.buildDocumentUri(
    FilesProvider.AUTHORITY,
    file.canonicalPath.removePrefix(Core.filesRoot(this).canonicalPath + File.separator),
  )

fun MainActivity.openFile(file: File) {
  val intent = Intent(Intent.ACTION_VIEW).setDataAndType(documentUri(file), FilesProvider.mimeOf(file.name))
    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
  runCatching { startActivity(intent) }.onFailure {
    android.widget.Toast.makeText(this, t(R.string.no_app_to_open), android.widget.Toast.LENGTH_SHORT).show()
  }
}

fun MainActivity.shareFile(file: File) {
  val intent = Intent(Intent.ACTION_SEND).setType(FilesProvider.mimeOf(file.name))
    .putExtra(Intent.EXTRA_STREAM, documentUri(file)).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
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
