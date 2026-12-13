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
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.foundation.selection.selectable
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

  /** A room's QR code link the phone opened the app with (app links), until handled. */
  val opened = mutableStateOf<String?>(null)

  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)
    enableEdgeToEdge()
    Core.open(this)
    if (savedInstanceState == null) opened.value = intent?.data?.toString()
    setContent {
      MaterialTheme(colorScheme = lightColorScheme(primary = Color(0xFF167E72), secondary = Color(0xFF167E72))) {
        Surface(Modifier.fillMaxSize()) {
          // Tablets, foldables opened and landscape: a readable column in the middle.
          Box(Modifier.fillMaxSize(), contentAlignment = Alignment.TopCenter) {
            Box(Modifier.widthIn(max = 680.dp)) { Screen(this@MainActivity) }
          }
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
  val look: () -> PhoneState = { Core.state().copy(held = Network.held(activity), pickedWaiting = Picked.waiting(activity)) }
  val reload: () -> Unit = { scope.launch { loaded = withContext(Dispatchers.IO) { look() } } }
  // The pages opened from the main one, the last in front.
  var pages by remember { mutableStateOf(listOf<Page>()) }
  val go: (Page) -> Unit = { pages = pages + it }
  val back: () -> Unit = { pages = pages.dropLast(1) }
  BackHandler(enabled = pages.isNotEmpty(), onBack = back)
  LaunchedEffect(Unit) {
    while (true) {
      loaded = withContext(Dispatchers.IO) {
        Picked.cleanup(activity)
        look()
      }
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
        Text(t(R.string.update_available, newer), fontWeight = FontWeight.SemiBold)
        Text(t(R.string.update_body))
        Button(onClick = { activity.open(WEBSITE_APK) }) { Text(t(R.string.update_download)) }
      }
    }
    if (state != null) OpenedLink(activity, state, reload)
    val page = pages.lastOrNull()
    if (state != null && state.room.isEmpty() && page != null) pages = emptyList()
    if (state != null && page != null && state.room.isNotEmpty()) {
      when (page) {
        is Page.Choose -> ChoosePage(state, go, back)
        is Page.Browse -> BrowsePage(activity, page, go, back)
        is Page.Local -> LocalPage(activity, page, go, back)
      }
    } else if (state == null) {
      // The first look at the sync's state (a moment).
    } else if (state.room.isEmpty()) {
      JoinRoom(activity, reload)
    } else {
      RoomCard(activity, state, reload)
      BackupCard(activity, state, tick)
      FilesCard(activity, state, go)
      PhoneCard(activity, state, reload)
    }
  }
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

@Composable
private fun JoinRoom(activity: MainActivity, changed: () -> Unit) {
  var code by remember { mutableStateOf("") }
  var error by remember { mutableStateOf<String?>(null) }
  var scanning by remember { mutableStateOf(false) }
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
  Text(t(R.string.app_tagline))
  Text(t(R.string.join_where_qr))
  if (scanning) {
    RoomScanner(onCode = { scanning = false; joinWith(it) }, onCancel = { scanning = false })
  } else {
    Button(onClick = { error = null; scanning = true }, modifier = Modifier.testTag("scan")) { Text(t(R.string.scan_qr)) }
  }
  Text(t(R.string.or_enter_code))
  OutlinedTextField(
    value = code, onValueChange = { code = it; error = null }, label = { Text(t(R.string.room_code)) }, singleLine = true,
    keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false),
    modifier = Modifier.fillMaxWidth().testTag("room-code"),
  )
  error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
  OutlinedButton(onClick = { joinWith(code) }, enabled = code.isNotBlank(), modifier = Modifier.testTag("join")) { Text(t(R.string.join)) }
  Text(
    t(R.string.join_note),
    style = MaterialTheme.typography.bodySmall,
  )
}

@Composable
private fun RoomCard(activity: MainActivity, state: PhoneState, changed: () -> Unit) {
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Text(t(R.string.room_title, state.room), fontWeight = FontWeight.SemiBold)
      Text(
        if (state.connected.isNotEmpty()) t(R.string.computers_online, state.connected.joinToString(t(R.string.list_separator)))
        else if (state.held) Network.HELD_HERE
        else if (state.running) t(R.string.no_computer_online)
        else t(R.string.connects_when_needed),
        modifier = Modifier.testTag("devices"),
      )
      if (state.relayQuota) Text(t(R.string.relay_quota), style = MaterialTheme.typography.bodySmall)
      Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        if (state.web.isNotEmpty()) OutlinedButton(onClick = { activity.open(state.web) }) { Text(t(R.string.browse_room_files)) }
        TextButton(onClick = {
          Core.later { Core.leave() }
          activity.settingsChanged()
          changed()
        }) { Text(t(R.string.leave_room)) }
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
  var picking by remember { mutableStateOf(Prefs.picking(context)) }
  var pickedNote by remember { mutableStateOf<String?>(null) }
  val pick = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia()) { uris ->
    if (uris.isNotEmpty()) Core.later {
      val copied = Picked.add(context, uris)
      pickedNote = if (copied == uris.size) t(R.string.picked_added, copied) else t(R.string.picked_partly, copied, uris.size)
      activity.settingsChanged()
    }
  }
  val waiting = state.pickedWaiting
  val access = remember(tick) { Photos.access(context) }
  val location = remember(tick) { Photos.locationGranted(context) }
  val allowed = remember(tick) { Network.allowed(context) }
  val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) {
    activity.settingsChanged()
  }
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Setting(t(R.string.backup_photos), backup, "backup") {
        backup = it
        Prefs.setBackup(context, it)
        if (it && !picking && Photos.access(context) != Photos.Access.Full) ask.launch(Photos.permissions())
        activity.settingsChanged()
      }
      if (backup) {
        Choice(t(R.string.scope_all), !picking, "scope-all") {
          picking = false
          Prefs.setScope(context, "all")
          if (Photos.access(context) != Photos.Access.Full) ask.launch(Photos.permissions())
          activity.settingsChanged()
        }
        Choice(t(R.string.scope_selected), picking, "scope-selected") {
          picking = true
          Prefs.setScope(context, "selected")
          activity.settingsChanged()
        }
      }
      if (backup && picking) {
        Button(
          onClick = { pick.launch(androidx.activity.result.PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) },
          modifier = Modifier.testTag("pick"),
        ) { Text(t(R.string.pick_photos)) }
        pickedNote?.let { Text(it) }
        Text(
          if (waiting > 0) (if (state.connected.isEmpty()) t(R.string.picked_waiting_offline, waiting) else t(R.string.picked_waiting, waiting) + "…")
          else t(R.string.picked_where, t(R.string.folder_picked, state.device)),
          modifier = Modifier.testTag("picked-waiting"),
        )
      }
      if (backup && !picking) {
        when (access) {
          Photos.Access.None -> Notice(t(R.string.photos_needed), t(R.string.allow)) { ask.launch(Photos.permissions()) }
          Photos.Access.Partial -> Notice(t(R.string.photos_partial), t(R.string.open_settings)) { activity.openAppSettings() }
          Photos.Access.Full -> {
            if (!location) Notice(t(R.string.location_needed), t(R.string.allow)) {
              ask.launch(arrayOf(Manifest.permission.ACCESS_MEDIA_LOCATION))
            }
            Progress(activity, state, allowed)
          }
        }
        Setting(t(R.string.backup_others), others, "others") {
          others = it
          Prefs.setOthers(context, it)
          activity.settingsChanged()
        }
      }
      Setting(t(R.string.mobile_data), mobileData, "mobile-data") {
        mobileData = it
        Prefs.setMobileData(context, it)
        activity.settingsChanged()
      }
      if (mobileData) MobileDataLimit(activity, state)
      if (backup || state.kept.isNotEmpty()) {
        Text(
          t(R.string.battery_note),
          style = MaterialTheme.typography.bodySmall,
        )
        TextButton(onClick = { activity.openAppSettings() }) { Text(t(R.string.open_app_settings)) }
      }
    }
  }
}

