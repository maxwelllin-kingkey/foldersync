import Foldersync
import MetricKit
import Photos
import PhotosUI
import SwiftUI
import UIKit

@main
struct FolderSyncApp: App {
    @Environment(\.scenePhase) private var scenePhase
    @StateObject private var model = AppModel()

    init() {
        Core.deviceName = UIDevice.current.name
        Prefs.migrate()
        CrashWatch.shared.start()
        Backup.register()
        _ = NetworkWatch.shared
        let environment = ProcessInfo.processInfo.environment
        // The automatic test (an iOS simulator on CI): a website and a room of its own.
        if let origin = environment["FOLDERSYNC_TEST_ORIGIN"], let room = environment["FOLDERSYNC_TEST_ROOM"] {
            Prefs.backup = true
            Prefs.askedPhotos = true
            Prefs.mobileData = true
            Core.queue.sync {
                _ = Core.setErrorReports(false)
                _ = Core.setServer(origin)
                _ = Core.join(room)
            }
            if PhotoBackup.authorization == .notDetermined {
                PHPhotoLibrary.requestAuthorization(for: .readWrite) { _ in }
            }
        } else {
            Core.queue.async { Core.open() }
        }
    }

    var body: some Scene {
        WindowGroup {
            ContentView().environmentObject(model)
                // A room's QR code scanned with the Camera app (universal link).
                .onOpenURL { url in
                    // A file shared from another app, or a room's link.
                    if url.isFileURL { model.receive([url]) } else { model.opened = url.absoluteString }
                }
                .onContinueUserActivity(NSUserActivityTypeBrowsingWeb) { activity in
                    if let url = activity.webpageURL { model.opened = url.absoluteString }
                }
        }
        .onChange(of: scenePhase) { _, phase in
            model.phaseChanged(phase)
        }
    }
}

/// The screen's state, and the sync while the app is in front.
@MainActor
final class AppModel: ObservableObject {
    @Published var state: PhoneState?
    @Published var counts = PhotoBackup.Counts()
    @Published var authorization = PhotoBackup.authorization
    @Published var network = 0
    @Published var backup = Prefs.backup
    @Published var mobileData = Prefs.mobileData
    @Published var home = HomeView()
    /// A short message shown for a moment (files added, …).
    @Published var toast: String?
    /// A room's QR code link the app was opened with, until handled.
    @Published var opened: String?
    private var poll: Task<Void, Never>?
    /// Sending went on in the background when the app was last left.
    private var continued = false
    private var lastPhase: ScenePhase?

    /// Files on their way: photos, or files of the folders (kept, or added with "+").
    var busy: Bool { counts.pending > 0 || home.folders.contains { $0.pending > 0 } }
    private var hold: Task<Void, Never>?

    init() {
        NetworkWatch.shared.changed = { [weak self] in self?.network += 1 }
    }

    func phaseChanged(_ phase: ScenePhase) {
        let previous = lastPhase
        lastPhase = phase
        switch phase {
        case .active:
            continued = false
            authorization = PhotoBackup.authorization
            if poll == nil {
                poll = Task { [weak self] in
                    while !Task.isCancelled {
                        let state = await Core.run { Core.state() }
                        self?.state = state
                        if !state.room.isEmpty {
                            self?.home = await Core.run { Core.home() }
                        }
                        self?.authorization = PhotoBackup.authorization
                        try? await Task.sleep(nanoseconds: 1_000_000_000)
                    }
                }
            }
            if hold == nil {
                hold = Task { [weak self] in
                    await Backup.foreground { counts in
                        Task { @MainActor in self?.counts = counts }
                    }
                }
            }
        case .inactive:
            // Being left with files on their way: they go on (iOS 26 shows
            // it, and the user can stop it there).
            if previous == .active && !continued && Backup.canContinue && !(state?.room.isEmpty ?? true) && busy {
                continued = Backup.continueInBackground()
            }
        case .background:
            poll?.cancel()
            poll = nil
            // A moment to finish what is being sent (without the above: up
            // to the half a minute iOS gives), then stop cleanly.
            let finishing = UIApplication.shared.beginBackgroundTask(withName: "stop")
            let stopping = hold
            hold = nil
            let lingering = !continued && busy
            Task { [weak self] in
                if lingering {
                    for _ in 0..<12 {
                        try? await Task.sleep(nanoseconds: 2_000_000_000)
                        let sending = await Core.run { Core.home().folders.contains { $0.pending > 0 } }
                        if !sending && (self?.counts.pending ?? 0) == 0 { break }
                    }
                }
                stopping?.cancel()
                await stopping?.value
                UIApplication.shared.endBackgroundTask(finishing)
            }
            Backup.schedule()
        default:
            break
        }
    }

