import QuickLook
import SwiftUI
import UniformTypeIdentifiers

/// The main screen's section: the room folders whose files this phone keeps
/// (each opens in the file manager), and choosing more.
struct FilesSection: View {
    let state: PhoneState

    var body: some View {
        Section {
            if state.kept.isEmpty {
                Text("選擇電腦資料夾裡的檔案或資料夾放在 iPhone 上，兩邊的修改都會同步。")
            }
            ForEach(state.kept) { folder in
                NavigationLink {
                    LocalFolderView(title: folder.name, url: URL(fileURLWithPath: folder.path))
                } label: {
                    VStack(alignment: .leading) {
                        Label(folder.name, systemImage: "folder")
                        let busy = folder.pending + folder.incoming
                        Text("\(folder.files) 個檔案" + (busy > 0 ? "・同步中 \(busy) 個" : ""))
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                }
                .accessibilityIdentifier("kept-\(folder.name)")
            }
            NavigationLink("選擇要同步的檔案") { RoomFoldersView(connected: !state.connected.isEmpty) }
                .accessibilityIdentifier("choose-files")
        } header: {
            Text("和電腦同步的檔案")
        } footer: {
            if !state.kept.isEmpty {
                Text("也可以在「檔案」App 的「我的 iPhone」>「FolderSync」開啟、編輯這些檔案。")
            }
        }
    }
}

/// The room's folders: which to choose files of.
struct RoomFoldersView: View {
    let connected: Bool
    @State private var folders: [RoomFolder]?

