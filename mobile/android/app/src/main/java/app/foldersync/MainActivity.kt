package app.foldersync

import android.content.Intent
import android.net.ConnectivityManager
import android.net.Network as AndroidNetwork
import android.net.Uri
import android.os.Bundle
import android.widget.Toast
import android.provider.Settings
import android.text.format.Formatter
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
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
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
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
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.size
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.TopAppBar
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.style.TextAlign
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

class MainActivity : ComponentActivity() {
  /** This screen holds the sync (in front, backing up can work); on [Core.serial] only. */
  @Volatile private var syncing = false
  @Volatile private var visible = false
  private val networkWatch = object : ConnectivityManager.NetworkCallback() {
    override fun onAvailable(network: AndroidNetwork) = runOnUiThread { refresh() }
    override fun onLost(network: AndroidNetwork) = runOnUiThread { refresh() }
    override fun onCapabilitiesChanged(network: AndroidNetwork, capabilities: android.net.NetworkCapabilities) = runOnUiThread { refresh() }
  }

  /** A room's QR code link the phone opened the app with (app links), until handled. */
  val opened = mutableStateOf<String?>(null)

  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)
    enableEdgeToEdge()
    Core.open(this)
    if (savedInstanceState == null) opened.value = intent?.data?.toString()
    setContent {
      MaterialTheme(colorScheme = lightColorScheme(
        primary = Color(0xFF167E72), secondary = Color(0xFF167E72),
        primaryContainer = Color(0xFFD3EEEA), onPrimaryContainer = Color(0xFF0B3D37),
        background = Color.White, surface = Color.White,
      )) {
        Surface(Modifier.fillMaxSize()) {
          // Tablets, foldables opened and landscape: a readable column in the middle.
          Screen(this@MainActivity)
        }
      }
    }
  }

  override fun onNewIntent(intent: Intent) {
    super.onNewIntent(intent)
    setIntent(intent)
    intent.data?.let { opened.value = it.toString() }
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
    // Files still on their way go on after the app is left: at once when the
    // last look says so, or just after "Sync all photos" (not counted yet).
    // The system lets a notification take over only for seconds from here.
    if (syncing && Network.allowed(this)) {
      val fresh = System.currentTimeMillis() - changedAt < 60_000 && Photos.anything(this)
      if (fresh || Core.last.pending > 0 || Core.last.keptBusy > 0) Backup.continueNow(this)
      else Core.later { if (Backup.busy()) Backup.continueNow(this) }
    }
    refresh()
    super.onStop()
  }

  /** Syncs while the screen is in front and backing up can work now. */
  fun refresh() = Core.later { refreshNow() }

  private fun refreshNow() {
    // In front, in a room: synced (the photos, the kept files, and the room's folders to choose from).
    val wanted = visible && Network.allowed(this) && Core.state().room.isNotEmpty()
    if (wanted && !syncing) {
      Photos.apply(this)
      Core.acquire(this)
      syncing = true
    } else if (!wanted && syncing) {
      Core.release()
      syncing = false
    }
  }

  /** When the settings last changed. */
  @Volatile private var changedAt = 0L

  /** The settings changed: the folders, the background runs, this screen's sync. */
  fun settingsChanged() {
    changedAt = System.currentTimeMillis()
    Core.later {
      Photos.apply(this)
      Backup.schedule(this)
      refreshNow()
    }
  }

  fun open(url: String) = startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))

  /** Asks for permissions, then applies the settings. */
  var ask: (Array<String>) -> Unit = {}

  /** Asks for the photos (and where they were taken). */
  fun askPhotos() = ask(Photos.permissions())

  /** "+" > sync all photos: every photo goes to the computer, new ones too. */
  fun syncAllPhotos() {
    Prefs.setAskedPhotos(this)
    Prefs.setBackup(this, true)
    // Together, one after the other; the notifications only the first time.
    val wanted = (if (Photos.access(this) != Photos.Access.Full) Photos.permissions() else emptyArray()) + Backup.askNotifications(this)
    if (wanted.isNotEmpty()) ask(wanted)
    settingsChanged()
    Toast.makeText(this, t(R.string.photos_syncing), Toast.LENGTH_LONG).show()
  }

  fun openAppSettings() =
    startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", packageName, null)))
}

private const val PRIVACY = "https://github.com/maxwelllin-kingkey/foldersync/blob/main/PRIVACY.md"
/** The app on the website (the copy from there updates from there). */
private const val WEBSITE_APK = "https://streaming-cdn.ewin888.com/downloads/FolderSync.apk"

