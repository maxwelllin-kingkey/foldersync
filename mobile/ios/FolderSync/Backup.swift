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

    /// Backing up is on and can work (every photo may be read).
    static var ready: Bool { Prefs.backup && PhotoBackup.authorization == .authorized }

    enum Outcome {
        case done, stopped, noComputer, notReady, noNetwork
    }

    /// Holds the sync with the photo folder set, if a room is; false if not.
    private static func acquire() async -> Bool {
        await Core.run {
            let state = Core.state()
            guard !state.room.isEmpty else { return false }
            _ = Core.setPhotoFolders(PhotoBackup.shared.folderJSON(device: state.device))
            Core.acquire()
            return true
        }
    }

    private static func release() async {
        await Core.run { Core.release() }
        PhotoBackup.shared.save()
    }

    /// One background run of at most `seconds`: copies photos out and syncs
    /// until every photo is on a computer, no computer is in reach, nothing
    /// moves for two minutes, the time is up, or `stop` says so.
    static func run(seconds: TimeInterval, stop: @escaping () -> Bool = { false },
                    report: ((PhotoBackup.Counts) -> Void)? = nil) async -> Outcome {
        guard ready else { return .notReady }
        await NetworkWatch.shared.settle()
        guard NetworkWatch.shared.allowed else { return .noNetwork }
        guard await acquire() else { return .notReady }
        let started = Date()
        let deadline = started.addingTimeInterval(seconds)
        var lastDevice = started
        var lastMoved = started
        var moved = (-1, Int64(-1))
        var outcome = Outcome.stopped
        while !stop() {
            let counts = await PhotoBackup.shared.step(network: NetworkWatch.shared.allowed, deadline: deadline)
            report?(counts)
            if counts.pending == 0 && counts.staged == 0 {
                outcome = .done
                break
            }
            try? await Task.sleep(nanoseconds: 2_000_000_000)
            let state = await Core.run { Core.state() }
            let now = Date()
            if !state.connected.isEmpty { lastDevice = now }
            if counts.done != moved.0 || state.served != moved.1 {
                moved = (counts.done, state.served)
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
        while !Task.isCancelled {
            let wanted = ready && NetworkWatch.shared.allowed
            if wanted && !holding {
                holding = await acquire()
                PhotoBackup.shared.observe()
            } else if !wanted && holding {
                await release()
                holding = false
            }
            if holding {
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
        guard ready else {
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

    /// Goes on backing up after the app is left (iOS 26, the user's own tap).
    @discardableResult
    static func continueInBackground() -> Bool {
        #if compiler(>=6.2)
            if #available(iOS 26.0, *) {
                let request = BGContinuedProcessingTaskRequest(
                    identifier: continuedTask + "." + UUID().uuidString, title: "備份相片", subtitle: "正在把相片和影片傳到電腦")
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
                    let outcome = await run(seconds: 3600, stop: { Task.isCancelled }) { counts in
                        task.progress.totalUnitCount = Int64(max(counts.total, 1))
                        task.progress.completedUnitCount = Int64(counts.done)
                        task.updateTitle("備份相片", subtitle: "已備份 \(counts.done) / \(counts.total) 個")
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
    static let title: LocalizedStringResource = "備份相片"
    static let description = IntentDescription("把新的相片和影片傳到房間裡的電腦。")
    static let openAppWhenRun = false

    func perform() async throws -> some IntentResult & ProvidesDialog {
        Core.queue.async { Core.open() }
        let outcome = await Backup.run(seconds: 25, stop: { Task.isCancelled })
        let text: String
        switch outcome {
        case .done: text = "相片都已備份。"
        case .stopped: text = "已備份一部分，下次會繼續。"
        case .noComputer: text = "房間裡的電腦都不在線上。"
        case .notReady: text = "請先打開 FolderSync，加入房間並開啟備份。"
        case .noNetwork: text = "現在的網路不能備份（只用 Wi-Fi 時）。"
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

struct FolderSyncShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(
            intent: BackUpPhotosIntent(),
            phrases: ["用 \(.applicationName) 備份相片", "\(.applicationName) 備份相片"],
            shortTitle: "備份相片",
            systemImageName: "photo.on.rectangle.angled")
    }
}
