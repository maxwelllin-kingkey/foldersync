import PhotosUI
import QuickLook
import QuickLookThumbnailing
import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// A folder of the first screen, and a folder in it (dir, "" its top).
struct FolderPlace: Hashable {
    var folder: HomeFolder
    var dir: String

    static func == (a: FolderPlace, b: FolderPlace) -> Bool { a.folder.id == b.folder.id && a.dir == b.dir }
    func hash(into hasher: inout Hasher) {
        hasher.combine(folder.id)
        hasher.combine(dir)
    }
}

/// One level of a folder: its files as the computers have them, opened on
/// the phone (Quick Look) without being kept, shared, kept on the phone,
/// deleted; and "+" to add photos or files.
struct FolderView: View {
    let folder: HomeFolder
    let dir: String
    @EnvironmentObject var model: AppModel
    @State private var list: FolderList?
    @State private var preview: URL?
    /// The file tapped, until it is here to open.
    @State private var opening: String?
    @State private var deleting: FolderItem?
    @State private var problem: String?
    @State private var tick = 0

    private var phone: Bool { folder.kind == "phone" }

    var body: some View {
        List {
            if let list {
                if !phone && !list.online {
                    Label(L("folder_offline_note"), systemImage: "moon.zzz")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                if list.known && list.items.isEmpty {
                    Text(L("empty_here")).foregroundStyle(.secondary)
                } else if !list.known {
                    HStack { Spacer(); ProgressView(); Spacer() }
                }
                ForEach(list.items) { item in
                    row(item)
                }
            } else {
                HStack { Spacer(); ProgressView(); Spacer() }
            }
        }
        .navigationTitle(dir.isEmpty ? folder.name : (dir as NSString).lastPathComponent)
        .toolbar {
            if !phone, let list {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        if list.kept == "all" {
                            Button { keep(dir, folder: true, on: false) } label: { Label(L("unkeep_here"), systemImage: "iphone.slash") }
                        } else {
                            Button { keep(dir, folder: true, on: true) } label: { Label(L("keep_folder_here"), systemImage: "iphone") }
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .accessibilityIdentifier("folder-menu")
                }
            }
        }
        .overlay(alignment: .bottomTrailing) { AddButton(folderID: folder.id, dir: dir) }
        .quickLookPreview($preview)
        .confirmationDialog(L("delete_title", deleting?.name ?? ""), isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), titleVisibility: .visible) {
            Button(L("delete"), role: .destructive) { if let item = deleting { delete(item) } }
        } message: {
            Text(L("delete_body"))
        }
        .alert(L("cannot_finish"), isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
            Button(L("ok"), role: .cancel) {}
        } message: { Text(problem ?? "") }
        .task(id: tick) {
            while !Task.isCancelled {
                list = await Core.run { [folder, dir] in Core.list(folder.id, dir) }
                if let path = opening {
                    await open(path)
                }
                try? await Task.sleep(nanoseconds: 1_500_000_000)
            }
        }
        .modifier(ReadableWidth())
    }

    @ViewBuilder private func row(_ item: FolderItem) -> some View {
        Group {
            if item.dir {
                NavigationLink(value: FolderPlace(folder: folder, dir: item.path)) { ItemRow(item: item, phone: phone, opening: false) }
            } else {
                Button {
                    opening = item.path
                    Task { await open(item.path) }
                } label: {
                    ItemRow(item: item, phone: phone, opening: opening == item.path)
                }
                .foregroundStyle(.primary)
            }
        }
        .accessibilityIdentifier("file-\(item.name)")
        .contextMenu { menu(item) }
    }

    @ViewBuilder private func menu(_ item: FolderItem) -> some View {
        if !item.dir && !item.local.isEmpty {
            ShareLink(item: URL(fileURLWithPath: item.local)) { Label(L("share"), systemImage: "square.and.arrow.up") }
        }
        if !phone {
            if item.kept == "all" {
                Button { keep(item.path, folder: item.dir, on: false) } label: { Label(L("unkeep_here"), systemImage: "iphone.slash") }
                    .accessibilityIdentifier("unkeep")
            } else {
                Button { keep(item.path, folder: item.dir, on: true) } label: { Label(L("keep_here"), systemImage: "iphone") }
                    .accessibilityIdentifier("keep")
            }
        }
        if phone || item.kept == "all" {
            Button(role: .destructive) { deleting = item } label: { Label(L("delete"), systemImage: "trash") }
        }
    }

    /// Opens the file when it is here; until then it keeps coming.
    private func open(_ path: String) async {
        let fetched = await Core.run { [folder] in Core.fetch(folder.id, path) }
        guard opening == path else { return }
        if !fetched.local.isEmpty {
            opening = nil
            preview = URL(fileURLWithPath: fetched.local)
        } else if !fetched.error.isEmpty {
            opening = nil
            problem = fetched.error
        }
    }

    private func keep(_ path: String, folder isFolder: Bool, on: Bool) {
        Task {
            problem = await Core.run { [folder] in Core.keep(folder.id, path, dir: isFolder, on: on) }
            tick += 1
        }
    }

    private func delete(_ item: FolderItem) {
        deleting = nil
        Task {
            problem = await Core.run { [folder] in Core.delete(folder.id, item.path) }
            tick += 1
        }
    }
}

