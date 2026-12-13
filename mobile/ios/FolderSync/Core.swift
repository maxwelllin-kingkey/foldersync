import Foldersync
import Foundation
import Network

/// The sync (the Go package foldersync, shared with the computers' app).
/// One per process: the screen in front and the background runs each hold
/// it while they need it, and it stops when nobody does. Its calls can take
/// a while (stopping waits for its last save, a change restarts it), so all
/// of them run on `queue`, one at a time, never on the main thread.
enum Core {
    static let queue = DispatchQueue(label: "app.foldersync.core", qos: .utility)
    private static var users = 0
    private static var opened = false
    /// The phone's name the first time the app starts (set on the main thread at launch).
    static var deviceName = "iPhone"

    /// Runs `work` on the sync's queue.
    static func run<T>(_ work: @escaping () -> T) async -> T {
        await withCheckedContinuation { continuation in
            queue.async { continuation.resume(returning: work()) }
        }
    }

    /// The app's own folder; not backed up to iCloud (the photos are there already).
    static let support: URL = {
        var url = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("FolderSync", isDirectory: true)
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? url.setResourceValues(values)
        return url
    }()

    static var version: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.0.0"
    }

    // Everything below: on `queue`.

    /// The files kept of the room's folders: the app's Documents, which the
    /// Files app shows (On My iPhone > FolderSync).
    static let filesRoot: URL = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0]

    static func open() {
        if opened { return }
        var error: NSError?
        let data = support.appendingPathComponent("core", isDirectory: true)
        // The sync's own messages in the language the app shows.
        FoldersyncSetLanguage(Bundle.main.preferredLocalizations.first ?? "en")
        opened = FoldersyncOpen(data.path, deviceName, version, &error)
        if opened { _ = FoldersyncSetFilesRoot(filesRoot.path, &error) }
    }

    static func acquire() {
        open()
        users += 1
        if users == 1 {
            var error: NSError?
            _ = FoldersyncStart(&error)
        }
    }

    static func release() {
        guard users > 0 else { return }
        users -= 1
        if users == 0 { FoldersyncStop() }
    }

    /// Today's mobile data limit is reached (as of the last look).
    static var mobileDataOver = false

    static func state() -> PhoneState {
        open()
        // What is sent on mobile data counts against the day's limit.
        FoldersyncSetMetered(NetworkWatch.shared.metered)
        let state = PhoneState(json: FoldersyncState())
        mobileDataOver = state.mobileDataOver
        return state
    }

    static func setMobileDataLimit(_ bytes: Int64) {
        open()
        FoldersyncSetMobileDataLimit(bytes)
    }

    private static func message(_ error: NSError?) -> String {
        error?.localizedDescription ?? L("error_generic")
    }

    static func join(_ entered: String) -> String? {
        open()
        var error: NSError?
        return FoldersyncJoin(entered, &error) ? nil : message(error)
    }

    /// The room code in a code, a room link or a QR code's link; "" when none.
    static func roomOf(_ entered: String) -> String {
        FoldersyncRoomOf(entered)
    }

    static func leave() -> String? {
        open()
        var error: NSError?
        return FoldersyncLeave(&error) ? nil : message(error)
    }

    static func setDeviceName(_ name: String) -> String? {
        open()
        var error: NSError?
        return FoldersyncSetDeviceName(name, &error) ? nil : message(error)
    }

    static func setErrorReports(_ on: Bool) -> String? {
        open()
        var error: NSError?
        return FoldersyncSetErrorReports(on, &error) ? nil : message(error)
    }

    static func setServer(_ origin: String) -> String? {
        open()
        var error: NSError?
        return FoldersyncSetServer(origin, &error) ? nil : message(error)
    }

    static func setPhotoFolders(_ json: String) -> String? {
        open()
        var error: NSError?
        return FoldersyncSetPhotoFolders(json, &error) ? nil : message(error)
    }

    static func delivered() -> [String] {
        guard opened, let data = FoldersyncDelivered().data(using: .utf8) else { return [] }
        return (try? JSONSerialization.jsonObject(with: data)) as? [String] ?? []
    }

    static func roomFolders() -> [RoomFolder] {
        open()
        return RoomFolder.parse(FoldersyncRoomFolders())
    }

    static func browse(_ folderID: String, _ dir: String) -> BrowseView {
        open()
        return BrowseView(json: FoldersyncBrowse(folderID, dir))
    }

    static func choose(_ folderID: String, _ path: String, dir: Bool, on: Bool) -> String? {
        open()
        var error: NSError?
        return FoldersyncChoose(folderID, path, dir, on, &error) ? nil : message(error)
    }

    /// Copies files another app shared ("Open in" / the share sheet) into the
    /// inbox, "Received files", which goes to the room's computers and stays
    /// here too; returns the message to show. Runs on the core's queue.
    static func receive(_ urls: [URL]) -> String {
        open()
        guard !state().room.isEmpty else { return L("share_not_in_room") }
        var error: NSError?
        let inbox = FoldersyncInbox(L("inbox_name"), &error)
        guard error == nil, !inbox.isEmpty else { return L("share_failed") }
        let manager = FileManager.default
        let systemInbox = filesRoot.appendingPathComponent("Inbox", isDirectory: true).standardizedFileURL.path + "/"
        var copied = 0
        for url in urls where url.isFileURL {
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            let target = URL(fileURLWithPath: FoldersyncInboxPlace(inbox, url.lastPathComponent))
            // Written beside it under a hidden name, then renamed: the sync never sees half a file.
            let part = URL(fileURLWithPath: inbox).appendingPathComponent(".importing-\(UUID().uuidString).tmp")
            do {
                try manager.copyItem(at: url, to: part)
                try manager.moveItem(at: part, to: target)
                copied += 1
            } catch {
                try? manager.removeItem(at: part)
            }
            // The system's copy for "Open in" (Documents/Inbox) is not kept twice.
            if url.standardizedFileURL.path.hasPrefix(systemInbox) { try? manager.removeItem(at: url) }
        }
        let leftover = filesRoot.appendingPathComponent("Inbox", isDirectory: true)
        if (try? manager.contentsOfDirectory(atPath: leftover.path))?.isEmpty == true { try? manager.removeItem(at: leftover) }
        guard copied > 0 else { return L("share_failed") }
        return L("share_saved", URL(fileURLWithPath: inbox).lastPathComponent, String(copied))
    }

    static func saveCrash(_ text: String) {
        open()
        FoldersyncSaveNativeCrash(text)
    }
}

