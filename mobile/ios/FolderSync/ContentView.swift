import Photos
import PhotosUI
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
                        FilesSection(state: state)
                        PhoneSection(state: state)
                    }
                } else {
                    ProgressView()
                }
            }
            .navigationTitle("FolderSync")
        }
        .onAppear { model.phaseChanged(.active) }
        .modifier(OpenedLink())
    }
}

/// A room's QR code scanned with the Camera app opens FolderSync with its
/// link: out of a room it joins at once; in another room it asks first.
private struct OpenedLink: ViewModifier {
    @EnvironmentObject var model: AppModel
    @State private var asking: String?
    @State private var problem: String?

    func body(content: Content) -> some View {
        content
            .task(id: model.opened) { await handle() }
            .alert("改加入房間 \(Core.roomOf(asking ?? ""))？", isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } })) {
                Button("改加入") {
                    if let link = asking { Task { await join(link) } }
                    asking = nil
                }
                .accessibilityIdentifier("switch-room")
                Button("留在原房間", role: .cancel) { asking = nil }
            } message: {
                Text("這支 iPhone 目前在房間 \(model.state?.room ?? "")。改加入後，相片會備份到新房間的電腦；原房間的電腦不再收到新相片。")
            }
            .alert("無法加入房間", isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
                Button("好", role: .cancel) { problem = nil }
            } message: {
                Text(problem ?? "")
            }
    }

    private func handle() async {
        guard let link = model.opened else { return }
        model.opened = nil
        let code = Core.roomOf(link)
        if code.isEmpty {
            problem = "這個連結不是 FolderSync 房間的 QR code。"
            return
        }
        let room = await Core.run { Core.state() }.room
        if room == code { return }
        if room.isEmpty {
            await join(link)
        } else {
            asking = link
        }
    }

    private func join(_ link: String) async {
        if let error = await model.join(link) { problem = error }
    }
}

private struct JoinSection: View {
    @EnvironmentObject var model: AppModel
    @State private var code = ""
    @State private var error: String?
    @State private var busy = false
    @State private var scanning = false

    var body: some View {
        Section {
            Text("把 iPhone 的相片和影片自動備份到你的電腦。")
            Button {
                error = nil
                scanning = true
            } label: {
                Label("掃描 QR code", systemImage: "qrcode.viewfinder")
            }
            .accessibilityIdentifier("scan")
            .sheet(isPresented: $scanning) {
                RoomScanner { text in
                    busy = true
                    Task {
                        error = await model.join(text)
                        busy = false
                    }
                }
            }
            TextField("或輸入房間代碼", text: $code)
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
            Text("在電腦的 FolderSync 設定（或網頁版的「手機掃描加入」）會看到房間的 QR code：用 iPhone 的相機掃描就會開啟 FolderSync 並加入，或在這裡掃描、輸入房間代碼。iPhone 把相片和影片傳到電腦（電腦上刪除不會影響 iPhone）；加入後也可以選擇電腦上要同步到 iPhone 的檔案。")
        }
    }
}

private struct RoomSection: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.openURL) private var openURL
    let state: PhoneState
    @State private var confirmLeave = false

    private var devicesText: String {
        _ = model.network
        if !state.connected.isEmpty { return "在線上的電腦：" + state.connected.joined(separator: "、") }
        if NetworkWatch.shared.held { return NetworkWatch.heldText + "（或在下方允許使用行動數據）。" }
        return state.running ? "目前沒有電腦在線上。電腦開著 FolderSync 時才能備份和同步。" : "備份或同步檔案時會連到房間裡的電腦。"
    }

    var body: some View {
        Section("房間 \(state.room)") {
            Text(devicesText)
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
    @State private var picked: [PhotosPickerItem] = []

    var body: some View {
        Section {
            Toggle("備份相片和影片", isOn: Binding(get: { model.backup }, set: { model.setBackup($0) }))
                .accessibilityIdentifier("backup")
            if model.backup {
                Picker("要備份的相片", selection: Binding(get: { model.picking }, set: { model.setPicking($0) })) {
                    Text("全部").tag(false)
                    Text("只傳我選的").tag(true)
                }
                .pickerStyle(.segmented)
                .accessibilityIdentifier("scope")
                switch model.authorization {
                case .notDetermined:
                    Notice(text: "需要允許取用相片才能備份。", action: "允許") { model.requestPhotos() }
                case .limited:
                    if model.picking {
                        Text("FolderSync 只看得到你允許的相片，會把這些傳到電腦。")
                        Button("選擇相片和影片") { model.pickLimited() }
                            .accessibilityIdentifier("pick")
                    } else {
                        Notice(text: "你只允許了部分相片，只會備份這些。要全部備份，請到「設定」>「FolderSync」>「照片」改成「完整取用」。", action: "開啟設定") { openSettings() }
                    }
                    progress
                case .authorized:
                    if model.picking {
                        PhotosPicker(selection: $picked, matching: .any(of: [.images, .videos]), photoLibrary: .shared()) {
                            Text("選擇相片和影片")
                        }
                        .accessibilityIdentifier("pick")
                        .onChange(of: picked) { _, items in
                            let ids = items.compactMap(\.itemIdentifier)
                            if !ids.isEmpty { PhotoBackup.shared.choose(ids) }
                            picked = []
                        }
                    }
                    progress
                default:
                    Notice(text: "需要允許取用相片才能備份：請到「設定」>「FolderSync」>「照片」允許取用。", action: "開啟設定") { openSettings() }
                }
            }
            Toggle("允許使用行動數據（預設只用 Wi-Fi）", isOn: Binding(get: { model.mobileData }, set: { model.setMobileData($0) }))
                .accessibilityIdentifier("mobile-data")
            if model.mobileData {
                MobileDataLimit(state: state)
            }
            if model.backup {
                if Backup.canContinue && PhotoBackup.readable && model.counts.pending > 0 && state.running {
                    Button(continuing ? "離開 App 後會繼續備份" : "離開 App 後繼續備份") {
                        continuing = Backup.continueInBackground()
                    }
                    .disabled(continuing)
                }
            }
        } header: {
            Text("備份")
        } footer: {
            Text("打開 FolderSync 時會立刻備份；在背景時由 iPhone 安排時間（例如夜間充電時）。想更即時，可以在「捷徑」App 的「自動化」加入「備份相片」（例如接上電源或到家時）。備份的是原始相片和影片；電腦上刪除不會影響 iPhone。")
        }
    }

    @ViewBuilder private var progress: some View {
        let counts = model.counts
        if counts.total > 0 {
            Text((model.picking ? "已傳 " : "已備份 ") + "\(counts.done) / \(counts.total) 個").accessibilityIdentifier("progress")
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
