// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

extension EnvironmentValues {
    /// How much of the page the lowered controls cover, so what is on it can end above them.
    @Entry var controlsHeight: CGFloat = 0
}

/// Shows a device's controls over its page. It sits on the root view, not on the page: iOS doesn't close a sheet
/// reliably when the view that opened it goes away, as the page does with a back swipe. The sheet follows
/// `router.openDevice` alone, so a swipe that is cancelled changes nothing.
struct PCControlsPresenter: ViewModifier {
    @Environment(AppRouter.self) private var router
    @State private var screen: CGFloat = 800
    @State private var low: CGFloat = 220
    @State private var raised = false

    func body(content: Content) -> some View {
        content
            .safeAreaInset(edge: .bottom) { if !router.showsControls { PowerUndoBar() } }
            .environment(\.controlsHeight, height)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { screen = $0 }
            // Only the router closes it. The person can't.
            .sheet(isPresented: Binding(get: { router.showsControls }, set: { _ in }), onDismiss: gone) {
                if let id = router.controlsDevice {
                    PCControls(id: id, low: $low, height: height, raised: $raised)
                        .orbitControls()
                        .onAppear { router.controlsOnScreen = true }
                }
            }
            .onChange(of: router.showsControls) { _, shows in
                if !shows { router.controlsLeave() }
            }
    }

    /// As high as the first controls are, and never so high with large text that the page and its Back are covered.
    private var height: CGFloat { min(low, screen * 0.6) }

    private func gone() {
        raised = false
        router.controlsGone()
    }
}
