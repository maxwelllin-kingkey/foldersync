package app.foldersync

import android.Manifest
import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network as AndroidNetwork
import android.net.Uri
import android.os.Bundle
import android.provider.Settings
import android.text.format.Formatter
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.lightColorScheme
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class MainActivity : ComponentActivity() {
  /** This screen holds the sync (in front, backing up can work); on [Core.serial] only. */
  private var syncing = false
  @Volatile private var visible = false
  private val networkWatch = object : ConnectivityManager.NetworkCallback() {
    override fun onAvailable(network: AndroidNetwork) = runOnUiThread { refresh() }
    override fun onLost(network: AndroidNetwork) = runOnUiThread { refresh() }
    override fun onCapabilitiesChanged(network: AndroidNetwork, capabilities: android.net.NetworkCapabilities) = runOnUiThread { refresh() }
  }

  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)
    enableEdgeToEdge()
    Core.open(this)
    setContent {
      MaterialTheme(colorScheme = lightColorScheme(primary = Color(0xFF167E72), secondary = Color(0xFF167E72))) {
        Surface(Modifier.fillMaxSize()) { Screen(this) }
      }
    }
  }

  override fun onStart() {
    super.onStart()
    visible = true
    getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(networkWatch)
    refresh()
  }

  override fun onStop() {
    visible = false
    runCatching { getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(networkWatch) }
    refresh()
    super.onStop()
  }

  /** Syncs while the screen is in front and backing up can work now. */
  fun refresh() = Core.later { refreshNow() }

  private fun refreshNow() {
    val wanted = visible && Photos.ready(this) && Network.allowed(this) && Core.state().room.isNotEmpty()
    if (wanted && !syncing) {
      Photos.apply(this)
      Core.acquire(this)
      syncing = true
    } else if (!wanted && syncing) {
      Core.release()
      syncing = false
    }
  }

  /** The settings changed: the folders, the background runs, this screen's sync. */
  fun settingsChanged() = Core.later {
    Photos.apply(this)
    Backup.schedule(this)
    refreshNow()
  }

  fun open(url: String) = startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))

  fun openAppSettings() =
    startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
}

/** The app on the website (the copy from there updates from there). */
private const val WEBSITE_APK = "https://streaming-cdn.ewin888.com/downloads/FolderSync.apk"

@Composable
private fun Screen(activity: MainActivity) {
  var loaded by remember { mutableStateOf<PhoneState?>(null) }
  // Changes outside the sync's state (permissions, settings) redraw too.
  var tick by remember { mutableIntStateOf(0) }
  val scope = rememberCoroutineScope()
  val reload: () -> Unit = { scope.launch { loaded = withContext(Dispatchers.IO) { Core.state() } } }
  LaunchedEffect(Unit) {
    while (true) {
      loaded = withContext(Dispatchers.IO) { Core.state() }
      activity.refresh()
      tick++
      delay(1_000)
    }
  }
  // The copy from the website: a newer version there, looked for once a start.
  var newer by remember { mutableStateOf("") }
  if (BuildConfig.WEBSITE_BUILD) LaunchedEffect(Unit) {
    newer = withContext(Dispatchers.IO) { Core.newerVersion(activity) }
  }
  val state = loaded
  Column(
    Modifier.fillMaxSize().safeDrawingPadding().verticalScroll(rememberScrollState()).padding(16.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp),
  ) {
    Text("FolderSync", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold)
    if (newer.isNotEmpty()) Card(Modifier.fillMaxWidth().testTag("newer")) {
      Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text("有新版本 $newer", fontWeight = FontWeight.SemiBold)
        Text("下載後打開安裝即可更新，設定和備份紀錄都會保留。")
        Button(onClick = { activity.open(WEBSITE_APK) }) { Text("下載新版本") }
      }
    }
    if (state == null) {
      // The first look at the sync's state (a moment).
    } else if (state.room.isEmpty()) {
      JoinRoom(activity, reload)
    } else {
      RoomCard(activity, state, reload)
      BackupCard(activity, state, tick)
      PhoneCard(activity, state, reload)
    }
  }
}

