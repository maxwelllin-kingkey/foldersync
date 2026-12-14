import Foundation
import Photos

/// The phone's photos and videos, copied out a few at a time for the sync.
/// The sync backs up one folder (`staging`): each original goes there as
/// year/month/its own file name, and is deleted again once a computer has
/// it in full (foldersync.Delivered). The ledger keeps, across runs, which
/// photos are backed up; only originals are (not the edited versions).
final class PhotoBackup: NSObject, PHPhotoLibraryChangeObserver {
    static let shared = PhotoBackup()

    /// At most this much is copied out and waiting for a computer at once.
    static let windowFiles = 24
    static let windowBytes: Int64 = 1 << 30
    /// The space left free on the phone.
    static let keepFree: Int64 = 2 << 30

    /// The ledger and the copying, one at a time.
    private let queue = DispatchQueue(label: "app.foldersync.photos", qos: .utility)
    let staging: URL
    /// Copies being written: hidden (the sync skips hidden folders), and moved into place when complete.
    private let incoming: URL
    private let ledgerFile: URL
    private var ledger = Ledger()
    private var loaded = false
    private var dirty = false
    private var savedAt = Date.distantPast
    /// When the photos were last looked through, and whether they need to be again.
    private var lookedAt = Date.distantPast
    private var libraryChanged = true
    private var more = true
    private var last = Counts()
    private var observing = false

    struct Ledger: Codable {
        /// Photos (assets) with every original on a computer.
        var done: Set<String> = []
        /// The originals of photos not done yet: photo → its originals' keys.
        var parts: [String: [String]] = [:]
        /// Originals a computer has, of photos not done yet.
        var backed: Set<String> = []
        /// Copied out and waiting for a computer: path in staging → original.
        var staged: [String: String] = [:]
        /// Every path ever given in staging, in lower case (never given twice:
        /// each arrives on the computers as a file of its own).
        var used: Set<String> = []
        /// The photos picked to send, before 0.10 (no longer used: "+" copies them).
        var chosen: Set<String> = []

        init() {}

        /// A ledger saved by an earlier version lacks the newer fields: they start empty.
        init(from decoder: Decoder) throws {
            let values = try decoder.container(keyedBy: CodingKeys.self)
            done = try values.decodeIfPresent(Set<String>.self, forKey: .done) ?? []
            parts = try values.decodeIfPresent([String: [String]].self, forKey: .parts) ?? [:]
            backed = try values.decodeIfPresent(Set<String>.self, forKey: .backed) ?? []
            staged = try values.decodeIfPresent([String: String].self, forKey: .staged) ?? [:]
            used = try values.decodeIfPresent(Set<String>.self, forKey: .used) ?? []
            chosen = try values.decodeIfPresent(Set<String>.self, forKey: .chosen) ?? []
        }
    }

    struct Counts: Equatable {
        /// Photos and videos on the phone, those backed up, those copied out and waiting.
        var total = 0
        var done = 0
        var staged = 0
        var pending: Int { max(total - done, 0) }
    }

    /// The kinds of original kept: the photo or video, a Live Photo's video, a RAW+JPEG's other half.
    private static let kinds: [PHAssetResourceType: String] = [
        .photo: "photo", .video: "video", .pairedVideo: "live", .alternatePhoto: "alternate", .audio: "audio",
    ]

    private override init() {
        staging = Core.support.appendingPathComponent("photos", isDirectory: true)
        incoming = staging.appendingPathComponent(".incoming", isDirectory: true)
        ledgerFile = Core.support.appendingPathComponent("photos-ledger.json")
        super.init()
    }

    static var authorization: PHAuthorizationStatus { PHPhotoLibrary.authorizationStatus(for: .readWrite) }

    /// Some photos may be read: all, or those the user allowed (then only they are backed up).
    static var readable: Bool { authorization == .authorized || authorization == .limited }

    /// What the sync is told to back up: the staging folder, as "<phone> Photos" in the phone's language.
    func folderJSON(device: String) -> String {
        let name = L("folder_photos", device.isEmpty ? Core.deviceName : device)
        let folders: [[String: String]] = [["name": name, "path": staging.path, "key": "photos"]]
        guard let data = try? JSONSerialization.data(withJSONObject: folders) else { return "[]" }
        return String(data: data, encoding: .utf8) ?? "[]"
    }

    /// New photos are looked for at once (while the app is in front).
    func observe() {
        guard !observing, Self.readable else { return }
        observing = true
        PHPhotoLibrary.shared().register(self)
    }

    func photoLibraryDidChange(_ changeInstance: PHChange) {
        queue.async { self.libraryChanged = true }
    }

    /// The counts as last known (cheap: for the screen).
    func counts() async -> Counts {
        await withCheckedContinuation { continuation in
            queue.async {
                self.load()
                continuation.resume(returning: self.last)
            }
        }
    }