/** The pages over the first screen, the last in front. */
sealed interface Page {
  data class Folder(val folder: HomeFolder, val dir: String) : Page
  data object Settings : Page
  data object Advanced : Page
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Screen(activity: MainActivity) {
  var loaded by remember { mutableStateOf<PhoneState?>(null) }
  var home by remember { mutableStateOf(HomeView()) }
  // Changes outside the sync's state (permissions, settings) redraw too.
  var tick by remember { mutableIntStateOf(0) }
  val scope = rememberCoroutineScope()
  val look: () -> PhoneState = { Core.state().copy(held = Network.held(activity)) }
  val reload: () -> Unit = { scope.launch { loaded = withContext(Dispatchers.IO) { look() } } }
  var pages by remember { mutableStateOf(listOf<Page>()) }
  val go: (Page) -> Unit = { pages = pages + it }
  val back: () -> Unit = { pages = pages.dropLast(1) }
  BackHandler(enabled = pages.isNotEmpty(), onBack = back)
  val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
    activity.settingsChanged()
  }
  activity.ask = { ask.launch(it) }
  LaunchedEffect(Unit) {
    while (true) {
      val state = withContext(Dispatchers.IO) { look() }
      loaded = state
      if (state.room.isNotEmpty()) home = withContext(Dispatchers.IO) { Core.home() }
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
  val state = loaded ?: return
  OpenedLink(activity, state, reload)
  if (state.room.isEmpty()) {
    if (pages.isNotEmpty()) pages = emptyList()
    Box(Modifier.fillMaxSize().safeDrawingPadding()) { JoinRoom(activity, reload) }
    return
  }
  val page = pages.lastOrNull()
  Scaffold(
    topBar = {
      TopAppBar(
        title = {
          when (page) {
            null -> Heading(activity, state, home)
            is Page.Folder -> Text(if (page.dir.isEmpty()) page.folder.name else page.dir.substringAfterLast('/'), maxLines = 1)
            Page.Settings -> Text(t(R.string.settings))
            Page.Advanced -> Text(t(R.string.advanced))
          }
        },
        navigationIcon = {
          if (page != null) IconButton(onClick = back, modifier = Modifier.testTag("back")) {
            Icon(painterResource(R.drawable.ic_back), t(R.string.back))
          }
        },
        actions = {
          when (page) {
            null -> IconButton(onClick = { go(Page.Settings) }, modifier = Modifier.testTag("settings")) {
              Icon(painterResource(R.drawable.ic_settings), t(R.string.settings))
            }
            is Page.Folder -> FolderMenu(activity, page.folder, page.dir)
            else -> {}
          }
        },
      )
    },
  ) { padding ->
    Box(Modifier.fillMaxSize().padding(padding), contentAlignment = Alignment.TopCenter) {
      Box(Modifier.widthIn(max = 680.dp).fillMaxSize()) {
        when (page) {
          null -> HomeList(activity, state, home, newer, go)
          is Page.Folder -> FolderScreen(activity, page.folder, page.dir, go)
          Page.Settings -> SettingsPage(activity, state, go) { pages = emptyList(); reload() }
          Page.Advanced -> AdvancedPage(activity, state) { pages = emptyList() }
        }
      }
    }
  }
}

/** The computer's name, and whether it is on. */
@Composable
private fun Heading(activity: MainActivity, state: PhoneState, home: HomeView) {
  val online = home.computers.isNotEmpty()
  val status = when {
    online -> t(R.string.status_online)
    !Network.connected(activity) -> t(R.string.status_offline)
    state.held -> t(R.string.status_wifi)
    home.connecting -> t(R.string.status_connecting)
    else -> t(R.string.status_computer_off)
  }
  Column {
    Text(if (online) home.computers.joinToString(t(R.string.list_separator)) else t(R.string.my_computer), maxLines = 1)
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp), modifier = Modifier.testTag("devices")) {
      Box(Modifier.size(7.dp).clip(CircleShape).background(if (online) Color(0xFF2E9E4F) else Color.Gray))
      Text(status, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
  }
}

/** The first screen: the computer's folders, what the phone sent, its photos. */
@Composable
private fun HomeList(activity: MainActivity, state: PhoneState, home: HomeView, newer: String, go: (Page) -> Unit) {
  Box(Modifier.fillMaxSize()) {
    LazyColumn(Modifier.fillMaxSize()) {
      if (newer.isNotEmpty()) item {
        Card(Modifier.fillMaxWidth().padding(16.dp).testTag("newer")) {
          Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(t(R.string.update_available, newer), fontWeight = FontWeight.SemiBold)
            Text(t(R.string.update_body))
            Button(onClick = { activity.open(WEBSITE_APK) }) { Text(t(R.string.update_download)) }
          }
        }
      }
      if (home.folders.isEmpty()) item {
        Text(t(R.string.home_empty), Modifier.padding(16.dp).testTag("home-empty"), color = MaterialTheme.colorScheme.onSurfaceVariant)
      }
      items(home.folders, key = { it.id }) { folder ->
        HomeRow(
          if (folder.phone) R.drawable.ic_phone else R.drawable.ic_folder,
          folder.name,
          if (folder.pending > 0) t(R.string.folder_waiting, folder.pending) else "",
          folder.online || folder.phone,
          Modifier.testTag("folder-${folder.name}"),
        ) { go(Page.Folder(folder, "")) }
      }
      if (Prefs.backup(activity)) item {
        val readable = Photos.access(activity) == Photos.Access.Full
        var menu by remember { mutableStateOf(false) }
        if (menu) PhotosMenu(activity, readable) { menu = false }
        HomeRow(
          R.drawable.ic_image, t(R.string.photos_row),
          when {
            !readable -> t(R.string.photos_allow)
            state.pending > 0 -> t(R.string.photos_waiting, state.pending)
            state.files > 0 -> t(R.string.photos_all_sent)
            else -> ""
          },
          true, Modifier.testTag("photos-status"),
        ) { menu = true }
      }
      item { Box(Modifier.padding(48.dp)) }
    }
    AddButton(activity, null, "", Modifier.align(Alignment.BottomEnd)) {}
  }
}

@Composable
private fun HomeRow(icon: Int, title: String, detail: String, bright: Boolean, modifier: Modifier, tap: () -> Unit) {
  Row(
    modifier.fillMaxWidth().clickable(onClick = tap).padding(horizontal = 16.dp, vertical = 14.dp),
    verticalAlignment = Alignment.CenterVertically,
    horizontalArrangement = Arrangement.spacedBy(16.dp),
  ) {
    Icon(
      painterResource(icon), null, Modifier.size(30.dp),
      tint = if (bright) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
    )
    Column(Modifier.weight(1f)) {
      Text(title, style = MaterialTheme.typography.titleMedium)
      if (detail.isNotEmpty()) Text(detail, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
  }
}

/** The photos row tapped: photo access, if missing, or stop syncing them. */
@Composable
private fun PhotosMenu(activity: MainActivity, readable: Boolean, close: () -> Unit) {
  val access = Photos.access(activity)
  AlertDialog(
    onDismissRequest = close,
    title = { Text(t(R.string.photos_row)) },
    text = {
      Text(
        when (access) {
          Photos.Access.Full -> t(R.string.stop_all_photos_body)
          Photos.Access.Partial -> t(R.string.photos_partial)
          Photos.Access.None -> t(R.string.photos_needed)
        },
      )
    },
    confirmButton = {
      if (!readable) TextButton(onClick = {
        close()
        if (access == Photos.Access.Partial) activity.openAppSettings() else activity.askPhotos()
      }) { Text(t(if (access == Photos.Access.Partial) R.string.open_settings else R.string.photos_allow)) }
    },
    dismissButton = {
      TextButton(onClick = {
        close()
        Prefs.setBackup(activity, false)
        activity.settingsChanged()
      }, modifier = Modifier.testTag("stop-all-photos")) { Text(t(R.string.stop_all_photos), color = MaterialTheme.colorScheme.error) }
    },
  )
}

/** Everything else, out of the way. */
@Composable
private fun SettingsPage(activity: MainActivity, state: PhoneState, go: (Page) -> Unit, switched: () -> Unit) {
  val context = activity
  var mobileData by remember { mutableStateOf(Prefs.mobileData(context)) }
  var name by remember(state.device) { mutableStateOf(state.device) }
  var error by remember { mutableStateOf<String?>(null) }
  var scanning by remember { mutableStateOf(false) }
  var joinError by remember { mutableStateOf<String?>(null) }
  val scope = rememberCoroutineScope()
  Column(
    Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
    verticalArrangement = Arrangement.spacedBy(12.dp),
  ) {
    // The room this phone is in, and another one at a tap (its QR code, a picture of it, or its code).
    Row(verticalAlignment = Alignment.CenterVertically) {
      Text(t(R.string.room_code), Modifier.weight(1f))
      Text(state.room, fontWeight = FontWeight.SemiBold, modifier = Modifier.testTag("room"))
    }
    if (scanning) {
      RoomScanner(
        onCode = { code ->
          scanning = false
          scope.launch {
            joinError = withContext(Core.serial) { Core.join(code) }
            if (joinError == null) {
              activity.settingsChanged()
              switched()
            }
          }
        },
        onCancel = { scanning = false },
        withCode = true,
      )
    } else {
      OutlinedButton(onClick = { joinError = null; scanning = true }, modifier = Modifier.fillMaxWidth().testTag("connect-other")) {
        Text(t(R.string.connect_other))
      }
    }
    joinError?.let { Text(it, color = MaterialTheme.colorScheme.error) }
    HorizontalDivider()
    Setting(t(R.string.use_mobile_data), mobileData, "mobile-data") {
      mobileData = it
      Prefs.setMobileData(context, it)
      activity.settingsChanged()
    }
    if (mobileData) MobileDataLimit(activity, state)
    HorizontalDivider()
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
      OutlinedTextField(value = name, onValueChange = { name = it; error = null }, label = { Text(t(R.string.phone_name)) },
        singleLine = true, modifier = Modifier.weight(1f))
      if (name != state.device && name.isNotBlank()) Button(onClick = {
        scope.launch {
          error = withContext(Core.serial) { Core.setDeviceName(name) }
          if (error == null) activity.settingsChanged()
        }
      }) { Text(t(R.string.save)) }
    }
    error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
    HorizontalDivider()
    Text(
      t(R.string.advanced),
      Modifier.fillMaxWidth().clickable { go(Page.Advanced) }.padding(vertical = 8.dp).testTag("advanced"),
    )
  }
}

/** What few people need. */
@Composable
private fun AdvancedPage(activity: MainActivity, state: PhoneState, left: () -> Unit) {
  var reports by remember { mutableStateOf(state.errorReports) }
  var leaving by remember { mutableStateOf(false) }
  Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
    Setting(t(R.string.error_reports), reports, "reports") {
      reports = it
      Core.later { Core.setErrorReports(it) }
    }
    Text(t(R.string.battery_note), style = MaterialTheme.typography.bodySmall)
    if (state.error.isNotEmpty()) Text(state.error, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
    Text(t(R.string.version, state.version), style = MaterialTheme.typography.bodySmall)
    Text(
      t(R.string.privacy_policy),
      Modifier.fillMaxWidth().clickable { runCatching { activity.open(PRIVACY) } }.padding(vertical = 8.dp).testTag("privacy"),
    )
    HorizontalDivider()
    TextButton(onClick = { leaving = true }, modifier = Modifier.testTag("disconnect")) {
      Text(t(R.string.disconnect), color = MaterialTheme.colorScheme.error)
    }
  }
  if (leaving) AlertDialog(
    onDismissRequest = { leaving = false },
    title = { Text(t(R.string.disconnect_confirm)) },
    confirmButton = {
      TextButton(onClick = {
        leaving = false
        Core.later { Core.leave() }
        activity.settingsChanged()
        left()
      }, modifier = Modifier.testTag("disconnect-confirm")) { Text(t(R.string.disconnect), color = MaterialTheme.colorScheme.error) }
    },
    dismissButton = { TextButton(onClick = { leaving = false }) { Text(t(R.string.cancel)) } },
  )
}

/**
 * A room's QR code scanned with the phone's camera opens the app with its
 * link: out of a room it joins at once; in another room it asks first.
 */
@Composable
private fun OpenedLink(activity: MainActivity, state: PhoneState, changed: () -> Unit) {
  val link = activity.opened.value ?: return
  val scope = rememberCoroutineScope()
  val code = remember(link) { Core.roomOf(link) }
  var failed by remember(link) { mutableStateOf<String?>(null) }
  val done: () -> Unit = { activity.opened.value = null }
  val join: () -> Unit = {
    scope.launch {
      val error = withContext(Core.serial) { Core.join(link) }
      if (error == null) {
        done()
        activity.settingsChanged()
        changed()
      } else {
        failed = error
      }
    }
  }
  val other = code.isNotEmpty() && state.room.isNotEmpty() && state.room != code
  LaunchedEffect(link) {
    when {
      code.isNotEmpty() && state.room == code -> done()
      code.isNotEmpty() && state.room.isEmpty() -> join()
    }
  }
  val problem = failed ?: if (code.isEmpty()) t(R.string.link_not_room) else null
  if (problem != null || other) {
    AlertDialog(
      onDismissRequest = done,
      title = { Text(if (problem != null) t(R.string.join_failed) else t(R.string.switch_room_title, code)) },
      text = { Text(problem ?: t(R.string.switch_room_body, state.room)) },
      confirmButton = {
        if (problem == null) TextButton(onClick = join, modifier = Modifier.testTag("switch-room")) { Text(t(R.string.switch_room)) }
        else TextButton(onClick = done) { Text(t(R.string.ok)) }
      },
      dismissButton = {
        if (problem == null) TextButton(onClick = done, modifier = Modifier.testTag("stay")) { Text(t(R.string.stay_in_room)) }
      },
    )
  }
}

/** Not connected yet: scan the computer's QR code (or type its code). */
@Composable
private fun JoinRoom(activity: MainActivity, changed: () -> Unit) {
  var code by remember { mutableStateOf("") }
  var error by remember { mutableStateOf<String?>(null) }
  var scanning by remember { mutableStateOf(false) }
  var typing by remember { mutableStateOf(false) }
  val scope = rememberCoroutineScope()
  val joinWith: (String) -> Unit = { entered ->
    scope.launch {
      error = withContext(Core.serial) { Core.join(entered) }
      if (error == null) {
        activity.settingsChanged()
        changed()
      }
    }
  }
  Column(
    Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(24.dp),
    horizontalAlignment = Alignment.CenterHorizontally,
    verticalArrangement = Arrangement.spacedBy(16.dp),
  ) {
    Spacer(Modifier.height(40.dp))
    Icon(painterResource(R.drawable.ic_computer), null, Modifier.size(72.dp), tint = MaterialTheme.colorScheme.primary)
    Text(t(R.string.connect_title), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center)
    Text(t(R.string.connect_hint), textAlign = TextAlign.Center, color = MaterialTheme.colorScheme.onSurfaceVariant)
    if (scanning) {
      RoomScanner(onCode = { scanning = false; joinWith(it) }, onCancel = { scanning = false })
    } else {
      Button(onClick = { error = null; scanning = true }, modifier = Modifier.fillMaxWidth().testTag("scan")) { Text(t(R.string.scan_qr)) }
    }
    if (typing) {
      OutlinedTextField(
        value = code, onValueChange = { code = it; error = null }, label = { Text(t(R.string.connect_code)) }, singleLine = true,
        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false),
        modifier = Modifier.fillMaxWidth().testTag("room-code"),
      )
      OutlinedButton(onClick = { joinWith(code) }, enabled = code.isNotBlank(), modifier = Modifier.testTag("join")) { Text(t(R.string.connect)) }
    } else {
      TextButton(onClick = { typing = true }, modifier = Modifier.testTag("enter-code")) { Text(t(R.string.enter_code)) }
    }
    error?.let { Text(it, color = MaterialTheme.colorScheme.error, textAlign = TextAlign.Center) }
  }
}

/** A day's mobile data for backing up: the choices (bytes, as shown), 0 for no limit. */
private fun mobileDataLimits() = listOf(
  100_000_000L to "100 MB", 500_000_000L to "500 MB", 1_000_000_000L to "1 GB", 5_000_000_000L to "5 GB", 0L to t(R.string.data_unlimited),
)

@Composable
private fun MobileDataLimit(activity: MainActivity, state: PhoneState) {
  var open by remember { mutableStateOf(false) }
  val label = mobileDataLimits().firstOrNull { it.first == state.mobileDataLimit }?.second
    ?: Formatter.formatShortFileSize(activity, state.mobileDataLimit)
  Row(verticalAlignment = Alignment.CenterVertically) {
    Column(Modifier.weight(1f)) {
      Text(t(R.string.daily_limit))
      Text(
        t(R.string.data_used_today, Formatter.formatShortFileSize(activity, state.mobileDataUsed)),
        style = MaterialTheme.typography.bodySmall,
      )
    }
    Box {
      TextButton(onClick = { open = true }, modifier = Modifier.testTag("mobile-data-limit")) { Text(label) }
      DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
        for ((bytes, text) in mobileDataLimits()) {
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
