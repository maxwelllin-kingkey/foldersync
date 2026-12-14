import AppIntents
import BackgroundTasks
import Foundation
import Photos
import UIKit

/// Backing up: while the app is in front, and in the runs iOS allows in the
/// background: a short one now and then, a long one at night while
/// charging, a Shortcuts automation ("備份相片"), and on iOS 26 the one the
/// user asks to go on after leaving the app.
enum Backup {
    static let refreshTask = "app.foldersync.refresh"
    static let nightTask = "app.foldersync.night"
    static let continuedTask = "app.foldersync.continued"

    /// Backing up is on and can work (every photo may be read, or those the user allowed).
    static var ready: Bool { Prefs.backup && PhotoBackup.readable }

    /// Files kept of the room's folders (a folder of them in the files root).
    static var keepsFiles: Bool {
        let entries = (try? FileManager.default.contentsOfDirectory(at: Core.filesRoot, includingPropertiesForKeys: [.isDirectoryKey])) ?? []
        return entries.contains { (try? $0.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true && !$0.lastPathComponent.hasPrefix(".") && $0.lastPathComponent != "Inbox" }
    }

    /// Something to sync: the photos, or kept files.
    static var anything: Bool { ready || keepsFiles }

    enum Outcome {
        case done, stopped, noComputer, notReady, noNetwork
    }

    /// Holds the sync with the photo folder set, if a room is; false if not.
    private static func acquire() async -> Bool {
        let photos = ready
        return await Core.run {
            let state = Core.state()
            guard !state.room.isEmpty else { return false }
            // The photo folder set as it is now, or none: one left from before
            // (photos no longer backed up, or the app's folder moved in an
            // update) is not synced.
            _ = Core.setPhotoFolders(photos ? PhotoBackup.shared.folderJSON(device: state.device) : "[]")
            Core.acquire()
            return true
        }
    }

    private static func release() async {
        await Core.run { Core.release() }
        PhotoBackup.shared.save()
    }

    /// One background run of at most `seconds`: copies photos out and syncs
    /// until every photo is on a computer and the kept files are in step, no
    /// computer is in reach, nothing moves for two minutes, the time is up,
    /// or `stop` says so.
    static func run(seconds: TimeInterval, force: Bool = false, stop: @escaping () -> Bool = { false },
                    report: ((PhotoBackup.Counts) -> Void)? = nil) async -> Outcome {
        guard force || anything else { return .notReady }
        let photos = ready
        await NetworkWatch.shared.settle()
        guard NetworkWatch.shared.allowed else { return .noNetwork }
        guard await acquire() else { return .notReady }
        let started = Date()
        let deadline = started.addingTimeInterval(seconds)
        var lastDevice = started
        var lastMoved = started
        var moved = (-1, Int64(-1), -1)
        var outcome = Outcome.stopped
        while !stop() {
            let counts = photos ? await PhotoBackup.shared.step(network: NetworkWatch.shared.allowed, deadline: deadline) : PhotoBackup.Counts()
            report?(counts)
            let (state, sending) = await Core.run { (Core.state(), Core.home().folders.contains { $0.pending > 0 }) }
            // Kept files (and those added with "+"): done once the computers have had time to say what changed.
            let keptDone = !sending && (state.kept.isEmpty || (state.keptBusy == 0 && Date().timeIntervalSince(started) > 20))
            if counts.pending == 0 && counts.staged == 0 && keptDone {
                outcome = .done
                break
            }
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            let now = Date()
            if !state.connected.isEmpty { lastDevice = now }
            if counts.done != moved.0 || state.served != moved.1 || state.keptBusy != moved.2 {
                moved = (counts.done, state.served, state.keptBusy)
                lastMoved = now
            }
            if now.timeIntervalSince(lastDevice) > 60 {
                outcome = .noComputer
                break
            }
            if now.timeIntervalSince(lastMoved) > 120 || now >= deadline { break }
            if !NetworkWatch.shared.allowed {
                outcome = .noNetwork
                break
            }
        }
        await release()
        return outcome
    }

    /// While the app is in front: holds the sync whenever backing up can
    /// work, copying photos out as they come, until the task is cancelled.
    static func foreground(report: @escaping (PhotoBackup.Counts) -> Void) async {
        var holding = false
        var photos = false
        var noted = ""
        while !Task.isCancelled {
            // In front, in a room: synced (the photos, the kept files, and the room's folders to choose from).
            let wanted = NetworkWatch.shared.allowed
            let now = "network=\(wanted) ready=\(ready) holding=\(holding) photos=\(photos)"
            if now != noted {
                noted = now
                Core.note("in front: " + now)
            }
            if holding && ready != photos {
                // Backing up turned on or off (or photo access given): the
                // photo folder set again, the sync kept going (stopping and
                // starting it again takes long).
                photos = ready
                let on = photos
                await Core.run {
                    let device = Core.state().device
                    _ = Core.setPhotoFolders(on ? PhotoBackup.shared.folderJSON(device: device) : "[]")
                }
                if photos { PhotoBackup.shared.observe() }
            }
            if wanted && !holding {
                photos = ready
                holding = await acquire()
                if photos { PhotoBackup.shared.observe() }
            } else if !wanted && holding {
                await release()
                holding = false
            }
            if holding && photos {
                report(await PhotoBackup.shared.step(network: true, deadline: Date().addingTimeInterval(20)))
            } else {
                report(await PhotoBackup.shared.counts())
            }
            try? await Task.sleep(nanoseconds: 2_000_000_000)
        }
        if holding { await release() }
    }

    // The background runs.

    /// Registers the background runs (as the app starts).
    static func register() {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: refreshTask, using: nil) { task in
            schedule()
            let work = Task {
                _ = await run(seconds: 25, stop: { Task.isCancelled })
                task.setTaskCompleted(success: true)
            }
            task.expirationHandler = { work.cancel() }
        }
        BGTaskScheduler.shared.register(forTaskWithIdentifier: nightTask, using: nil) { task in
            schedule()
            let work = Task {
                _ = await run(seconds: 3 * 3600, stop: { Task.isCancelled })
                task.setTaskCompleted(success: true)
            }
            task.expirationHandler = { work.cancel() }
        }
        #if compiler(>=6.2)
            if #available(iOS 26.0, *) { registerContinued() }
        #endif
    }