@Composable
private fun JoinRoom(activity: MainActivity, changed: () -> Unit) {
  var code by remember { mutableStateOf("") }
  var error by remember { mutableStateOf<String?>(null) }
  val scope = rememberCoroutineScope()
  Text("把手機的相片和影片自動備份到你的電腦。")
  Text("在電腦的 FolderSync 設定裡找到房間代碼（或網頁版連結），輸入到這裡：")
  OutlinedTextField(
    value = code, onValueChange = { code = it; error = null }, label = { Text("房間代碼") }, singleLine = true,
    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false),
    modifier = Modifier.fillMaxWidth().testTag("room-code"),
  )
  error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
  Button(onClick = {
    scope.launch {
      error = withContext(Core.serial) { Core.join(code) }
      if (error == null) {
        activity.settingsChanged()
        changed()
      }
    }
  }, enabled = code.isNotBlank(), modifier = Modifier.testTag("join")) { Text("加入") }
  Text(
    "手機只把相片和影片傳到電腦，不會下載電腦上的資料夾；要看房間裡的檔案，加入後可以用網頁版。",
    style = MaterialTheme.typography.bodySmall,
  )
}

@Composable
private fun RoomCard(activity: MainActivity, state: PhoneState, changed: () -> Unit) {
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Text("房間 ${state.room}", fontWeight = FontWeight.SemiBold)
      Text(
        if (state.connected.isNotEmpty()) "在線上的電腦：" + state.connected.joinToString("、")
        else if (state.running) "目前沒有電腦在線上。電腦開著 FolderSync 時才能備份。"
        else "備份進行時會連到房間裡的電腦。",
        modifier = Modifier.testTag("devices"),
      )
      if (state.relayQuota) Text("今天這個網路的中繼額度已用完，只能直接連線。", style = MaterialTheme.typography.bodySmall)
      Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        if (state.web.isNotEmpty()) OutlinedButton(onClick = { activity.open(state.web) }) { Text("瀏覽房間的檔案") }
        TextButton(onClick = {
          Core.later { Core.leave() }
          activity.settingsChanged()
          changed()
        }) { Text("離開房間") }
      }
    }
  }
}

@Composable
private fun BackupCard(activity: MainActivity, state: PhoneState, tick: Int) {
  val context = activity
  var backup by remember { mutableStateOf(Prefs.backup(context)) }
  var others by remember { mutableStateOf(Prefs.others(context)) }
  var mobileData by remember { mutableStateOf(Prefs.mobileData(context)) }
  val access = remember(tick) { Photos.access(context) }
  val location = remember(tick) { Photos.locationGranted(context) }
  val allowed = remember(tick) { Network.allowed(context) }
  val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
    activity.settingsChanged()
  }
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Setting("自動備份相片和影片", backup, "backup") {
        backup = it
        Prefs.setBackup(context, it)
        if (it && Photos.access(context) != Photos.Access.Full) ask.launch(Photos.permissions())
        activity.settingsChanged()
      }
      if (backup) {
        when (access) {
          Photos.Access.None -> Notice("需要允許讀取相片和影片才能備份。", "允許") { ask.launch(Photos.permissions()) }
          Photos.Access.Partial -> Notice("你只允許了部分相片。要全部備份，請在 App 設定的「相片和影片」改成「全部允許」。", "開啟設定") { activity.openAppSettings() }
          Photos.Access.Full -> {
            if (!location) Notice("沒有「相片位置」權限時，備份的相片會少了拍攝地點。", "允許") {
              ask.launch(arrayOf(Manifest.permission.ACCESS_MEDIA_LOCATION))
            }
            Progress(activity, state, allowed)
          }
        }
        Setting("也備份截圖、下載的圖片和其他影片（Pictures、Movies）", others, "others") {
          others = it
          Prefs.setOthers(context, it)
          activity.settingsChanged()
        }
        Setting("允許使用行動數據（預設只用 Wi-Fi）", mobileData, "mobile-data") {
          mobileData = it
          Prefs.setMobileData(context, it)
          activity.settingsChanged()
        }
        if (mobileData) MobileDataLimit(activity, state)
        Text(
          "有些手機會停掉在背景的 App。如果備份常常停住，請在 App 設定的「電池」改成「不限制」。",
          style = MaterialTheme.typography.bodySmall,
        )
        TextButton(onClick = { activity.openAppSettings() }) { Text("開啟 App 設定") }
      }
    }
  }
}

