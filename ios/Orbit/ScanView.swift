// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UIKit

/// Scans the PC's pairing QR code inside Orbit (scanning it with the iPhone's Camera keeps working, and so does
/// typing the code). The camera is asked for when the scanner opens. Only orbit://pair codes are taken, and pairing
/// still waits for the confirmation sheet (docs/PROTOCOL.md 19.2).
struct ScanView: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var access = AVCaptureDevice.authorizationStatus(for: .video)
    @State private var problem: String?
    @State private var lastCode = ""
    @State private var done = false
    /// Gets a valid link once; the caller closes the scanner and shows the confirmation.
    let found: (PairLink) -> Void

    var body: some View {
        NavigationStack {
            ZStack {
                Color.black.ignoresSafeArea()
                switch access {
                case .authorized:
                    QRCameraView { handle($0) }
                        .ignoresSafeArea()
                    VStack(spacing: 16) {
                        Spacer()
                        RoundedRectangle(cornerRadius: 24)
                            .stroke(.white.opacity(0.85), lineWidth: 3)
                            .frame(width: 240, height: 240)
                            .accessibilityHidden(true)
                        Spacer()
                        Text(problem ?? "Point the camera at the QR code in Orbithread on the PC (Add a phone).")
                            .font(.callout.weight(problem == nil ? .regular : .semibold))
                            .multilineTextAlignment(.center)
                            .foregroundStyle(.white)
                            .padding(.horizontal, 16).padding(.vertical, 12)
                            .background(.black.opacity(0.55), in: RoundedRectangle(cornerRadius: 14))
                            .padding(.horizontal, 24).padding(.bottom, 32)
                    }
                case .notDetermined:
                    ProgressView().tint(.white)
                default:
                    VStack(spacing: 14) {
                        Image(systemName: "camera.fill").font(.system(size: 40)).foregroundStyle(.white.opacity(0.7))
                        Text("Orbithread can't use the camera").font(.headline).foregroundStyle(.white)
                        Text("Allow Camera for Orbithread in Settings, or close this and type the code instead.")
                            .font(.callout).multilineTextAlignment(.center).foregroundStyle(.white.opacity(0.8))
                        Button("Open Settings") {
                            if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) }
                        }
                        .buttonStyle(.primary)
                        .environment(\.colorScheme, .dark)
                    }
                    .padding(32)
                }
            }
            .navigationTitle("Scan the code")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
            .task {
                // Asked here, when the scanner opens, never before.
                if access == .notDetermined {
                    let ok = await AVCaptureDevice.requestAccess(for: .video)
                    access = ok ? .authorized : .denied
                }
            }
        }
    }

    private func handle(_ code: String) {
        guard !done, code != lastCode else { return }
        lastCode = code
        guard let url = URL(string: code.trimmingCharacters(in: .whitespacesAndNewlines)) else {
            problem = "That isn't an Orbithread pairing code."
            return
        }
        switch PairLink.parse(url) {
        case .success(let link):
            done = true
            UINotificationFeedbackGenerator().notificationOccurred(.success)
            found(link)
        case .failure(.notPairing):
            problem = "That isn't an Orbithread pairing code."
        case .failure(let p):
            problem = PairLink.explain(p)
        }
    }
}

/// The camera preview that reports QR codes (AVFoundation).
struct QRCameraView: UIViewControllerRepresentable {
    let onCode: (String) -> Void

    func makeUIViewController(context: Context) -> QRScannerController {
        let c = QRScannerController()
        c.onCode = onCode
        return c
    }

    func updateUIViewController(_ c: QRScannerController, context: Context) {
        c.onCode = onCode
    }
}

final class QRScannerController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var onCode: ((String) -> Void)?
    private let session = AVCaptureSession()
    private var preview: AVCaptureVideoPreviewLayer?
    /// startRunning / stopRunning block: never on the main thread.
    private let queue = DispatchQueue(label: "dev.orbit.scanner")

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        guard let camera = AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: camera), session.canAddInput(input) else { return }
        session.addInput(input)
        let output = AVCaptureMetadataOutput()
        guard session.canAddOutput(output) else { return }
        session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main)
        // Set after the output joined the session: only then does it list what it can read.
        if output.availableMetadataObjectTypes.contains(.qr) { output.metadataObjectTypes = [.qr] }
        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        view.layer.addSublayer(layer)
        preview = layer
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview?.frame = view.bounds
    }

    override func viewWillAppear(_ animated: Bool) {
        super.viewWillAppear(animated)
        let s = session
        queue.async { if !s.isRunning { s.startRunning() } }
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        let s = session
        queue.async { if s.isRunning { s.stopRunning() } }
    }

    // Called on the main queue (setMetadataObjectsDelegate above).
    nonisolated func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject],
                                    from connection: AVCaptureConnection) {
        guard let code = metadataObjects.compactMap({ ($0 as? AVMetadataMachineReadableCodeObject)?.stringValue }).first else { return }
        MainActor.assumeIsolated { onCode?(code) }
    }
}
