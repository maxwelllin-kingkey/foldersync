import Photos
import SwiftUI
import UIKit

struct ContentView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        NavigationStack {
            Form {
                if let state = model.state {
                    if state.room.isEmpty {
                        JoinSection()
                    } else {
                        RoomSection(state: state)
                        BackupSection(state: state)
                        PhoneSection(state: state)
                    }
                } else {
                    ProgressView()
                }
            }
            .navigationTitle("FolderSync")
        }
        .onAppear { model.phaseChanged(.active) }
    }
}

private struct JoinSection: View {
    @EnvironmentObject var model: AppModel
    @State private var code = ""
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        Section {
            Text("把 iPhone 的相片和影片自動備份到你的電腦。")
            TextField("房間代碼", text: $code)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityIdentifier("room-code")
            if let error {
                Text(error).foregroundStyle(.red)
            }
            Button("加入") {
                busy = true
                Task {
                    error = await model.join(code)
                    busy = false
                }
            }
            .disabled(code.trimmingCharacters(in: .whitespaces).isEmpty || busy)
            .accessibilityIdentifier("join")
        } header: {
            Text("加入房間")
        } footer: {
            Text("在電腦的 FolderSync 設定裡找到房間代碼（或網頁版連結），輸入到這裡。iPhone 只把相片和影片傳到電腦，不會下載電腦上的資料夾；要看房間裡的檔案，加入後可以用網頁版。")
        }
    }
}

private struct RoomSection: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.openURL) private var openURL
    let state: PhoneState
    @State private var confirmLeave = false

    var body: some View {
        Section("房間 \(state.room)") {
            Text(state.connected.isEmpty
                ? (state.running ? "目前沒有電腦在線上。電腦開著 FolderSync 時才能備份。" : "備份進行時會連到房間裡的電腦。")
                : "在線上的電腦：" + state.connected.joined(separator: "、"))
                .accessibilityIdentifier("devices")
            if state.relayQuota {
                Text("今天這個網路的中繼額度已用完，只能直接連線。").font(.footnote)
            }
            if let web = URL(string: state.web), !state.web.isEmpty {
                Button("瀏覽房間的檔案") { openURL(web) }
            }
            Button("離開房間", role: .destructive) { confirmLeave = true }
                .confirmationDialog("離開這個房間？相片會留在手機和電腦上。", isPresented: $confirmLeave, titleVisibility: .visible) {
                    Button("離開房間", role: .destructive) { Task { await model.leave() } }
                }
        }
    }
}

private struct BackupSection: View {
    @EnvironmentObject var model: AppModel
    let state: PhoneState
    @State private var continuing = false

    var body: some View {
        Section {
            Toggle("自動備份相片和影片", isOn: Binding(get: { model.backup }, set: { model.setBackup($0) }))
                .accessibilityIdentifier("backup")
            if model.backup {
                switch model.authorization {
                case .notDetermined:
                    Notice(text: "需要允許取用相片才能備份。", action: "允許") { model.requestPhotos() }
                case .limited:
                    Notice(text: "你只允許了部分相片。要全部備份，請到「設定」>「FolderSync」>「照片」改成「完整取用」。", action: "開啟設定") { openSettings() }
                case .authorized:
                    progress
                default:
                    Notice(text: "需要允許取用相片才能備份：請到「設定」>「FolderSync」>「照片」改成「完整取用」。", action: "開啟設定") { openSettings() }
                }
                Toggle("允許使用行動數據（預設只用 Wi-Fi）", isOn: Binding(get: { model.mobileData }, set: { model.setMobileData($0) }))
                    .accessibilityIdentifier("mobile-data")
                if model.mobileData {
                    MobileDataLimit(state: state)
                }
                if Backup.canContinue && model.authorization == .authorized && model.counts.pending > 0 && state.running {
                    Button(continuing ? "離開 App 後會繼續備份" : "離開 App 後繼續備份") {
                        continuing = Backup.continueInBackground()
                    }
                    .disabled(continuing)
                }
            }
        } header: {
            Text("備份")
        } footer: {
            Text("打開 FolderSync 時會立刻備份；在背景時由 iPhone 安排時間（例如夜間充電時）。想更即時，可以在「捷徑」App 的「自動化」加入「備份相片」（例如接上電源或到家時）。備份的是原始相片和影片。")
        }
    }