    /// Asks iOS for the background runs (or stops asking, with backing up off).
    static func schedule() {
        guard anything else {
            BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: refreshTask)
            BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: nightTask)
            return
        }
        let refresh = BGAppRefreshTaskRequest(identifier: refreshTask)
        refresh.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
        try? BGTaskScheduler.shared.submit(refresh)
        let night = BGProcessingTaskRequest(identifier: nightTask)
        night.requiresNetworkConnectivity = true
        night.requiresExternalPower = true
        try? BGTaskScheduler.shared.submit(night)
    }

    /// iOS 26 lets a backup the user started go on after they leave the app.
    static var canContinue: Bool {
        #if compiler(>=6.2)
            if #available(iOS 26.0, *) { return true }
        #endif
        return false
    }

    /// Goes on sending after the app is left (iOS 26: shown by the system, which the user can stop).
    @discardableResult
    static func continueInBackground() -> Bool {
        #if compiler(>=6.2)
            if #available(iOS 26.0, *) {
                let request = BGContinuedProcessingTaskRequest(
                    identifier: continuedTask + "." + UUID().uuidString, title: L("intent_title"), subtitle: L("intent_running"))
                request.strategy = .fail
                return (try? BGTaskScheduler.shared.submit(request)) != nil
            }
        #endif
        return false
    }

    #if compiler(>=6.2)
        @available(iOS 26.0, *)
        private static func registerContinued() {
            BGTaskScheduler.shared.register(forTaskWithIdentifier: continuedTask + ".*", using: nil) { task in
                guard let task = task as? BGContinuedProcessingTask else {
                    task.setTaskCompleted(success: false)
                    return
                }
                let work = Task {
                    let outcome = await run(seconds: 3600, force: true, stop: { Task.isCancelled }) { counts in
                        task.progress.totalUnitCount = Int64(max(counts.total, 1))
                        task.progress.completedUnitCount = Int64(counts.done)
                        task.updateTitle(L("intent_title"),
                                         subtitle: counts.pending > 0 ? L("backed_up", counts.done, counts.total) : L("uploading"))
                    }
                    task.setTaskCompleted(success: outcome == .done)
                }
                task.expirationHandler = { work.cancel() }
            }
        }
    #endif
}

/// "備份相片" for Shortcuts: an automation (arriving home, plugging in the
/// charger) backs up the new photos without opening the app.
struct BackUpPhotosIntent: AppIntent {
    static let title: LocalizedStringResource = "intent_title"
    static let description = IntentDescription("intent_description")
    static let openAppWhenRun = false

    func perform() async throws -> some IntentResult & ProvidesDialog {
        Core.queue.async { Core.open() }
        let outcome = await Backup.run(seconds: 25, stop: { Task.isCancelled })
        let text: String
        switch outcome {
        case .done: text = L("intent_done")
        case .stopped: text = L("intent_stopped")
        case .noComputer: text = L("intent_no_computer")
        case .notReady: text = L("intent_not_ready")
        case .noNetwork: text = L("intent_no_network")
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

struct FolderSyncShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(
            intent: BackUpPhotosIntent(),
            phrases: ["Back up photos with \(.applicationName)", "\(.applicationName) back up photos"],
            shortTitle: "intent_title",
            systemImageName: "photo.on.rectangle.angled")
    }
}
