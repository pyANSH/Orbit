// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// The part of the controls that shows when they are pulled up: what else the PC does from here, and what it sent.
struct PCMoreControls: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    let device: Device

    var body: some View {
        let d = device
        let links = DeviceOffer.links(d, paired: store.isPaired(d), reachable: store.reachable(d), keeper: store.lookKeeper(of: d) != nil)
        VStack(alignment: .leading, spacing: Metrics.gap) {
            if !links.isEmpty {
                Panel {
                    PanelRows(items: links) { link in
                        Group {
                            if link == .remote {
                                // Full screen: a drag on the trackpad would move the sheet instead of the pointer.
                                Button { router.pageModal = .trackpad } label: { label(link) }
                            } else {
                                NavigationLink(value: link) { label(link) }
                            }
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            SentByPC(pc: d.id)
        }
        .padding(.bottom, 24)
    }

    private func label(_ link: DeviceOffer.Link) -> some View {
        switch link {
        case .files: RowLabel("Files", icon: "folder") { RowChevron() }
        case .commands: RowLabel("Commands", icon: "terminal") { RowChevron() }
        case .smartHome: RowLabel("Smart home", icon: "house") { RowChevron() }
        case .microphone: RowLabel("Use iPhone as microphone", icon: "mic") { RowChevron() }
        case .listen: RowLabel("Listen to PC", icon: "headphones") { RowChevron() }
        case .remote: RowLabel("Trackpad and keyboard", icon: "rectangle.and.hand.point.up.left") { RowChevron() }
        case .look: RowLabel("Change its picture", icon: "photo") { RowChevron() }
        }
    }
}