    @ViewBuilder private var progress: some View {
        let counts = model.counts
        if counts.total > 0 {
            Text("已備份 \(counts.done) / \(counts.total) 個").accessibilityIdentifier("progress")
            ProgressView(value: Double(counts.done), total: Double(counts.total))
        }
        if counts.pending > 0 {
            Text("還有 \(counts.pending) 個等待備份")
        }
        let status = statusText(counts)
        if !status.isEmpty {
            Text(status).foregroundStyle(.tint).accessibilityIdentifier("status")
        }
        if !state.error.isEmpty {
            Text(state.error).foregroundStyle(.red)
        }
    }

    private func statusText(_ counts: PhotoBackup.Counts) -> String {
        _ = model.network
        if !NetworkWatch.shared.connected { return "沒有網路連線" }
        if !NetworkWatch.shared.allowed {
            return state.mobileDataOver && NetworkWatch.shared.metered
                ? "今天的行動數據上限已用完，等待 Wi-Fi" : "等待 Wi-Fi（或在下面允許使用行動數據）"
        }
        if !state.running { return "" }
        if state.connected.isEmpty { return "等待電腦上線" }
        if counts.pending > 0 || counts.staged > 0 { return "正在備份…" }
        return "全部都已備份"
    }

    private func openSettings() {
        if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
    }
}

/// A day's mobile data for backing up.
private struct MobileDataLimit: View {
    let state: PhoneState
    private static let choices: [(Int64, String)] = [
        (100_000_000, "100 MB"), (500_000_000, "500 MB"), (1_000_000_000, "1 GB"), (5_000_000_000, "5 GB"), (0, "不限"),
    ]

    var body: some View {
        HStack {
            Text("今天用了 \(ByteCountFormatter.string(fromByteCount: state.mobileDataUsed, countStyle: .file)) 行動數據，每天最多")
                .font(.footnote)
            Spacer()
            Menu(Self.choices.first { $0.0 == state.mobileDataLimit }?.1
                ?? ByteCountFormatter.string(fromByteCount: state.mobileDataLimit, countStyle: .file)) {
                ForEach(Self.choices, id: \.0) { choice in
                    Button(choice.1) { Core.queue.async { Core.setMobileDataLimit(choice.0) } }
                }
            }
            .accessibilityIdentifier("mobile-data-limit")
        }
    }
}

private struct PhoneSection: View {
    @EnvironmentObject var model: AppModel
    let state: PhoneState
    @State private var name = ""
    @State private var error: String?
    @State private var reports = true

    var body: some View {
        Section("這支手機") {
            HStack {
                TextField("名稱（電腦上看到的）", text: $name)
                if name != state.device && !name.isEmpty {
                    Button("儲存") {
                        Task { error = await model.rename(name) }
                    }
                }
            }
            if let error {
                Text(error).foregroundStyle(.red)
            }
            Toggle("出錯或停止運作時自動回報給我們（不含檔名、房間代碼與手機名稱）", isOn: Binding(get: { reports }, set: {
                reports = $0
                model.setErrorReports($0)
            }))
            Text("版本 \(state.version)").font(.footnote).foregroundStyle(.secondary)
        }
        .onAppear {
            name = state.device
            reports = state.errorReports
        }
        .onChange(of: state.device) { _, device in name = device }
    }
}

private struct Notice: View {
    let text: String
    let action: String
    let perform: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(text).foregroundStyle(.red)
            Button(action, action: perform)
        }
    }
}
