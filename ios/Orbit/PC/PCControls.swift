// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The glass sheet over a device's page. Lowered, it is exactly as high as the controls people use most. Pulled up, it
/// has the rest: what else the PC does, and what it sent. It opens Send, the screen and the trackpad from inside,
/// because iOS opens nothing from under a sheet.
struct PCControls: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let id: String
    /// Measured here: the height the lowered sheet needs.
    @Binding var low: CGFloat
    /// The height it gets.
    let height: CGFloat
    @Binding var raised: Bool
    @State private var path: [DeviceOffer.Link] = []
    @State private var position = ScrollPosition(edge: .top)

    var body: some View {
        // A page of its own (Files, Commands) needs the room: the sheet stays up until Back.
        let device = store.devices.first { $0.id == id }
        let plain = device.map(store.plainPage) ?? false
        let up = raised && !plain || !path.isEmpty
        NavigationStack(path: $path) {
            ScrollView {
                if let d = device {
                    VStack(spacing: 16) {
                        PCMainControls(device: d)
                            .padding(.top, plain ? 8 : 28)
                            .padding(.bottom, 4)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { low = $0 }
                        if !plain {
                            PCMoreControls(device: d)
                                .padding(.top, 20) // so the lowered sheet ends above the first line, not through it
                                .accessibilityHidden(!up)
                        }
                    }
                    .padding(.horizontal, Metrics.margin)
                    .id(d.id) // another device in the same sheet starts fresh
                }
            }
            .scrollPosition($position)
            .scrollDisabled(!up && !plain)
            .scrollBounceBehavior(.basedOnSize)
            .toolbarVisibility(.hidden, for: .navigationBar)
            .navigationDestination(for: DeviceOffer.Link.self) { link in
                if let d = store.devices.first(where: { $0.id == id }) { page(link, d) }
            }
        }
        .safeAreaInset(edge: .bottom) { PowerUndoBar() }
        .environment(\.panelGround, .glass)
        .presentationDetents(!path.isEmpty ? [.large] : plain ? [.height(height)] : [.height(height), .large], selection: detent(up))
        .presentationBackgroundInteraction(.enabled(upThrough: .height(height)))
        .presentationDragIndicator(plain ? .hidden : .visible)
        .interactiveDismissDisabled()
        .onChange(of: path) { _, now in if !now.isEmpty { raised = true } else if plain { raised = false } }
        .onChange(of: up) { _, up in if !up { position.scrollTo(edge: .top) } }
        .onChange(of: id) {
            path = []
            raised = false
        }
        .sheet(item: modal(cover: false), onDismiss: modalGone) { shown($0) }
        .fullScreenCover(item: modal(cover: true), onDismiss: modalGone) { shown($0) }
    }

    /// The lowered height changes with what is in it, so what is kept is only whether the sheet is up.
    private func detent(_ up: Bool) -> Binding<PresentationDetent> {
        Binding(get: { up ? .large : .height(height) }, set: { raised = $0 == .large })
    }

    @ViewBuilder private func page(_ link: DeviceOffer.Link, _ d: Device) -> some View {
        switch link {
        case .files: FilesView(device: d)
        case .commands: CommandsView(device: d)
        case .smartHome: SmartHomeView(device: d)
        case .audio: SoundOutputs(device: d)
        case .microphone: PhoneMicView(device: d)
        case .listen: ListenView(device: d)
        case .look: DeviceLookView(device: d)
        case .screenshot: PCScreenshot(device: d)
        case .remote: EmptyView() // a cover: PCMoreControls
        }
    }

    // MARK: what opens over the controls

    private func modal(cover: Bool) -> Binding<AppRouter.PageModal?> {
        Binding(get: { router.presentedPageModal.flatMap { ($0 != .send) == cover ? $0 : nil } },
                set: { if $0 == nil && router.openDevice != nil { router.pageModal = nil } })
    }

    private func modalGone() { router.pageModalOnScreen = false }

    private func shown(_ modal: AppRouter.PageModal) -> some View {
        Group {
            switch modal {
            case .send: SendView(to: id)
            case .screen: if let d = store.devices.first(where: { $0.id == id }) { ScreenAccess(device: d) }
            case .trackpad: if let d = store.devices.first(where: { $0.id == id }) { ScreenAccess(device: d, remote: true) }
            }
        }
        .environment(\.panelGround, .page)
        .onAppear { router.pageModalOnScreen = true }
    }
}