/// What the sync reports (foldersync.State).
struct PhoneState {
    var started = false
    var running = false
    var runningFor: Int64 = 0
    var error = ""
    var room = ""
    var web = ""
    var device = ""
    var version = ""
    var errorReports = true
    var connected: [String] = []
    var relayQuota = false
    /// Photo pieces sent in this run: whether a run moves on.
    var served: Int64 = 0
    /// Sent on mobile data today, the day's limit (0: none), and whether it is reached.
    var mobileDataUsed: Int64 = 0
    var mobileDataLimit: Int64 = 0
    var mobileDataOver = false
    /// The room folders whose chosen files this phone keeps.
    var kept: [KeptFolder] = []
    /// Files of the kept folders still on their way, either way.
    var keptBusy: Int { kept.reduce(0) { $0 + $1.pending + $1.incoming } }

    init() {}

    init(json: String) {
        guard let data = json.data(using: .utf8),
              let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return }
        started = object["started"] as? Bool ?? false
        running = object["running"] as? Bool ?? false
        runningFor = (object["runningFor"] as? NSNumber)?.int64Value ?? 0
        error = object["error"] as? String ?? ""
        room = object["room"] as? String ?? ""
        web = object["web"] as? String ?? ""
        device = object["device"] as? String ?? ""
        version = object["version"] as? String ?? ""
        errorReports = object["errorReports"] as? Bool ?? true
        connected = object["connected"] as? [String] ?? []
        relayQuota = object["relayQuota"] as? Bool ?? false
        served = (object["served"] as? NSNumber)?.int64Value ?? 0
        if let mobileData = object["mobileData"] as? [String: Any] {
            mobileDataUsed = (mobileData["used"] as? NSNumber)?.int64Value ?? 0
            mobileDataLimit = (mobileData["limit"] as? NSNumber)?.int64Value ?? 0
            mobileDataOver = mobileData["over"] as? Bool ?? false
        }
        kept = (object["files"] as? [[String: Any]] ?? []).map(KeptFolder.init)
    }
}

/// A room folder this phone keeps chosen files of (foldersync.keptFolder).
struct KeptFolder: Identifiable, Hashable {
    var id: String
    var name: String
    var path: String
    var files: Int
    var pending: Int
    var incoming: Int