@Composable
private fun Progress(activity: MainActivity, state: PhoneState, allowed: Boolean) {
  if (state.files > 0) {
    Text(t(R.string.backed_up, state.backed, state.files), modifier = Modifier.testTag("progress"))
    LinearProgressIndicator(progress = { state.backed.toFloat() / state.files }, modifier = Modifier.fillMaxWidth())
  }
  if (state.pending > 0) {
    Text(t(R.string.pending_size, state.pending, Formatter.formatShortFileSize(activity, state.pendingBytes)))
  }
  val status = when {
    !allowed && !Network.connected(activity) -> t(R.string.status_offline)
    !allowed && state.mobileDataOver -> t(R.string.status_data_used)
    !allowed -> t(R.string.status_wifi)
    !state.running -> ""
    state.connected.isEmpty() -> t(R.string.status_no_computer)
    state.pending > 0 -> t(R.string.status_backing_up)
    state.runningFor > 20 -> t(R.string.status_done)
    else -> t(R.string.status_comparing)
  }
  if (status.isNotEmpty()) Text(status, color = MaterialTheme.colorScheme.primary, modifier = Modifier.testTag("status"))
  if (state.error.isNotEmpty()) Text(state.error, color = MaterialTheme.colorScheme.error)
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
    Text(
      t(R.string.data_used_today, Formatter.formatShortFileSize(activity, state.mobileDataUsed)),
      Modifier.weight(1f), style = MaterialTheme.typography.bodySmall,
    )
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
private fun PhoneCard(activity: MainActivity, state: PhoneState, changed: () -> Unit) {
  var name by remember(state.device) { mutableStateOf(state.device) }
  var error by remember { mutableStateOf<String?>(null) }
  var reports by remember { mutableStateOf(state.errorReports) }
  val scope = rememberCoroutineScope()
  Card(Modifier.fillMaxWidth()) {
    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
      Text(t(R.string.phone_section), fontWeight = FontWeight.SemiBold)
      Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        OutlinedTextField(value = name, onValueChange = { name = it; error = null }, label = { Text(t(R.string.phone_name)) },
          singleLine = true, modifier = Modifier.weight(1f))
        if (name != state.device) Button(onClick = {
          scope.launch {
            error = withContext(Core.serial) { Core.setDeviceName(name) }
            if (error == null) {
              activity.settingsChanged()
              changed()
            }
          }
        }) { Text(t(R.string.save)) }
      }
      error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
      Setting(t(R.string.error_reports), reports, "reports") {
        reports = it
        Core.later { Core.setErrorReports(it) }
      }
      Text(t(R.string.version, state.version), style = MaterialTheme.typography.bodySmall)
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
private fun Choice(label: String, selected: Boolean, tag: String, choose: () -> Unit) {
  Row(Modifier.fillMaxWidth().selectable(selected = selected, onClick = choose).testTag(tag), verticalAlignment = Alignment.CenterVertically) {
    RadioButton(selected = selected, onClick = choose)
    Text(label)
  }
}

@Composable
private fun Notice(text: String, action: String, onAction: () -> Unit) {
  Column {
    Text(text, color = MaterialTheme.colorScheme.error)
    TextButton(onClick = onAction) { Text(action) }
  }
}
