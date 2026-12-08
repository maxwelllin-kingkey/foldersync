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
      Text("和電腦同步的檔案", fontWeight = FontWeight.SemiBold)
      if (state.kept.isEmpty()) {
        Text("選擇電腦資料夾裡的檔案或資料夾，放在手機上，兩邊修改都會同步。")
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
              "${folder.files} 個檔案" + if (busy > 0) "・同步中 $busy 個" else "",
              style = MaterialTheme.typography.bodySmall,
            )
          }
          Text("開啟", color = MaterialTheme.colorScheme.primary)
        }
      }
      Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedButton(onClick = { go(Page.Choose) }, modifier = Modifier.testTag("choose-files")) { Text("選擇要同步的檔案") }
      }
      if (state.kept.isNotEmpty()) Text(
        "也可以在手機的「檔案」App 左側的 FolderSync 開啟、編輯這些檔案。",
        style = MaterialTheme.typography.bodySmall,
      )
    }
  }
}

@Composable
private fun PageHeader(title: String, back: () -> Unit) {
  Row(verticalAlignment = Alignment.CenterVertically) {
    TextButton(onClick = back, modifier = Modifier.testTag("back")) { Text("‹ 返回") }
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
  PageHeader("選擇要同步的檔案", back)
  Text("點資料夾查看裡面的檔案，勾選的檔案和資料夾會下載到手機，之後兩邊的修改、新增和刪除都會同步。")
  val list = folders
  when {
    list == null -> Text("讀取中…")
    list.isEmpty() && state.connected.isEmpty() && state.held -> Text(Network.HELD_TEXT)
    list.isEmpty() && state.connected.isEmpty() -> Text("目前沒有電腦在線上。電腦開著 FolderSync 時才看得到它的資料夾。")
    list.isEmpty() -> Text("房間裡的電腦還沒有同步任何資料夾。")
  }
  for (folder in list.orEmpty()) {
    Card(Modifier.fillMaxWidth().clickable { go(Page.Browse(folder.id, folder.name, "")) }.testTag("room-folder-${folder.name}")) {
      Column(Modifier.padding(16.dp)) {
        Text("📁 ${folder.name}", fontWeight = FontWeight.SemiBold)
        Text(
          when {
            folder.whole -> "整個資料夾都在手機上"
            folder.held -> "已選 ${folder.chosen} 項"
            else -> "未選擇"
          } + if (folder.devices.isNotEmpty()) "・在 ${folder.devices.joinToString("、")}" else "・電腦不在線上",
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
    Text("讀取中…")
    return
  }
  if (!current.online) Text("沒有存放這個資料夾的電腦在線上。", color = MaterialTheme.colorScheme.error)
  else if (!current.ready) Text("正在讀取電腦上的檔案清單…")
  error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
  if (page.dir.isEmpty()) {
    Row(verticalAlignment = Alignment.CenterVertically) {
      Checkbox(checked = current.whole, onCheckedChange = { choose("", true, it) }, modifier = Modifier.testTag("whole"))
      Text("整個資料夾", Modifier.weight(1f))
    }
    HorizontalDivider()
  }
  if (current.ready && current.items.isEmpty()) Text("這裡沒有檔案。")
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
          if (item.dir) "${item.files} 個檔案・${Formatter.formatShortFileSize(activity, item.size)}"
          else Formatter.formatShortFileSize(activity, item.size) + when {
            item.here -> "・已在手機上"
            item.chosen == "all" -> "・下載中"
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
    OutlinedButton(onClick = { add.launch(arrayOf("*/*")) }, modifier = Modifier.testTag("add-files")) { Text("加入檔案") }
    OutlinedButton(onClick = { making = true }, modifier = Modifier.testTag("new-folder")) { Text("新增資料夾") }
  }
  if (entries.isEmpty()) Text("這裡沒有檔案。")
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
            DropdownMenuItem(text = { Text("開啟") }, onClick = { menu = false; activity.openFile(file) })
            DropdownMenuItem(text = { Text("分享") }, onClick = { menu = false; activity.shareFile(file) })
          }
          DropdownMenuItem(text = { Text("重新命名") }, onClick = { menu = false; renaming = file })
          DropdownMenuItem(text = { Text("刪除") }, onClick = { menu = false; deleting = file }, modifier = Modifier.testTag("delete"))
        }
      }
    }
  }
  if (making) NameDialog("新增資料夾", "", { making = false }) { name ->
    if (File(page.dir, name).exists()) "已經有這個名稱" else if (File(page.dir, name).mkdirs()) null.also { tick++ } else "無法建立"
  }
  renaming?.let { file ->
    NameDialog("重新命名", file.name, { renaming = null }) { name ->
      val target = File(file.parentFile, name)
      if (target.exists()) "已經有這個名稱" else if (file.renameTo(target)) null.also { tick++ } else "無法重新命名"
    }
  }
  deleting?.let { file ->
    AlertDialog(
      onDismissRequest = { deleting = null },
      title = { Text("刪除「${file.name}」？") },
      text = { Text("電腦上的這個${if (file.isDirectory) "資料夾" else "檔案"}也會一起刪除（電腦上的 FolderSync 會先移到它的垃圾桶資料夾）。") },
      confirmButton = {
        TextButton(onClick = {
          val target = file
          deleting = null
          scope.launch {
            withContext(Dispatchers.IO) { target.deleteRecursively() }
            tick++
          }
        }, modifier = Modifier.testTag("confirm-delete")) { Text("刪除", color = MaterialTheme.colorScheme.error) }
      },
      dismissButton = { TextButton(onClick = { deleting = null }) { Text("取消") } },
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
        error = if (!LocalFiles.validName(name)) "名稱不能是空的，也不能有 / \\ : * ? \" < > | 或以 . 開頭" else done(name)
        if (error == null) dismiss()
      }, modifier = Modifier.testTag("name-ok")) { Text("確定") }
    },
    dismissButton = { TextButton(onClick = dismiss) { Text("取消") } },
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
    android.widget.Toast.makeText(this, "手機上沒有可以開啟這種檔案的 App", android.widget.Toast.LENGTH_SHORT).show()
  }
}

fun MainActivity.shareFile(file: File) {
  val intent = Intent(Intent.ACTION_SEND).setType(FilesProvider.mimeOf(file.name))
    .putExtra(Intent.EXTRA_STREAM, documentUri(file)).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
  runCatching { startActivity(Intent.createChooser(intent, file.name)) }
}

/** When a file was changed, in Chinese whatever the phone's language: 今天 14:05, 12月3日, 2025年12月3日. */
fun modified(millis: Long): String {
  val then = java.time.Instant.ofEpochMilli(millis).atZone(java.time.ZoneId.systemDefault())
  val now = java.time.ZonedDateTime.now()
  val pattern = when {
    then.toLocalDate() == now.toLocalDate() -> "今天 HH:mm"
    then.year == now.year -> "M月d日 HH:mm"
    else -> "yyyy年M月d日"
  }
  return then.format(java.time.format.DateTimeFormatter.ofPattern(pattern))
}
