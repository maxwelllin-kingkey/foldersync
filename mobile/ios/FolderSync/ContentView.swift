import Photos
import PhotosUI
import SwiftUI
import UIKit

/// The app: connecting to a computer, then its folders as a file browser.
struct ContentView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Group {
            if let state = model.state {
                if state.room.isEmpty {
                    JoinView()
                } else {
                    HomeScreen()
                }
            } else {
                ProgressView()
            }
        }
        .onAppear { model.phaseChanged(.active) }
        .modifier(OpenedLink())
        .overlay(alignment: .bottom) { Toast() }
    }
}

/// Keeps a list at a readable width on wide screens (the rest is margin).
struct ReadableWidth: ViewModifier {
    func body(content: Content) -> some View {
        GeometryReader { proxy in
            content.contentMargins(.horizontal, max(0, (proxy.size.width - 700) / 2), for: .scrollContent)
        }
    }
}

/// A short message at the bottom of the screen, for a moment.
private struct Toast: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        if let text = model.toast {
            Text(text)
                .font(.subheadline)
                .padding(.horizontal, 16).padding(.vertical, 10)
                .background(.regularMaterial, in: Capsule())
                .padding(.bottom, 96)
                .accessibilityIdentifier("toast")
                .task(id: text) {
                    try? await Task.sleep(nanoseconds: 3_000_000_000)
                    if model.toast == text { model.toast = nil }
                }
        }
    }
}

/// A computer's QR code scanned with the Camera app opens FolderSync with its
/// link: not connected, it connects at once; connected to another, it asks first.
private struct OpenedLink: ViewModifier {
    @EnvironmentObject var model: AppModel
    @State private var asking: String?
    @State private var problem: String?