    var body: some View {
        List {
            Section {
                if let folders {
                    if folders.isEmpty {
                        Text(connected ? "房間裡的電腦還沒有同步任何資料夾。"
                            : NetworkWatch.shared.held ? NetworkWatch.heldText + "（或在首頁允許使用行動數據）。"
                            : "目前沒有電腦在線上。電腦開著 FolderSync 時才看得到它的資料夾。")
                    }
                    ForEach(folders) { folder in
                        NavigationLink {
                            ChooseView(folderID: folder.id, name: folder.name, dir: "")
                        } label: {
                            VStack(alignment: .leading) {
                                Label(folder.name, systemImage: "folder")
                                Text((folder.whole ? "整個資料夾都在 iPhone 上" : folder.held ? "已選 \(folder.chosen) 項" : "未選擇")
                                    + (folder.devices.isEmpty ? "・電腦不在線上" : "・在 " + folder.devices.joined(separator: "、")))
                                    .font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                        .accessibilityIdentifier("room-folder-\(folder.name)")
                    }
                } else {
                    ProgressView()
                }
            } footer: {
                Text("點資料夾查看裡面的檔案，勾選的檔案和資料夾會下載到 iPhone，之後兩邊的修改、新增和刪除都會同步。")
            }
        }
        .navigationTitle("選擇要同步的檔案")
        .task {
            while !Task.isCancelled {
                folders = await Core.run { Core.roomFolders() }
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
        }
    }
}

/// One level of a room folder, each file and folder with a box to choose it.
struct ChooseView: View {
    let folderID: String
    let name: String
    let dir: String
    @State private var view: BrowseView?
    @State private var error: String?
    @State private var tick = 0

    var body: some View {
        List {
            if let view {
                if !view.online {
                    Text("沒有存放這個資料夾的電腦在線上。").foregroundStyle(.red)
                } else if !view.ready {
                    Label("正在讀取電腦上的檔案清單…", systemImage: "hourglass")
                }
                if let error { Text(error).foregroundStyle(.red) }
                if dir.isEmpty {
                    Button { choose("", dir: true, on: !view.whole) } label: {
                        Label("整個資料夾", systemImage: view.whole ? "checkmark.square.fill" : "square")
                    }
                    .accessibilityIdentifier("whole")
                }
                if view.ready && view.items.isEmpty { Text("這裡沒有檔案。") }
                ForEach(view.items) { item in
                    HStack {
                        Button { choose(item.path, dir: item.dir, on: item.chosen != "all") } label: {
                            Image(systemName: item.chosen == "all" ? "checkmark.square.fill" : item.chosen == "some" ? "minus.square.fill" : "square")
                                .imageScale(.large)
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel((item.chosen == "all" ? "不放在 iPhone 上：" : "放在 iPhone 上：") + item.name)
                        .accessibilityIdentifier("check-\(item.name)")
                        if item.dir {
                            NavigationLink {
                                ChooseView(folderID: folderID, name: name, dir: item.path)
                            } label: { row(item) }
                        } else {
                            row(item)
                        }
                    }
                    // No identifier on the row: one there would replace the
                    // box's own ("check-…") for UI tests and VoiceOver.
                }
            } else {
                ProgressView()
            }
        }
        .navigationTitle(dir.isEmpty ? name : (dir as NSString).lastPathComponent)
        .task(id: tick) {
            while !Task.isCancelled {
                view = await Core.run { Core.browse(folderID, dir) }
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
        }
    }

    private func row(_ item: BrowseItem) -> some View {
        VStack(alignment: .leading) {
            Label(item.name, systemImage: item.dir ? "folder" : "doc")
            Text(item.dir ? "\(item.files) 個檔案・\(size(item.size))"
                : size(item.size) + (item.here ? "・已在 iPhone 上" : item.chosen == "all" ? "・下載中" : ""))
                .font(.footnote).foregroundStyle(.secondary)
        }
    }

    private func choose(_ path: String, dir: Bool, on: Bool) {
        Task {
            error = await Core.run { Core.choose(folderID, path, dir: dir, on: on) }
            tick += 1
        }
    }
}

func size(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file) }

/// When a file was changed, in Chinese whatever the phone's language: 今天 14:05, 12月3日 14:05, 2025年12月3日.
func modified(_ date: Date) -> String {
    let formatter = DateFormatter()
    formatter.locale = Locale(identifier: "zh_Hant_TW")
    let calendar = Calendar.current
    if calendar.isDateInToday(date) {
        formatter.dateFormat = "'今天' HH:mm"
    } else if calendar.component(.year, from: date) == calendar.component(.year, from: Date()) {
        formatter.dateFormat = "M月d日 HH:mm"
    } else {
        formatter.dateFormat = "yyyy年M月d日"
    }
    return formatter.string(from: date)
}

/// The phone's copy of a kept folder, as a file manager: open (Quick Look),
/// share, rename, delete, make a folder, add files. Each change is synced to
/// the computers.
struct LocalFolderView: View {
    let title: String
    let url: URL
    @State private var entries: [URL] = []
    @State private var preview: URL?
    @State private var renaming: URL?
    @State private var newName = ""
    @State private var deleting: URL?
    @State private var making = false
    @State private var importing = false
    @State private var problem: String?

    var body: some View {
        List {
            if entries.isEmpty { Text("這裡沒有檔案。") }
            ForEach(entries, id: \.self) { item in
                let isDir = item.hasDirectoryPath || (try? item.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true
                Group {
                    if isDir {
                        NavigationLink {
                            LocalFolderView(title: item.lastPathComponent, url: item)
                        } label: { row(item, dir: true) }
                    } else {
                        Button { preview = item } label: { row(item, dir: false) }
                            .foregroundStyle(.primary)
                    }
                }
                .accessibilityIdentifier("file-\(item.lastPathComponent)")
                .contextMenu { menu(item, dir: isDir) }
                .swipeActions {
                    Button("刪除", role: .destructive) { deleting = item }
                    Button("重新命名") { newName = item.lastPathComponent; renaming = item }
                }
            }
        }
        .navigationTitle(title)
        .toolbar {
            Menu {
                Button { importing = true } label: { Label("加入檔案", systemImage: "doc.badge.plus") }
                Button { newName = ""; making = true } label: { Label("新增資料夾", systemImage: "folder.badge.plus") }
            } label: { Image(systemName: "plus") }
                .accessibilityIdentifier("add")
        }
        .quickLookPreview($preview)
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case let .success(urls) = result { add(urls) }
        }
        .alert("重新命名", isPresented: Binding(get: { renaming != nil }, set: { if !$0 { renaming = nil } })) {
            TextField("名稱", text: $newName)
            Button("確定") { if let item = renaming { rename(item) } }
            Button("取消", role: .cancel) {}
        }
        .alert("新增資料夾", isPresented: $making) {
            TextField("名稱", text: $newName)
            Button("確定") { makeFolder() }
            Button("取消", role: .cancel) {}
        }
        .confirmationDialog("刪除「\(deleting?.lastPathComponent ?? "")」？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), titleVisibility: .visible) {
            Button("刪除", role: .destructive) { if let item = deleting { remove(item) } }
        } message: {
            Text("電腦上的這個項目也會一起刪除（電腦上的 FolderSync 會先移到它的垃圾桶資料夾）。")
        }
        .alert("無法完成", isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
            Button("好", role: .cancel) {}
        } message: { Text(problem ?? "") }
        .task {
            while !Task.isCancelled {
                reload()
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
        }
    }

    @ViewBuilder private func menu(_ item: URL, dir: Bool) -> some View {
        if !dir {
            Button { preview = item } label: { Label("開啟", systemImage: "eye") }
            ShareLink(item: item) { Label("分享", systemImage: "square.and.arrow.up") }
        }
        Button { newName = item.lastPathComponent; renaming = item } label: { Label("重新命名", systemImage: "pencil") }
        Button(role: .destructive) { deleting = item } label: { Label("刪除", systemImage: "trash") }
    }

    private func row(_ item: URL, dir: Bool) -> some View {
        let values = try? item.resourceValues(forKeys: [.fileSizeKey, .contentModificationDateKey])
        return VStack(alignment: .leading) {
            Label(item.lastPathComponent, systemImage: dir ? "folder" : "doc")
            Text((dir ? "" : size(Int64(values?.fileSize ?? 0)) + "・")
                + (values?.contentModificationDate.map(modified) ?? ""))
                .font(.footnote).foregroundStyle(.secondary)
        }
    }

    private func reload() {
        let list = (try? FileManager.default.contentsOfDirectory(at: url, includingPropertiesForKeys: [.isDirectoryKey],
                                                                  options: [.skipsHiddenFiles])) ?? []
        entries = list.sorted { a, b in
            let aDir = (try? a.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true
            let bDir = (try? b.resourceValues(forKeys: [.isDirectoryKey]))?.isDirectory == true
            if aDir != bDir { return aDir }
            return a.lastPathComponent.localizedStandardCompare(b.lastPathComponent) == .orderedAscending
        }
    }

    /// A name another device could write too.
    private func valid(_ name: String) -> Bool {
        !name.isEmpty && name.trimmingCharacters(in: .whitespaces) == name && !name.hasPrefix(".")
            && name.rangeOfCharacter(from: CharacterSet(charactersIn: "/\\:*?\"<>|")) == nil
    }

    private func rename(_ item: URL) {
        let name = newName
        renaming = nil
        guard valid(name) else { problem = "名稱不能是空的，也不能有 / \\ : * ? \" < > | 或以 . 開頭。"; return }
        let target = item.deletingLastPathComponent().appendingPathComponent(name)
        if FileManager.default.fileExists(atPath: target.path) { problem = "已經有這個名稱。"; return }
        do { try FileManager.default.moveItem(at: item, to: target) } catch { problem = error.localizedDescription }
        reload()
    }

    private func makeFolder() {
        let name = newName
        guard valid(name) else { problem = "名稱不能是空的，也不能有 / \\ : * ? \" < > | 或以 . 開頭。"; return }
        let target = url.appendingPathComponent(name, isDirectory: true)
        if FileManager.default.fileExists(atPath: target.path) { problem = "已經有這個名稱。"; return }
        do { try FileManager.default.createDirectory(at: target, withIntermediateDirectories: false) } catch { problem = error.localizedDescription }
        reload()
    }

    private func remove(_ item: URL) {
        deleting = nil
        do { try FileManager.default.removeItem(at: item) } catch { problem = error.localizedDescription }
        reload()
    }

    /// Copies picked documents in (written under a hidden name, then renamed:
    /// the sync never sees half a file).
    private func add(_ urls: [URL]) {
        for source in urls {
            let scoped = source.startAccessingSecurityScopedResource()
            defer { if scoped { source.stopAccessingSecurityScopedResource() } }
            var name = source.lastPathComponent
            while name.hasPrefix(".") { name.removeFirst() }
            if name.isEmpty { name = "file" }
            let ext = (name as NSString).pathExtension
            let base = (name as NSString).deletingPathExtension
            var target = url.appendingPathComponent(name)
            var n = 2
            while FileManager.default.fileExists(atPath: target.path) {
                target = url.appendingPathComponent(base + " (\(n))" + (ext.isEmpty ? "" : "." + ext))
                n += 1
            }
            let part = url.appendingPathComponent(".importing-\(UUID().uuidString).tmp")
            do {
                try FileManager.default.copyItem(at: source, to: part)
                try FileManager.default.moveItem(at: part, to: target)
            } catch {
                try? FileManager.default.removeItem(at: part)
                problem = error.localizedDescription
            }
        }
        reload()
    }
}
