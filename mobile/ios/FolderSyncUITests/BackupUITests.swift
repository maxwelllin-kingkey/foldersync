import XCTest

/// The simulator test's phone (e2e.sh): the app joins the stand-in
/// computer, photo access is allowed as a person would (iOS's own prompt),
/// the photos are sent, a file of the computer's folder opens in the app,
/// and kept, comes to stay on the iPhone.
final class BackupUITests: XCTestCase {
    /// For the App Store's iPad pictures (e2e.sh): the app joins the room and
    /// iOS's photo prompt is answered, nothing else, so the pictures taken
    /// after show the app itself.
    func testAllowsPhotos() throws {
        let environment = ProcessInfo.processInfo.environment
        guard environment["FOLDERSYNC_ALLOW_ONLY"] != nil, let origin = environment["FOLDERSYNC_TEST_ORIGIN"], let room = environment["FOLDERSYNC_TEST_ROOM"] else {
            throw XCTSkip("run by e2e.sh for the iPad pictures")
        }
        let app = XCUIApplication()
        app.launchEnvironment["FOLDERSYNC_TEST_ORIGIN"] = origin
        app.launchEnvironment["FOLDERSYNC_TEST_ROOM"] = room
        app.launch()
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["Allow Full Access", "Allow Access to All Photos", "Allow"] {
            let button = springboard.buttons[label]
            if button.waitForExistence(timeout: label == "Allow Full Access" ? 30 : 3) {
                button.tap()
            }
        }
        Thread.sleep(forTimeInterval: 5)
    }

    func testBacksUpPhotos() throws {
        let environment = ProcessInfo.processInfo.environment
        guard environment["FOLDERSYNC_ALLOW_ONLY"] == nil, let origin = environment["FOLDERSYNC_TEST_ORIGIN"], let room = environment["FOLDERSYNC_TEST_ROOM"] else {
            throw XCTSkip("run by e2e.sh, with a stand-in computer")
        }
        let app = XCUIApplication()
        app.launchEnvironment["FOLDERSYNC_TEST_ORIGIN"] = origin
        app.launchEnvironment["FOLDERSYNC_TEST_ROOM"] = room
        // The labels this test reads are the Traditional Chinese ones.
        app.launchArguments += ["-AppleLanguages", "(zh-Hant)", "-AppleLocale", "zh_TW"]
        app.launch()

        // iOS asks for the photos: all of them.
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        for label in ["Allow Full Access", "Allow Access to All Photos", "Allow"] {
            let button = springboard.buttons[label]
            if button.waitForExistence(timeout: label == "Allow Full Access" ? 30 : 3) {
                button.tap()
            }
        }
        // Every photo sent: the photos row says so ("都已傳到電腦").
        let photos = app.buttons["photos-status"]
        let deadline = Date().addingTimeInterval(420)
        var last = ""
        while Date() < deadline {
            // On a slow Mac iOS asks later than the waits above.
            let late = springboard.buttons["Allow Full Access"]
            if late.exists { late.tap() }
            if photos.exists {
                last = photos.label
                if last.contains("都已傳到電腦") { break }
            }
            Thread.sleep(forTimeInterval: 1)
        }
        XCTAssertTrue(last.contains("都已傳到電腦"), "the photos were not sent: \(last)")
        snap(app, "home")

        // The computer's folder, as a file browser.
        let folder = app.buttons["folder-share"]
        XCTAssertTrue(folder.waitForExistence(timeout: 60), "the computer's folder is not listed")
        folder.tap()
        let file = app.buttons["file-notes.txt"]
        XCTAssertTrue(file.waitForExistence(timeout: 60), "the computer's files are not listed")
        snap(app, "folder")

        // A file opens in the app (Quick Look), without being kept.
        file.tap()
        // Quick Look shows the file's text, with its own close button
        // ("完成" before iOS 26, an X named "關閉" since).
        let text = app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@ OR value CONTAINS %@", "notes from the computer", "notes from the computer")).firstMatch
        let shown = text.waitForExistence(timeout: 90)
        snap(app, "opened")
        XCTAssertTrue(shown, "the file did not open in the app")
        let closers = ["完成", "關閉", "Done", "Close"].map { app.buttons[$0] }
        if let close = closers.first(where: { $0.exists }) {
            close.tap()
        } else {
            app.swipeDown(velocity: .fast)
        }

        // Kept on the phone: it stays there (e2e.sh looks for it in the app's Documents), the rest of the folder not.
        XCTAssertTrue(file.waitForExistence(timeout: 10))
        file.press(forDuration: 1.2)
        let keep = app.buttons["留在手機"]
        XCTAssertTrue(keep.waitForExistence(timeout: 10), "no way to keep the file on the phone")
        keep.tap()
        let kept = NSPredicate(format: "label CONTAINS %@", "留在手機")
        expectation(for: kept, evaluatedWith: file)
        waitForExpectations(timeout: 60)
        snap(app, "kept")
    }

    private func snap(_ app: XCUIApplication, _ name: String) {
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.name = name
        screenshot.lifetime = .keepAlways
        add(screenshot)
    }
}