    /// Takes in what the computers now have, then copies out more photos (up
    /// to the window), until `deadline`. Returns the counts.
    func step(network: Bool, deadline: Date) async -> Counts {
        let delivered = await Core.run { Core.delivered() }
        return await withCheckedContinuation { continuation in
            queue.async { continuation.resume(returning: self.stepNow(delivered: delivered, network: network, deadline: deadline)) }
        }
    }

    func save() {
        queue.async { self.saveNow(force: true) }
    }

    // On `queue`.

    private func load() {
        if loaded { return }
        loaded = true
        if let data = try? Data(contentsOf: ledgerFile), let saved = try? JSONDecoder().decode(Ledger.self, from: data) {
            ledger = saved
        }
        try? FileManager.default.createDirectory(at: incoming, withIntermediateDirectories: true)
        // Copies the ledger does not know (the app was ended before it saved): gone, and copied again.
        try? FileManager.default.removeItem(at: incoming)
        try? FileManager.default.createDirectory(at: incoming, withIntermediateDirectories: true)
        let known = Set(ledger.staged.keys)
        if let walk = FileManager.default.enumerator(at: staging, includingPropertiesForKeys: [.isRegularFileKey],
                                                      options: [.skipsHiddenFiles]) {
            for case let url as URL in walk {
                guard (try? url.resourceValues(forKeys: [.isRegularFileKey]))?.isRegularFile == true else { continue }
                if !known.contains(relative(url.path)) { try? FileManager.default.removeItem(at: url) }
            }
        }
        last.done = ledger.done.count
        last.staged = ledger.staged.count
    }

    private func saveNow(force: Bool) {
        guard dirty, force || Date().timeIntervalSince(savedAt) > 10 else { return }
        if let data = try? JSONEncoder().encode(ledger), (try? data.write(to: ledgerFile, options: .atomic)) != nil {
            dirty = false
            savedAt = Date()
        }
    }

    private func relative(_ full: String) -> String {
        let prefix = staging.path + "/"
        return full.hasPrefix(prefix) ? String(full.dropFirst(prefix.count)) : full
    }

    private func stepNow(delivered: [String], network: Bool, deadline: Date) -> Counts {
        load()
        // What the computers now have in full: its copy here goes, once the
        // ledger says so (a copy gone while the ledger still lists it would
        // be made again, and sent again under a new name, if the app ended
        // before saving).
        var sent: [String] = []
        for full in delivered {
            let rel = relative(full)
            guard let key = ledger.staged.removeValue(forKey: rel) else { continue }
            ledger.backed.insert(key)
            sent.append(full)
            dirty = true
        }
        if !sent.isEmpty {
            saveNow(force: true)
            for full in sent { try? FileManager.default.removeItem(atPath: full) }
        }
        // A copy that went missing is copied again.
        for (rel, _) in ledger.staged where !FileManager.default.fileExists(atPath: staging.appendingPathComponent(rel).path) {
            ledger.staged.removeValue(forKey: rel)
            dirty = true
        }
        // Photos all of whose originals a computer has are done.
        for (id, keys) in ledger.parts where keys.allSatisfy({ ledger.backed.contains($0) }) {
            ledger.done.insert(id)
            ledger.parts.removeValue(forKey: id)
            for key in keys { ledger.backed.remove(key) }
            dirty = true
        }

        guard Self.readable else {
            saveNow(force: false)
            return last
        }
        // Looking through the photos: when they changed, when there is room
        // for more copies, and now and then.
        let room = Self.windowFiles - ledger.staged.count
        let full = libraryChanged || Date().timeIntervalSince(lookedAt) > 60
        if full || (more && room > 0) {
            if full {
                libraryChanged = false
                lookedAt = Date()
            }
            copyMore(room: room, full: full, network: network, deadline: deadline)
        }
        last.done = ledger.done.count
        last.staged = ledger.staged.count
        saveNow(force: false)
        return last
    }

