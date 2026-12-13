import XCTest

/// The simulator test's phone (e2e.sh): the app joins the stand-in
/// computer's room, photo access is allowed as a person would (iOS's own
/// prompt), the photos are backed up, and a file of the computer's folder
/// chosen comes to the iPhone.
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
        // Every photo backed up: "已備份 N / N 個". (Not "全部都已備份": the
        // stand-in computer leaves once it has them all, and the screen then
        // says it waits for a computer.)
        let progress = app.staticTexts["progress"]
        let deadline = Date().addingTimeInterval(420)
        var last = ""
        while Date() < deadline {
            if progress.exists {
                last = progress.label
                let numbers = last.split(whereSeparator: { !$0.isNumber }).compactMap { Int($0) }
                if numbers.count == 2, numbers[0] > 0, numbers[0] == numbers[1] { break }
            }
            Thread.sleep(forTimeInterval: 1)
        }
        let numbers = last.split(whereSeparator: { !$0.isNumber }).compactMap { Int($0) }
        XCTAssertTrue(numbers.count == 2 && numbers[0] > 0 && numbers[0] == numbers[1], "the photos were not backed up: \(last)")
        let screenshot = XCTAttachment(screenshot: app.screenshot())
        screenshot.lifetime = .keepAlways
        add(screenshot)

        // A file of the computer's folder chosen: it comes to the iPhone (e2e.sh
        // looks for it in the app's Documents), the rest of the folder not.
        let choose = app.buttons["choose-files"]
        for _ in 0..<8 where !choose.exists { app.swipeUp() }
        XCTAssertTrue(choose.waitForExistence(timeout: 10), "no way to choose files")
        choose.tap()
        let folder = app.buttons["room-folder-share"]
        XCTAssertTrue(folder.waitForExistence(timeout: 60), "the computer's folder is not listed")
        folder.tap()
        let check = app.buttons["check-notes.txt"]
        XCTAssertTrue(check.waitForExistence(timeout: 60), "the computer's files are not listed")
        check.tap()
        let here = app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", "已在手機上")).firstMatch
        XCTAssertTrue(here.waitForExistence(timeout: 120), "the chosen file did not come to the iPhone")
        let chosen = XCTAttachment(screenshot: app.screenshot())
        chosen.lifetime = .keepAlways
        add(chosen)
    }
}