/// A file or folder: its picture, its name, and a word on it.
private struct ItemRow: View {
    let item: FolderItem
    let phone: Bool
    let opening: Bool

    var body: some View {
        HStack(spacing: 12) {
            Thumbnail(item: item)
            VStack(alignment: .leading, spacing: 3) {
                Text(item.name).lineLimit(2)
                if item.loading || opening {
                    if item.total > 0 && item.done > 0 {
                        ProgressView(value: Double(item.done), total: Double(item.total))
                    } else {
                        ProgressView().progressViewStyle(.linear)
                    }
                } else {
                    Text(detail).font(.footnote).foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 0)
            if !phone && item.kept == "all" {
                Image(systemName: "iphone")
                    .foregroundStyle(.secondary)
                    .accessibilityLabel(L("keep_here"))
            }
        }
        .padding(.vertical, 2)
    }

    private var detail: String {
        if item.dir { return L("dir_summary", item.files, size(item.size)) }
        if item.uploading { return L("uploading") }
        let date = item.mtime > 0 ? "・" + modified(Date(timeIntervalSince1970: Double(item.mtime) / 1000)) : ""
        return size(item.size) + date
    }
}

/// A picture of the file: the phone's own of a file here, a computer's of a
/// picture there, else an icon of its kind.
private struct Thumbnail: View {
    let item: FolderItem
    @State private var image: UIImage?
    private static let cache = NSCache<NSString, UIImage>()

    var body: some View {
        ZStack {
            if let image {
                Image(uiImage: image).resizable().scaledToFill()
            } else {
                Image(systemName: symbol)
                    .font(.title2)
                    .foregroundStyle(item.dir ? Color.accentColor : .secondary)
            }
        }
        .frame(width: 44, height: 44)
        .clipShape(RoundedRectangle(cornerRadius: 6))
        .task(id: item.local + "|" + item.thumb + "|\(item.mtime)") { image = await load() }
    }

    private func load() async -> UIImage? {
        // Pictures of photos, videos and PDFs; other files (text: a white page) show their kind's symbol.
        if item.dir || !["photo", "film", "doc.richtext"].contains(symbol) { return nil }
        let key = (item.local.isEmpty ? item.thumb : item.local + "|\(item.mtime)") as NSString
        if key.length == 0 { return nil }
        if let cached = Self.cache.object(forKey: key) { return cached }
        var made: UIImage?
        if !item.local.isEmpty {
            let request = QLThumbnailGenerator.Request(fileAt: URL(fileURLWithPath: item.local), size: CGSize(width: 88, height: 88),
                                                       scale: UIScreen.main.scale, representationTypes: .thumbnail)
            made = try? await QLThumbnailGenerator.shared.generateBestRepresentation(for: request).uiImage
        } else {
            made = UIImage(contentsOfFile: item.thumb)
        }
        if let made { Self.cache.setObject(made, forKey: key) }
        return made
    }

    private var symbol: String {
        if item.dir { return "folder.fill" }
        guard let type = UTType(filenameExtension: (item.name as NSString).pathExtension) else { return "doc" }
        if type.conforms(to: .image) { return "photo" }
        if type.conforms(to: .movie) || type.conforms(to: .video) { return "film" }
        if type.conforms(to: .audio) { return "music.note" }
        if type.conforms(to: .pdf) { return "doc.richtext" }
        if type.conforms(to: .archive) { return "doc.zipper" }
        if type.conforms(to: .text) { return "doc.text" }
        return "doc"
    }
}

/// "+": photos or videos, or files, into a folder (folderID nil: the phone's own).
struct AddButton: View {
    let folderID: String?
    let dir: String
    @EnvironmentObject var model: AppModel
    @State private var choosing = false
    @State private var pickingPhotos = false
    @State private var pickingFiles = false
    @State private var items: [PhotosPickerItem] = []

    var body: some View {
        Button { choosing = true } label: {
            Image(systemName: "plus")
                .font(.title2.weight(.semibold))
                .foregroundStyle(.white)
                .frame(width: 60, height: 60)
                .background(Circle().fill(Color.accentColor))
                .shadow(color: .black.opacity(0.2), radius: 6, y: 3)
        }
        .padding(20)
        .accessibilityLabel(L("add"))
        .accessibilityIdentifier("add")
        .confirmationDialog(L("add"), isPresented: $choosing) {
            // On the first screen: every photo, now and to come, goes to the computer.
            if folderID == nil && !model.backup {
                Button(L("sync_all_photos")) { model.syncAllPhotos() }
                    .accessibilityIdentifier("sync-all-photos")
            }
            Button(L("add_photos")) { pickingPhotos = true }
                .accessibilityIdentifier("add-photos")
            Button(L("add_files_choice")) { pickingFiles = true }
                .accessibilityIdentifier("add-files")
        }
        .photosPicker(isPresented: $pickingPhotos, selection: $items, matching: .any(of: [.images, .videos]), preferredItemEncoding: .current)
        .onChange(of: items) { _, picked in
            guard !picked.isEmpty else { return }
            items = []
            model.add(picked, folderID: folderID, dir: dir)
        }
        .fileImporter(isPresented: $pickingFiles, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case let .success(urls) = result { model.add(urls, folderID: folderID, dir: dir) }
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