    /// Looks through the photos, newest first, for originals to copy out
    /// (`full`: all of them, forgetting the deleted ones; else only until the
    /// window is full).
    private func copyMore(room: Int, full: Bool, network: Bool, deadline: Date) {
        let options = PHFetchOptions()
        options.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: false)]
        options.includeAssetSourceTypes = [.typeUserLibrary]
        // With some photos allowed, iOS shows only those.
        let assets = PHAsset.fetchAssets(with: options)
        // Photos out of sight are not forgotten (that would send them again
        // later): only with every photo in view is one missing deleted.
        let wholeLibrary = Self.authorization == .authorized
        var present = Set<String>(minimumCapacity: assets.count)
        var wanted: [(PHAsset, PHAssetResource, String)] = []
        let stagedKeys = Set(ledger.staged.values)
        var left = room
        more = false
        assets.enumerateObjects { asset, _, stop in
            let id = asset.localIdentifier
            present.insert(id)
            if self.ledger.done.contains(id) { return }
            guard left > 0 else {
                self.more = true
                if !full { stop.pointee = true }
                return
            }
            var keys: [String] = []
            for resource in PHAssetResource.assetResources(for: asset) {
                guard let kind = Self.kinds[resource.type] else { continue }
                let key = id + "|" + kind + "|" + resource.originalFilename
                keys.append(key)
                if left > 0, !self.ledger.backed.contains(key), !stagedKeys.contains(key) {
                    wanted.append((asset, resource, key))
                    left -= 1
                }
            }
            if keys.isEmpty {
                self.ledger.done.insert(id)
            } else {
                self.ledger.parts[id] = keys
            }
            self.dirty = true
        }
        // Photos deleted from the phone are forgotten.
        if full && wholeLibrary {
            let gone = ledger.done.subtracting(present)
            if !gone.isEmpty {
                ledger.done.subtract(gone)
                dirty = true
            }
            for (id, keys) in ledger.parts where !present.contains(id) {
                for key in keys { ledger.backed.remove(key) }
                ledger.parts.removeValue(forKey: id)
                dirty = true
            }
        }
        last.total = assets.count
        if full { Core.note("photos looked through: \(assets.count), access \(Self.authorization.rawValue), staged \(ledger.staged.count), wanted \(wanted.count)") }

        var stagedBytes = stagingBytes()
        for (asset, resource, key) in wanted {
            guard Date() < deadline else {
                more = true
                break
            }
            let size = (resource.value(forKey: "fileSize") as? NSNumber)?.int64Value ?? 0
            if stagedBytes + size > Self.windowBytes && !ledger.staged.isEmpty || freeSpace() < size + Self.keepFree {
                more = true
                break
            }
            if copy(asset, resource, key: key, network: network) {
                stagedBytes += size
            }
        }
    }

    /// Copies one original into staging; false if it could not be (an
    /// original kept only in iCloud while the network may not be used).
    private func copy(_ asset: PHAsset, _ resource: PHAssetResource, key: String, network: Bool) -> Bool {
        let rel = name(for: asset, resource)
        let temp = incoming.appendingPathComponent(UUID().uuidString)
        let options = PHAssetResourceRequestOptions()
        options.isNetworkAccessAllowed = network
        let finished = DispatchSemaphore(value: 0)
        var failure: Error?
        PHAssetResourceManager.default().writeData(for: resource, toFile: temp, options: options) { error in
            failure = error
            finished.signal()
        }
        if finished.wait(timeout: .now() + 300) == .timedOut || failure != nil {
            Core.note("a photo could not be copied: \(failure.map { String(describing: $0) } ?? "timed out")")
            try? FileManager.default.removeItem(at: temp)
            return false
        }
        // The copy carries the photo's date (on the computers too).
        let date = asset.creationDate ?? Date()
        try? FileManager.default.setAttributes([.modificationDate: date], ofItemAtPath: temp.path)
        let target = staging.appendingPathComponent(rel)
        do {
            try FileManager.default.createDirectory(at: target.deletingLastPathComponent(), withIntermediateDirectories: true)
            try? FileManager.default.removeItem(at: target)
            try FileManager.default.moveItem(at: temp, to: target)
        } catch {
            try? FileManager.default.removeItem(at: temp)
            return false
        }
        ledger.staged[rel] = key
        ledger.used.insert(rel.lowercased())
        dirty = true
        return true
    }

    /// year/month/the original's name, numbered if that name was given before.
    private func name(for asset: PHAsset, _ resource: PHAssetResource) -> String {
        let parts = Calendar.current.dateComponents([.year, .month], from: asset.creationDate ?? Date())
        let folder = String(format: "%04ld/%02ld", parts.year ?? 1970, parts.month ?? 1)
        var file = resource.originalFilename.replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: ":", with: "_")
        while file.hasPrefix(".") { file.removeFirst() }
        if file.isEmpty { file = "photo" }
        let ext = (file as NSString).pathExtension
        let base = (file as NSString).deletingPathExtension
        var rel = folder + "/" + file
        var number = 2
        while ledger.used.contains(rel.lowercased()) || ledger.staged[rel] != nil {
            rel = folder + "/" + base + " (\(number))" + (ext.isEmpty ? "" : "." + ext)
            number += 1
        }
        return rel
    }

    private func stagingBytes() -> Int64 {
        var total: Int64 = 0
        for rel in ledger.staged.keys {
            let attributes = try? FileManager.default.attributesOfItem(atPath: staging.appendingPathComponent(rel).path)
            total += (attributes?[.size] as? NSNumber)?.int64Value ?? 0
        }
        return total
    }

    private func freeSpace() -> Int64 {
        let values = try? staging.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey])
        return values?.volumeAvailableCapacityForImportantUsage ?? 0
    }
}