    func setBackup(_ on: Bool) {
        backup = on
        Prefs.backup = on
        if on && PhotoBackup.authorization == .notDetermined {
            Task {
                _ = await PHPhotoLibrary.requestAuthorization(for: .readWrite)
                authorization = PhotoBackup.authorization
                Backup.schedule()
            }
        }
        Backup.schedule()
    }

    /// "+" > sync all photos: every photo goes to the computer, new ones too.
    func syncAllPhotos() {
        Prefs.askedPhotos = true
        setBackup(true)
        toast = L("photos_syncing")
    }

    func setMobileData(_ on: Bool) {
        mobileData = on
        Prefs.mobileData = on
        network += 1
    }

    func requestPhotos() {
        Task {
            _ = await PHPhotoLibrary.requestAuthorization(for: .readWrite)
            authorization = PhotoBackup.authorization
            Backup.schedule()
        }
    }

    /// Files another app shared: into the phone's own folder.
    func receive(_ urls: [URL]) {
        add(urls, folderID: nil, dir: "")
    }

    /// Copies files into a folder (dir in it), or the phone's own (folderID nil).
    func add(_ urls: [URL], folderID: String?, dir: String, then cleanup: (() -> Void)? = nil) {
        Task {
            toast = await Core.run {
                folderID.map { Core.add(urls, folderID: $0, dir: dir) } ?? Core.receive(urls)
            }
            cleanup?()
            home = await Core.run { Core.home() }
        }
    }

    /// Photos and videos picked (as they are: never converted) into a folder.
    func add(_ items: [PhotosPickerItem], folderID: String?, dir: String) {
        Task {
            var urls: [URL] = []
            for item in items {
                if let picked = try? await item.loadTransferable(type: PickedFile.self) {
                    urls.append(picked.url)
                }
            }
            guard !urls.isEmpty else {
                toast = L("share_failed")
                return
            }
            add(urls, folderID: folderID, dir: dir) {
                for url in urls { try? FileManager.default.removeItem(at: url.deletingLastPathComponent()) }
            }
        }
    }

    func join(_ code: String) async -> String? {
        let error = await Core.run { Core.join(code) }
        state = await Core.run { Core.state() }
        if error == nil { home = await Core.run { Core.home() } }
        return error
    }

    func leave() async {
        _ = await Core.run { Core.leave() }
        state = await Core.run { Core.state() }
        home = HomeView()
    }

    func rename(_ name: String) async -> String? {
        let error = await Core.run { Core.setDeviceName(name) }
        state = await Core.run { Core.state() }
        return error
    }

    func setErrorReports(_ on: Bool) {
        Core.queue.async { _ = Core.setErrorReports(on) }
    }
}

/// A photo or video picked, copied out of the picker as it is.
struct PickedFile: Transferable {
    let url: URL

    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .movie) { try copy($0.file) }
        FileRepresentation(importedContentType: .image) { try copy($0.file) }
        FileRepresentation(importedContentType: .item) { try copy($0.file) }
    }

    private static func copy(_ file: URL) throws -> PickedFile {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("picked-" + UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let copy = folder.appendingPathComponent(file.lastPathComponent)
        try FileManager.default.copyItem(at: file, to: copy)
        return PickedFile(url: copy)
    }
}

/// Crashes of the app's own code, kept and sent with the next start (as
/// the sync's own are), unless error reports are turned off: iOS hands the
/// app its crash reports (MetricKit) when it starts again.
final class CrashWatch: NSObject, MXMetricManagerSubscriber {
    static let shared = CrashWatch()

    func start() {
        MXMetricManager.shared.add(self)
        NSSetUncaughtExceptionHandler { exception in
            let text = "\(exception.name.rawValue): \(exception.reason ?? "")\n" + exception.callStackSymbols.joined(separator: "\n")
            FoldersyncSaveNativeCrash(text)
        }
    }

    func didReceive(_ payloads: [MXDiagnosticPayload]) {
        for payload in payloads {
            for crash in payload.crashDiagnostics ?? [] {
                let head = "iOS crash: exception \(crash.exceptionType?.stringValue ?? "-") signal \(crash.signal?.stringValue ?? "-")"
                let body = String(data: crash.jsonRepresentation(), encoding: .utf8) ?? ""
                Core.queue.async { Core.saveCrash(head + "\n" + body) }
            }
        }
    }
}
