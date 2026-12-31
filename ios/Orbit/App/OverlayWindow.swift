// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import UIKit

// What must show whatever is open: a ring, an agent's call, a PC asking for the camera, and the short result of an
// action. iOS presents one sheet or cover at a time from a screen, so with any sheet up (a PC's page always has one)
// these would wait behind it. They get a window of their own above the app instead.

/// What covers everything, most urgent first.
enum OverlayCover: Equatable {
    case ring
    case agentCall(AgentItem)
    case camera
}

/// Puts the overlay window over the scene this view is in.
struct OverlayWindow: UIViewRepresentable {
    @EnvironmentObject private var store: Store
    @ObservedObject private var camera = CameraCenter.shared

    private var cover: OverlayCover? {
        if store.inbox.ringingFrom != nil { return .ring }
        if let call = store.agentRing { return .agentCall(call) }
        return camera.shown ? .camera : nil
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIView(context: Context) -> SceneFinder {
        let v = SceneFinder()
        v.isUserInteractionEnabled = false
        v.isAccessibilityElement = false
        v.found = { [store, coordinator = context.coordinator] in coordinator.attach($0, store: store) }
        return v
    }

    func updateUIView(_ view: SceneFinder, context: Context) {
        context.coordinator.show(cover, toast: store.toast)
    }

    @MainActor
    final class Coordinator {
        private var window: UIWindow?
        private let model = OverlayModel()
        private var hiding: Task<Void, Never>?
        private var covered = false

        func attach(_ scene: UIWindowScene, store: Store) {
            guard window?.windowScene !== scene else { return }
            let w = UIWindow(windowScene: scene)
            w.windowLevel = .alert
            w.backgroundColor = .clear
            let host = OverlayController(rootView: AnyView(OverlayView(model: model).environmentObject(store)))
            host.view.backgroundColor = .clear
            w.rootViewController = host
            window = w
            apply()
        }

        func show(_ cover: OverlayCover?, toast: String?) {
            guard cover != model.cover || toast != model.toast else { return }
            if cover != nil, model.cover == nil {
                // The keyboard is above every window: it would lie over Stop and Answer.
                UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
            }
            if let toast, toast != model.toast { AccessibilityNotification.Announcement(toast).post() }
            withAnimation(.snappy) {
                model.cover = cover
                model.toast = toast
            }
            apply()
        }

        /// Touches reach the app under a toast; a cover takes them all. Without either there is no window.
        private func apply() {
            guard let window else { return }
            window.isUserInteractionEnabled = model.cover != nil
            window.accessibilityViewIsModal = model.cover != nil
            if covered != (model.cover != nil) {
                covered = model.cover != nil
                UIAccessibility.post(notification: .screenChanged, argument: nil) // VoiceOver goes to it, and back
            }
            hiding?.cancel()
            if model.cover != nil || model.toast != nil {
                window.isHidden = false
            } else {
                hiding = Task {
                    try? await Task.sleep(for: .milliseconds(400)) // the closing animation
                    if !Task.isCancelled { window.isHidden = true }
                }
            }
        }
    }
}

/// Tells which scene it was put in.
final class SceneFinder: UIView {
    var found: ((UIWindowScene) -> Void)?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        if let scene = window?.windowScene { found?(scene) }
    }
}

/// Turns with the app: iOS asks the top window which orientations it allows, and that must stay the screen below's say.
private final class OverlayController: UIHostingController<AnyView> {
    override var supportedInterfaceOrientations: UIInterfaceOrientationMask {
        let app = view.window?.windowScene?.windows.first { $0 !== view.window && $0.windowLevel == .normal }
        return app?.rootViewController?.supportedInterfaceOrientations ?? .portrait
    }
}

@MainActor
@Observable
private final class OverlayModel {
    var cover: OverlayCover?
    var toast: String?
}

private struct OverlayView: View {
    @EnvironmentObject private var store: Store
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let model: OverlayModel

    var body: some View {
        ZStack(alignment: .top) {
            if let cover = model.cover {
                content(cover)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Palette.page, ignoresSafeAreaEdges: .all)
                    .transition(reduceMotion ? .opacity : .move(edge: .bottom))
            }
            if let toast = model.toast {
                Text(toast)
                    .font(.subheadline.weight(.medium))
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 18)
                    .padding(.vertical, 12)
                    .glassEffect(.regular, in: .rect(cornerRadius: 22))
                    .padding(.horizontal, Metrics.margin)
                    .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
                    .task(id: toast) {
                        try? await Task.sleep(for: .seconds(3))
                        if !Task.isCancelled { store.toast = nil }
                    }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .orbitControls()
    }

    @ViewBuilder private func content(_ cover: OverlayCover) -> some View {
        switch cover {
        case .ring:
            RingView()
        case .agentCall(let item):
            AgentRingView(item: item, answer: {
                store.agentRing = nil
                PushCenter.shared.open(pc: item.agentId, id: item.msg.id)
            }, later: { store.agentRing = nil })
        case .camera:
            CameraLinkView()
        }
    }
}