    init(_ object: [String: Any]) {
        id = object["id"] as? String ?? ""
        name = object["name"] as? String ?? ""
        path = object["path"] as? String ?? ""
        files = object["files"] as? Int ?? 0
        pending = object["pending"] as? Int ?? 0
        incoming = object["incoming"] as? Int ?? 0
    }
}

/// A folder of the room (foldersync.RoomFolders).
struct RoomFolder: Identifiable, Hashable {
    var id: String
    var name: String
    var devices: [String]
    var held: Bool
    var whole: Bool
    var chosen: Int

    static func parse(_ json: String) -> [RoomFolder] {
        guard let data = json.data(using: .utf8),
              let list = (try? JSONSerialization.jsonObject(with: data)) as? [[String: Any]] else { return [] }
        return list.map { object in
            RoomFolder(id: object["id"] as? String ?? "", name: object["name"] as? String ?? "",
                       devices: object["devices"] as? [String] ?? [], held: object["held"] as? Bool ?? false,
                       whole: object["whole"] as? Bool ?? false, chosen: object["chosen"] as? Int ?? 0)
        }
    }
}

/// One level of a room folder as the computers have it (foldersync.Browse).
struct BrowseView {
    var ready = false
    var online = false
    var held = false
    var whole = false
    var items: [BrowseItem] = []

    init() {}

    init(json: String) {
        guard let data = json.data(using: .utf8),
              let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return }
        ready = object["ready"] as? Bool ?? false
        online = object["online"] as? Bool ?? false
        held = object["held"] as? Bool ?? false
        whole = object["whole"] as? Bool ?? false
        items = (object["items"] as? [[String: Any]] ?? []).map { item in
            BrowseItem(name: item["name"] as? String ?? "", path: item["path"] as? String ?? "",
                       dir: item["dir"] as? Bool ?? false, size: (item["size"] as? NSNumber)?.int64Value ?? 0,
                       files: item["files"] as? Int ?? 0, chosen: item["chosen"] as? String ?? "none",
                       here: item["here"] as? Bool ?? false)
        }
    }
}

struct BrowseItem: Identifiable, Hashable {
    var id: String { path }
    var name: String
    var path: String
    var dir: Bool
    var size: Int64
    var files: Int
    var chosen: String
    var here: Bool
}

/// The user's choices.
enum Prefs {
    private static let defaults = UserDefaults.standard

    /// Back up photos and videos (off until turned on).
    static var backup: Bool {
        get { defaults.bool(forKey: "backup") }
        set { defaults.set(newValue, forKey: "backup") }
    }

    /// Which photos: all of them (automatically), or only those the user picks.
    static var picking: Bool {
        get { defaults.bool(forKey: "picking") }
        set { defaults.set(newValue, forKey: "picking") }
    }

    /// Use mobile data too (Wi-Fi only until allowed).
    static var mobileData: Bool {
        get { defaults.bool(forKey: "mobileData") }
        set { defaults.set(newValue, forKey: "mobileData") }
    }
}

/// The network the phone is on, and whether backing up may use it.
final class NetworkWatch {
    static let shared = NetworkWatch()
    private let monitor = NWPathMonitor()
    private let lock = NSLock()
    private var current: NWPath?
    /// Called (on the main thread) when the network changes.
    var changed: (() -> Void)?

    private init() {
        monitor.pathUpdateHandler = { [weak self] path in
            guard let self else { return }
            self.lock.lock()
            self.current = path
            self.lock.unlock()
            DispatchQueue.main.async { self.changed?() }
        }
        monitor.start(queue: DispatchQueue(label: "app.foldersync.network"))
    }

    private var path: NWPath? {
        lock.lock()
        defer { lock.unlock() }
        return current
    }

    /// Waits (a moment at most) for the first look at the network.
    func settle() async {
        for _ in 0..<20 where path == nil {
            try? await Task.sleep(nanoseconds: 100_000_000)
        }
    }

    var connected: Bool { path?.status == .satisfied }

    /// On mobile data (or a phone's hotspot).
    var metered: Bool { path?.isExpensive ?? false }

    /// Backing up may use the network now: Wi-Fi (or a wired one), or
    /// mobile data when allowed, not in Low Data Mode, and today's limit
    /// not reached.
    var allowed: Bool {
        guard let path, path.status == .satisfied else { return false }
        if !path.isExpensive { return true }
        return Prefs.mobileData && !path.isConstrained && !Core.mobileDataOver
    }

    /// On a network, but one not to use now (mobile data not allowed, or today's limit reached).
    var held: Bool { connected && !allowed }
}
