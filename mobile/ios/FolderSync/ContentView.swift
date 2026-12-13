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
            // iPad, a foldable opened and landscape: a readable column in the middle.
            .modifier(ReadableWidth())
        }
        .onAppear { model.phaseChanged(.active) }
        .modifier(OpenedLink())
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

/// A room's QR code scanned with the Camera app opens FolderSync with its
/// link: out of a room it joins at once; in another room it asks first.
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
            .alert("FolderSync", isPresented: Binding(get: { model.received != nil }, set: { if !$0 { model.received = nil } })) {
                Button(L("ok"), role: .cancel) { model.received = nil }
            } message: {
                Text(model.received ?? "")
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

private struct JoinSection: View {
    @EnvironmentObject var model: AppModel
    @State private var code = ""
    @State private var error: String?
    @State private var busy = false
    @State private var scanning = false

    var body: some View {
        Section {
            Text(L("app_tagline"))
            Button {
                error = nil
                scanning = true
            } label: {
                Label(L("scan_qr"), systemImage: "qrcode.viewfinder")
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
            TextField(L("room_code"), text: $code)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .accessibilityIdentifier("room-code")
            if let error {
                Text(error).foregroundStyle(.red)
            }
            Button(L("join")) {
                busy = true
                Task {
                    error = await model.join(code)
                    busy = false
                }
            }
            .disabled(code.trimmingCharacters(in: .whitespaces).isEmpty || busy)
            .accessibilityIdentifier("join")
        } header: {
            Text(L("join_title"))
        } footer: {
            Text(L("join_where_qr_ios") + "\n\n" + L("join_note"))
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
        if !state.connected.isEmpty { return L("computers_online", state.connected.joined(separator: L("list_separator"))) }
        if NetworkWatch.shared.held { return L("held_home") }
        return state.running ? L("no_computer_online") : L("connects_when_needed")
    }

    var body: some View {
        Section(L("room_title", state.room)) {
            Text(devicesText)
                .accessibilityIdentifier("devices")
            if state.relayQuota {
                Text(L("relay_quota")).font(.footnote)
            }
            if let web = URL(string: state.web), !state.web.isEmpty {
                Button(L("browse_room_files")) { openURL(web) }
            }
            Button(L("leave_room"), role: .destructive) { confirmLeave = true }
                .confirmationDialog(L("leave_room_confirm"), isPresented: $confirmLeave, titleVisibility: .visible) {
                    Button(L("leave_room"), role: .destructive) { Task { await model.leave() } }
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
            Toggle(L("backup_photos"), isOn: Binding(get: { model.backup }, set: { model.setBackup($0) }))
                .accessibilityIdentifier("backup")
            if model.backup {
                Picker(L("backup_which"), selection: Binding(get: { model.picking }, set: { model.setPicking($0) })) {
                    Text(L("scope_all_short")).tag(false)
                    Text(L("scope_selected")).tag(true)
                }
                .pickerStyle(.segmented)
                .accessibilityIdentifier("scope")
                switch model.authorization {
                case .notDetermined:
                    Notice(text: L("photos_needed"), action: L("allow")) { model.requestPhotos() }
                case .limited:
                    if model.picking {
                        Text(L("limited_note"))
                        Button(L("pick_photos")) { model.pickLimited() }
                            .accessibilityIdentifier("pick")
                    } else {
                        Notice(text: L("photos_partial_ios"), action: L("open_settings")) { openSettings() }
                    }
                    progress
                case .authorized:
                    if model.picking {
                        PhotosPicker(selection: $picked, matching: .any(of: [.images, .videos]), photoLibrary: .shared()) {
                            Text(L("pick_photos"))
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
                    Notice(text: L("photos_needed_ios"), action: L("open_settings")) { openSettings() }
                }
            }
            Toggle(L("mobile_data"), isOn: Binding(get: { model.mobileData }, set: { model.setMobileData($0) }))
                .accessibilityIdentifier("mobile-data")
            if model.mobileData {
                MobileDataLimit(state: state)
            }
            if model.backup {
                if Backup.canContinue && PhotoBackup.readable && model.counts.pending > 0 && state.running {
                    Button(continuing ? L("keeps_backing_up") : L("keep_backing_up")) {
                        continuing = Backup.continueInBackground()
                    }
                    .disabled(continuing)
                }
            }
        } header: {
            Text(L("backup_section"))
        } footer: {
            Text(L("backup_note_ios"))
        }
    }

    @ViewBuilder private var progress: some View {
        let counts = model.counts
        if counts.total > 0 {
            Text(L(model.picking ? "picked_sent" : "backed_up", counts.done, counts.total)).accessibilityIdentifier("progress")
            ProgressView(value: Double(counts.done), total: Double(counts.total))
        }
        if counts.pending > 0 {
            Text(L("pending", counts.pending))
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
        if !NetworkWatch.shared.connected { return L("status_offline") }
        if !NetworkWatch.shared.allowed {
            return state.mobileDataOver && NetworkWatch.shared.metered
                ? L("status_data_used") : L("status_wifi")
        }
        if !state.running { return "" }
        if state.connected.isEmpty { return L("status_no_computer") }
        if counts.pending > 0 || counts.staged > 0 { return L("status_backing_up") }
        return L("status_done")
    }

    private func openSettings() {
        if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
    }
}

/// A day's mobile data for backing up.
private struct MobileDataLimit: View {
    let state: PhoneState
    private static let choices: [(Int64, String)] = [
        (100_000_000, "100 MB"), (500_000_000, "500 MB"), (1_000_000_000, "1 GB"), (5_000_000_000, "5 GB"), (0, L("data_unlimited")),
    ]

    var body: some View {
        HStack {
            Text(L("data_used_today", ByteCountFormatter.string(fromByteCount: state.mobileDataUsed, countStyle: .file)))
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
        Section(L("phone_section")) {
            HStack {
                TextField(L("phone_name"), text: $name)
                if name != state.device && !name.isEmpty {
                    Button(L("save")) {
                        Task { error = await model.rename(name) }
                    }
                }
            }
            if let error {
                Text(error).foregroundStyle(.red)
            }
            Toggle(L("error_reports"), isOn: Binding(get: { reports }, set: {
                reports = $0
                model.setErrorReports($0)
            }))
            Text(L("version", state.version)).font(.footnote).foregroundStyle(.secondary)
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
