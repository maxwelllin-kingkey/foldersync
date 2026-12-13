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
                Text(L("files_intro"))
            }
            ForEach(state.kept) { folder in
                NavigationLink {
                    LocalFolderView(title: folder.name, url: URL(fileURLWithPath: folder.path))
                } label: {
                    VStack(alignment: .leading) {
                        Label(folder.name, systemImage: "folder")
                        let busy = folder.pending + folder.incoming
                        Text(busy > 0 ? L("files_syncing", folder.files, busy) : L("files_count", folder.files))
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                }
                .accessibilityIdentifier("kept-\(folder.name)")
            }
            NavigationLink(L("choose_files")) { RoomFoldersView(connected: !state.connected.isEmpty) }
                .accessibilityIdentifier("choose-files")
        } header: {
            Text(L("files_section"))
        } footer: {
            Text((state.kept.isEmpty ? "" : L("files_app_note_ios") + "\n\n") + L("inbox_note", L("inbox_name")))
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
                        Text(connected ? L("no_room_folders")
                            : NetworkWatch.shared.held ? L("held_other")
                            : L("no_computer_folders"))
                    }
                    ForEach(folders) { folder in
                        NavigationLink {
                            ChooseView(folderID: folder.id, name: folder.name, dir: "")
                        } label: {
                            VStack(alignment: .leading) {
                                Label(folder.name, systemImage: "folder")
                                Text((folder.whole ? L("folder_whole") : folder.held ? L("folder_chosen", folder.chosen) : L("folder_none"))
                                    + (folder.devices.isEmpty ? L("folder_offline") : L("folder_on", folder.devices.joined(separator: L("list_separator")))))
                                    .font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                        .accessibilityIdentifier("room-folder-\(folder.name)")
                    }
                } else {
                    ProgressView()
                }
            } footer: {
                Text(L("choose_intro"))
            }
        }
        .navigationTitle(L("choose_files"))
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
                    Text(L("browse_offline")).foregroundStyle(.red)
                } else if !view.ready {
                    Label(L("browse_reading"), systemImage: "hourglass")
                }
                if let error { Text(error).foregroundStyle(.red) }
                if dir.isEmpty {
                    Button { choose("", dir: true, on: !view.whole) } label: {
                        Label(L("whole_folder"), systemImage: view.whole ? "checkmark.square.fill" : "square")
                    }
                    .accessibilityIdentifier("whole")
                }
                if view.ready && view.items.isEmpty { Text(L("empty_here")) }
                ForEach(view.items) { item in
                    HStack {
                        Button { choose(item.path, dir: item.dir, on: item.chosen != "all") } label: {
                            Image(systemName: item.chosen == "all" ? "checkmark.square.fill" : item.chosen == "some" ? "minus.square.fill" : "square")
                                .imageScale(.large)
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel(L(item.chosen == "all" ? "not_on_phone" : "keep_on_phone", item.name))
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
            Text(item.dir ? L("dir_summary", item.files, size(item.size))
                : size(item.size) + (item.here ? L("file_here") : item.chosen == "all" ? L("file_downloading") : ""))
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

/// When a file was changed, in the phone's language: today's time, else the date (and the time, this year).
func modified(_ date: Date) -> String {
    let calendar = Calendar.current
    if calendar.isDateInToday(date) {
        return L("today_at", date.formatted(date: .omitted, time: .shortened))
    }
    let thisYear = calendar.isDate(date, equalTo: Date(), toGranularity: .year)
    return date.formatted(date: .abbreviated, time: thisYear ? .shortened : .omitted)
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
            if entries.isEmpty { Text(L("empty_here")) }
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
                    Button(L("delete"), role: .destructive) { deleting = item }
                    Button(L("rename")) { newName = item.lastPathComponent; renaming = item }
                }
            }
        }
        .navigationTitle(title)
        .toolbar {
            Menu {
                Button { importing = true } label: { Label(L("add_files"), systemImage: "doc.badge.plus") }
                Button { newName = ""; making = true } label: { Label(L("new_folder"), systemImage: "folder.badge.plus") }
            } label: { Image(systemName: "plus") }
                .accessibilityIdentifier("add")
        }
        .quickLookPreview($preview)
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case let .success(urls) = result { add(urls) }
        }
        .alert(L("rename"), isPresented: Binding(get: { renaming != nil }, set: { if !$0 { renaming = nil } })) {
            TextField(L("name"), text: $newName)
            Button(L("confirm")) { if let item = renaming { rename(item) } }
            Button(L("cancel"), role: .cancel) {}
        }
        .alert(L("new_folder"), isPresented: $making) {
            TextField(L("name"), text: $newName)
            Button(L("confirm")) { makeFolder() }
            Button(L("cancel"), role: .cancel) {}
        }
        .confirmationDialog(L("delete_title", deleting?.lastPathComponent ?? ""), isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), titleVisibility: .visible) {
            Button(L("delete"), role: .destructive) { if let item = deleting { remove(item) } }
        } message: {
            Text(L("delete_body"))
        }
        .alert(L("cannot_finish"), isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
            Button(L("ok"), role: .cancel) {}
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
            Button { preview = item } label: { Label(L("open"), systemImage: "eye") }
            ShareLink(item: item) { Label(L("share"), systemImage: "square.and.arrow.up") }
        }
        Button { newName = item.lastPathComponent; renaming = item } label: { Label(L("rename"), systemImage: "pencil") }
        Button(role: .destructive) { deleting = item } label: { Label(L("delete"), systemImage: "trash") }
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
        guard valid(name) else { problem = L("name_invalid"); return }
        let target = item.deletingLastPathComponent().appendingPathComponent(name)
        if FileManager.default.fileExists(atPath: target.path) { problem = L("name_taken"); return }
        do { try FileManager.default.moveItem(at: item, to: target) } catch { problem = error.localizedDescription }
        reload()
    }

    private func makeFolder() {
        let name = newName
        guard valid(name) else { problem = L("name_invalid"); return }
        let target = url.appendingPathComponent(name, isDirectory: true)
        if FileManager.default.fileExists(atPath: target.path) { problem = L("name_taken"); return }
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
