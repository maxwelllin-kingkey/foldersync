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
        CrashWatch.shared.start()
        Backup.register()
        _ = NetworkWatch.shared
        let environment = ProcessInfo.processInfo.environment
        // The automatic test (an iOS simulator on CI): a website and a room of its own.
        if let origin = environment["FOLDERSYNC_TEST_ORIGIN"], let room = environment["FOLDERSYNC_TEST_ROOM"] {
            Prefs.backup = true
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
    @Published var picking = Prefs.picking
    /// What happened to files another app shared (shown once).
    @Published var received: String?
    /// A room's QR code link the app was opened with, until handled.
    @Published var opened: String?
    private var poll: Task<Void, Never>?
    private var hold: Task<Void, Never>?

    init() {
        NetworkWatch.shared.changed = { [weak self] in self?.network += 1 }
    }

    func phaseChanged(_ phase: ScenePhase) {
        switch phase {
        case .active:
            authorization = PhotoBackup.authorization
            if poll == nil {
                poll = Task { [weak self] in
                    while !Task.isCancelled {
                        let state = await Core.run { Core.state() }
                        self?.state = state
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
        case .background:
            poll?.cancel()
            poll = nil
            // A moment to finish the photo being sent and stop cleanly.
            let finishing = UIApplication.shared.beginBackgroundTask(withName: "stop")
            let stopping = hold
            hold = nil
            stopping?.cancel()
            Task {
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

    func setPicking(_ on: Bool) {
        picking = on
        Prefs.picking = on
        if !on && PhotoBackup.authorization == .notDetermined { requestPhotos() }
        Backup.schedule()
    }

    /// With some photos allowed: the system's picker of which.
    func pickLimited() {
        guard let scene = UIApplication.shared.connectedScenes.first as? UIWindowScene,
              let root = scene.keyWindow?.rootViewController else { return }
        var top = root
        while let shown = top.presentedViewController { top = shown }
        PHPhotoLibrary.shared().presentLimitedLibraryPicker(from: top)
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

    func receive(_ urls: [URL]) {
        Task {
            received = await Core.run { Core.receive(urls) }
            state = await Core.run { Core.state() }
        }
    }

    func join(_ code: String) async -> String? {
        let error = await Core.run { Core.join(code) }
        state = await Core.run { Core.state() }
        return error
    }

    func leave() async {
        _ = await Core.run { Core.leave() }
        state = await Core.run { Core.state() }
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