    func body(content: Content) -> some View {
        content
            .task(id: model.opened) { await handle() }
            .alert(L("switch_room_title", Core.roomOf(asking ?? "")), isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } })) {
                Button(L("switch_room")) {
                    if let link = asking { Task { await join(link) } }
                    asking = nil
                }
                .accessibilityIdentifier("switch-room")
                Button(L("stay_in_room"), role: .cancel) { asking = nil }
            } message: {
                Text(L("switch_room_body", model.state?.room ?? ""))
            }
            .alert(L("join_failed"), isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
                Button(L("ok"), role: .cancel) { problem = nil }
            } message: {
                Text(problem ?? "")
            }
    }

    private func handle() async {
        guard let link = model.opened else { return }
        model.opened = nil
        let code = Core.roomOf(link)
        if code.isEmpty {
            problem = L("link_not_room")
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

/// Not connected yet: scan the computer's QR code (or type its code).
private struct JoinView: View {
    @EnvironmentObject var model: AppModel
    @State private var code = ""
    @State private var error: String?
    @State private var busy = false
    @State private var scanning = false
    @State private var typing = false

    var body: some View {
        ScrollView {
            VStack(spacing: 20) {
                Image(systemName: "laptopcomputer.and.iphone")
                    .font(.system(size: 64))
                    .foregroundStyle(.tint)
                    .padding(.top, 60)
                Text(L("connect_title"))
                    .font(.title2.bold())
                    .multilineTextAlignment(.center)
                Text(L("connect_hint"))
                    .multilineTextAlignment(.center)
                    .foregroundStyle(.secondary)
                Button {
                    error = nil
                    scanning = true
                } label: {
                    Label(L("scan_qr"), systemImage: "qrcode.viewfinder")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .accessibilityIdentifier("scan")
                if typing {
                    TextField(L("connect_code"), text: $code)
                        .textFieldStyle(.roundedBorder)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .accessibilityIdentifier("room-code")
                    Button(L("connect")) { connect(code) }
                        .disabled(code.trimmingCharacters(in: .whitespaces).isEmpty || busy)
                        .accessibilityIdentifier("join")
                } else {
                    Button(L("enter_code")) { typing = true }
                        .accessibilityIdentifier("enter-code")
                }
                if let error {
                    Text(error).foregroundStyle(.red).multilineTextAlignment(.center)
                }
            }
            .padding(24)
            .frame(maxWidth: 460)
            .frame(maxWidth: .infinity)
        }
        .sheet(isPresented: $scanning) {
            RoomScanner { text in connect(text) }
        }
    }

    private func connect(_ text: String) {
        busy = true
        Task {
            error = await model.join(text)
            busy = false
        }
    }
}

/// The first screen: the computer's folders, and what the phone sent.
private struct HomeScreen: View {
    @EnvironmentObject var model: AppModel
    @State private var settings = false
    @State private var askPhotos = false

    var body: some View {
        NavigationStack {
            List {
                let home = model.home
                if home.folders.isEmpty {
                    Text(L("home_empty"))
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("home-empty")
                }
                ForEach(home.folders) { folder in
                    NavigationLink(value: FolderPlace(folder: folder, dir: "")) {
                        FolderRow(folder: folder)
                    }
                    .accessibilityIdentifier("folder-\(folder.name)")
                }
                if model.backup {
                    Button { settings = true } label: { PhotosRow() }
                        .foregroundStyle(.primary)
                        .accessibilityIdentifier("photos-status")
                }
            }
            .navigationDestination(for: FolderPlace.self) { place in
                FolderView(folder: place.folder, dir: place.dir)
            }
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) { Heading() }
                ToolbarItem(placement: .topBarTrailing) {
                    Button { settings = true } label: { Image(systemName: "gearshape") }
                        .accessibilityLabel(L("settings"))
                        .accessibilityIdentifier("settings")
                }
            }
            .overlay(alignment: .bottomTrailing) { AddButton(folderID: nil, dir: "") }
            .modifier(ReadableWidth())
        }
        .sheet(isPresented: $settings) { SettingsView() }
        .sheet(isPresented: $askPhotos) {
            AskPhotos().presentationDetents([.medium])
        }
        .onAppear {
            if !Prefs.askedPhotos { askPhotos = true }
        }
    }
}

/// The computer's name, and whether it is on.
private struct Heading: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        _ = model.network
        let computers = model.home.computers
        let online = !computers.isEmpty
        let status = online ? L("status_online")
            : !NetworkWatch.shared.connected ? L("status_offline")
            : NetworkWatch.shared.held ? L("status_wifi")
            : L("status_computer_off")
        return VStack(spacing: 1) {
            Text(online ? computers.joined(separator: L("list_separator")) : L("my_computer"))
                .font(.headline)
                .lineLimit(1)
            HStack(spacing: 5) {
                Circle().fill(online ? Color.green : Color.gray).frame(width: 7, height: 7)
                Text(status).font(.caption).foregroundStyle(.secondary)
            }
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier("devices")
        }
    }
}

private struct FolderRow: View {
    let folder: HomeFolder

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: folder.kind == "phone" ? "iphone" : "folder.fill")
                .font(.title2)
                .foregroundStyle(folder.online || folder.kind == "phone" ? Color.accentColor : .secondary)
                .frame(width: 36)
            VStack(alignment: .leading, spacing: 2) {
                Text(folder.name)
                if folder.pending > 0 {
                    Text(L("folder_waiting", folder.pending)).font(.footnote).foregroundStyle(.secondary)
                }
            }
        }
        .padding(.vertical, 4)
    }
}

/// The phone's photos going to the computer by themselves.
private struct PhotosRow: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        let counts = model.counts
        let readable = PhotoBackup.readable || model.authorization == .notDetermined
        HStack(spacing: 12) {
            Image(systemName: "photo.on.rectangle")
                .font(.title2)
                .foregroundStyle(.tint)
                .frame(width: 36)
            VStack(alignment: .leading, spacing: 2) {
                Text(L("photos_row"))
                Text(!readable ? L("photos_allow")
                    : counts.pending > 0 ? L("photos_waiting", counts.pending)
                    : counts.total > 0 ? L("photos_all_sent") : "")
                    .font(.footnote)
                    .foregroundStyle(readable ? Color.secondary : Color.red)
            }
        }
        .padding(.vertical, 4)
    }
}

