import XCTest

/// The simulator test's phone (e2e.sh): the app joins the stand-in
/// computer's room, photo access is allowed as a person would (iOS's own
/// prompt), and the photos are backed up.
final class BackupUITests: XCTestCase {
    func testBacksUpPhotos() throws {
        let environment = ProcessInfo.processInfo.environment
        guard let origin = environment["FOLDERSYNC_TEST_ORIGIN"], let room = environment["FOLDERSYNC_TEST_ROOM"] else {
            throw XCTSkip("run by e2e.sh, with a stand-in computer")
        }
        let app = XCUIApplication()
        app.launchEnvironment["FOLDERSYNC_TEST_ORIGIN"] = origin
        app.launchEnvironment["FOLDERSYNC_TEST_ROOM"] = room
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
    }
}
