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

    static func open() {
        if opened { return }
        var error: NSError?
        let data = support.appendingPathComponent("core", isDirectory: true)
        opened = FoldersyncOpen(data.path, deviceName, version, &error)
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
        error?.localizedDescription ?? "發生錯誤"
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
    }
}

/// The user's choices.
enum Prefs {
    private static let defaults = UserDefaults.standard

    /// Back up photos and videos (off until turned on).
    static var backup: Bool {
        get { defaults.bool(forKey: "backup") }
        set { defaults.set(newValue, forKey: "backup") }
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
}
