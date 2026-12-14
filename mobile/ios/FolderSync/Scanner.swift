import AVFoundation
import CoreImage
import PhotosUI
import SwiftUI
import UIKit

/// Scans a room's QR code with the camera, on the phone (the computer's
/// FolderSync settings and the web version show one), or reads it from a
/// picture, or takes the code typed. `found` gets the text once.
struct RoomScanner: View {
    let found: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var access = AVCaptureDevice.authorizationStatus(for: .video)
    @State private var picked: PhotosPickerItem?
    @State private var typing = false
    @State private var code = ""
    @State private var problem: String?

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Group {
                    switch access {
                    case .authorized:
                        CameraView(found: finish)
                            .overlay(alignment: .top) {
                                Text(L("scan_aim"))
                                    .padding(10)
                                    .background(.thinMaterial, in: RoundedRectangle(cornerRadius: 10))
                                    .padding()
                            }
                    case .notDetermined:
                        ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
                    default:
                        VStack(spacing: 12) {
                            Text(L("scan_no_camera_ios"))
                            if let settings = URL(string: UIApplication.openSettingsURLString) {
                                Link(L("open_settings"), destination: settings)
                            }
                        }
                        .padding()
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }
                }
                // A picture of the QR code (a screenshot sent by someone), or the code itself.
                VStack(spacing: 10) {
                    if let problem {
                        Text(problem).foregroundStyle(.red).font(.footnote).multilineTextAlignment(.center)
                    }
                    PhotosPicker(selection: $picked, matching: .images) {
                        Label(L("qr_from_photos"), systemImage: "photo")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.large)
                    .accessibilityIdentifier("qr-from-photos")
                    Button(L("enter_code")) {
                        code = ""
                        typing = true
                    }
                    .accessibilityIdentifier("scanner-enter-code")
                }
                .padding()
                .background(.bar)
            }
            .navigationTitle(L("scan_qr"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(L("cancel")) { dismiss() }.accessibilityIdentifier("scan-cancel")
                }
            }
            .alert(L("enter_code"), isPresented: $typing) {
                TextField(L("connect_code"), text: $code)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button(L("connect")) {
                    let entered = code.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !entered.isEmpty { finish(entered) }
                }
                Button(L("cancel"), role: .cancel) {}
            }
        }
        .task {
            if access == .notDetermined {
                _ = await AVCaptureDevice.requestAccess(for: .video)
                access = AVCaptureDevice.authorizationStatus(for: .video)
            }
        }
        .onChange(of: picked) { _, item in
            guard let item else { return }
            picked = nil
            Task {
                let data = try? await item.loadTransferable(type: Data.self)
                if let text = data.flatMap(Self.qrText) {
                    finish(text)
                } else {
                    problem = L("qr_not_found")
                }
            }
        }
    }

    private func finish(_ text: String) {
        dismiss()
        found(text)
    }

    /// The text of the QR code in a picture, if it has one.
    static func qrText(in data: Data) -> String? {
        guard let image = CIImage(data: data),
              let detector = CIDetector(ofType: CIDetectorTypeQRCode, context: nil, options: [CIDetectorAccuracy: CIDetectorAccuracyHigh])
        else { return nil }
        return detector.features(in: image).compactMap { ($0 as? CIQRCodeFeature)?.messageString }.first
    }
}

private struct CameraView: UIViewControllerRepresentable {
    let found: (String) -> Void

    func makeUIViewController(context: Context) -> CameraController {
        let controller = CameraController()
        controller.found = found
        return controller
    }

    func updateUIViewController(_ controller: CameraController, context: Context) {}
}

final class CameraController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var found: ((String) -> Void)?
    private let session = AVCaptureSession()
    private let queue = DispatchQueue(label: "app.foldersync.scanner")
    private var preview: AVCaptureVideoPreviewLayer?
    private var done = false
    // Keeps the picture upright when an iPad or a phone turns.
    private var rotation: AVCaptureDevice.RotationCoordinator?
    private var turned: NSKeyValueObservation?

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        guard let camera = AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: camera),
              session.canAddInput(input) else { return }
        session.addInput(input)
        let output = AVCaptureMetadataOutput()
        guard session.canAddOutput(output) else { return }
        session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main)
        output.metadataObjectTypes = [.qr]
        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        view.layer.addSublayer(layer)
        preview = layer
        let coordinator = AVCaptureDevice.RotationCoordinator(device: camera, previewLayer: layer)
        rotation = coordinator
        layer.connection?.videoRotationAngle = coordinator.videoRotationAngleForHorizonLevelPreview
        turned = coordinator.observe(\.videoRotationAngleForHorizonLevelPreview, options: [.new]) { [weak layer] coordinator, _ in
            DispatchQueue.main.async { layer?.connection?.videoRotationAngle = coordinator.videoRotationAngleForHorizonLevelPreview }
        }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview?.frame = view.bounds
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        queue.async { [session] in session.startRunning() }
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        queue.async { [session] in session.stopRunning() }
    }

    func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject], from connection: AVCaptureConnection) {
        guard !done, let code = objects.compactMap({ $0 as? AVMetadataMachineReadableCodeObject }).first?.stringValue else { return }
        done = true
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        found?(code)
    }
}