/// Asked once: whether new photos go to the computer by themselves.
private struct AskPhotos: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(spacing: 18) {
            Image(systemName: "photo.on.rectangle.angled")
                .font(.system(size: 48))
                .foregroundStyle(.tint)
            Text(L("ask_photos_title"))
                .font(.title3.bold())
                .multilineTextAlignment(.center)
            Text(L("ask_photos_body"))
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
            Button {
                Prefs.askedPhotos = true
                model.setBackup(true)
                _ = Backup.continueInBackground()
                dismiss()
            } label: {
                Text(L("ask_yes")).frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            .accessibilityIdentifier("photos-yes")
            Button(L("ask_no")) {
                Prefs.askedPhotos = true
                dismiss()
            }
            .accessibilityIdentifier("photos-no")
        }
        .padding(28)
        .interactiveDismissDisabled()
    }
}

/// Everything else, out of the way.
private struct SettingsView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var error: String?
    @State private var confirmLeave = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Toggle(L("auto_photos"), isOn: Binding(get: { model.backup }, set: { on in
                        model.setBackup(on)
                        if on { _ = Backup.continueInBackground() }
                    }))
                    .accessibilityIdentifier("backup")
                    if model.backup {
                        switch model.authorization {
                        case .notDetermined:
                            Notice(text: L("photos_needed"), action: L("allow")) { model.requestPhotos() }
                        case .limited:
                            Notice(text: L("photos_partial_ios"), action: L("open_settings")) { openSettings() }
                        case .authorized:
                            EmptyView()
                        default:
                            Notice(text: L("photos_needed_ios"), action: L("open_settings")) { openSettings() }
                        }
                    }
                }
                Section {
                    Toggle(L("use_mobile_data"), isOn: Binding(get: { model.mobileData }, set: { model.setMobileData($0) }))
                        .accessibilityIdentifier("mobile-data")
                    if model.mobileData, let state = model.state {
                        MobileDataLimit(state: state)
                    }
                }
                Section(L("phone_name")) {
                    HStack {
                        TextField(L("phone_name"), text: $name)
                        if let state = model.state, name != state.device, !name.isEmpty {
                            Button(L("save")) {
                                Task { error = await model.rename(name) }
                            }
                        }
                    }
                    if let error {
                        Text(error).foregroundStyle(.red)
                    }
                }
                Section {
                    NavigationLink(L("advanced")) { AdvancedView() }
                }
                Section {
                    Button(L("disconnect"), role: .destructive) { confirmLeave = true }
                        .confirmationDialog(L("disconnect_confirm"), isPresented: $confirmLeave, titleVisibility: .visible) {
                            Button(L("disconnect"), role: .destructive) {
                                Task {
                                    await model.leave()
                                    dismiss()
                                }
                            }
                        }
                }
            }
            .navigationTitle(L("settings"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button(L("done")) { dismiss() }
                }
            }
            .onAppear { name = model.state?.device ?? "" }
        }
    }

    private func openSettings() {
        if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
    }
}

/// What few people need.
private struct AdvancedView: View {
    @EnvironmentObject var model: AppModel
    @State private var reports = true

    var body: some View {
        Form {
            Section {
                Toggle(L("error_reports"), isOn: Binding(get: { reports }, set: {
                    reports = $0
                    model.setErrorReports($0)
                }))
            }
            Section {
                Text(L("backup_note_ios")).font(.footnote).foregroundStyle(.secondary)
            }
            Section {
                Text(L("version", model.state?.version ?? "")).foregroundStyle(.secondary)
            }
        }
        .navigationTitle(L("advanced"))
        .onAppear { reports = model.state?.errorReports ?? true }
    }
}

/// A day's mobile data.
private struct MobileDataLimit: View {
    let state: PhoneState
    private static let choices: [(Int64, String)] = [
        (100_000_000, "100 MB"), (500_000_000, "500 MB"), (1_000_000_000, "1 GB"), (5_000_000_000, "5 GB"), (0, L("data_unlimited")),
    ]

    var body: some View {
        HStack {
            Text(L("daily_limit"))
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