@Composable
private fun Progress(activity: MainActivity, state: PhoneState, allowed: Boolean) {
  if (state.files > 0) {
    Text("已備份 ${state.backed} / ${state.files} 個", modifier = Modifier.testTag("progress"))
    LinearProgressIndicator(progress = { state.backed.toFloat() / state.files }, modifier = Modifier.fillMaxWidth())
  }
  if (state.pending > 0) {
    Text("還有 ${state.pending} 個（${Formatter.formatShortFileSize(activity, state.pendingBytes)}）等待備份")
  }
  val status = when {
    !allowed && !Network.connected(activity) -> "沒有網路連線"
    !allowed && state.mobileDataOver -> "今天的行動數據上限已用完，等待 Wi-Fi"
    !allowed -> "等待 Wi-Fi（或在下面允許使用行動數據）"
    !state.running -> ""
    state.connected.isEmpty() -> "等待電腦上線"
    state.pending > 0 -> "正在備份…"
    state.runningFor > 20 -> "全部都已備份"
    else -> "正在和電腦比對…"
  }
  if (status.isNotEmpty()) Text(status, color = MaterialTheme.colorScheme.primary, modifier = Modifier.testTag("status"))
  if (state.error.isNotEmpty()) Text(state.error, color = MaterialTheme.colorScheme.error)
}

/** A day's mobile data for backing up: the choices (bytes, as shown), 0 for no limit. */
private val mobileDataLimits = listOf(
  100_000_000L to "100 MB", 500_000_000L to "500 MB", 1_000_000_000L to "1 GB", 5_000_000_000L to "5 GB", 0L to "不限",
)

@Composable
private fun MobileDataLimit(activity: MainActivity, state: PhoneState) {
  var open by remember { mutableStateOf(false) }
  val label = mobileDataLimits.firstOrNull { it.first == state.mobileDataLimit }?.second
    ?: Formatter.formatShortFileSize(activity, state.mobileDataLimit)
  Row(verticalAlignment = Alignment.CenterVertically) {
    Text(
      "今天用了 ${Formatter.formatShortFileSize(activity, state.mobileDataUsed)} 行動數據，每天最多",
      Modifier.weight(1f), style = MaterialTheme.typography.bodySmall,
    )
    Box {
      TextButton(onClick = { open = true }, modifier = Modifier.testTag("mobile-data-limit")) { Text(label) }
      DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
        for ((bytes, text) in mobileDataLimits) {
          DropdownMenuItem(text = { Text(text) }, onClick = {
            open = false
            Core.later { Core.setMobileDataLimit(bytes) }
          })
        }
      }
    }
  }
}

@Composable
private fun PhoneCard(activity: MainActivity, state: PhoneState, changed: () -> Unit) {
  var name by remember(state.device) { mutableStateOf(state.device) }
  var error by remember { mutableStateOf<String?>(null) }
  var reports by remember { mutableStateOf(state.errorReports) }
  val scope = rememberCoroutineScope()
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Text("這支手機", fontWeight = FontWeight.SemiBold)
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedTextField(value = name, onValueChange = { name = it; error = null }, label = { Text("名稱（電腦上看到的）") },
          singleLine = true, modifier = Modifier.weight(1f))
        if (name != state.device) Button(onClick = {
          scope.launch {
            error = withContext(Core.serial) { Core.setDeviceName(name) }
            if (error == null) {
              activity.settingsChanged()
              changed()
            }
          }
        }) { Text("儲存") }
      }
      error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
      Setting("出錯或停止運作時自動回報給我們（不含檔名、房間代碼與手機名稱）", reports, "reports") {
        reports = it
        Core.later { Core.setErrorReports(it) }
      }
      Text("版本 ${state.version}", style = MaterialTheme.typography.bodySmall)
    }
  }
}

@Composable
private fun Setting(label: String, checked: Boolean, tag: String, change: (Boolean) -> Unit) {
  Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
    Text(label, Modifier.weight(1f))
    Spacer(Modifier.height(0.dp).padding(start = 8.dp))
    Switch(checked = checked, onCheckedChange = change, modifier = Modifier.testTag(tag))
  }
}

@Composable
private fun Notice(text: String, action: String, onAction: () -> Unit) {
  Column {
    Text(text, color = MaterialTheme.colorScheme.error)
    TextButton(onClick = onAction) { Text(action) }
  }
}
