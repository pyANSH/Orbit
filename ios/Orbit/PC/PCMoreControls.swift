// SPDX-License-Identifier: GPL-3.0-or-later
import QuickLook
import SwiftUI

/// The part of the controls that shows when they are pulled up: what else the PC does from here, and what it sent.
struct PCMoreControls: View {
    @EnvironmentObject private var store: Store
    @Environment(AppRouter.self) private var router
    @ObservedObject private var transfers = TransferCenter.shared
    let device: Device
    @State private var preview: URL?

    var body: some View {
        let d = device
        let links = DeviceOffer.links(d, paired: store.isPaired(d), reachable: store.reachable(d))
        let received = Received.sent(by: d, in: store.inbox.received)
        let files = transfers.jobs(for: d.id).filter { $0.direction == .receive }.reversed().prefix(3)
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
            if !received.isEmpty || !files.isEmpty {
                SectionHeading("From \(d.name)")
                ForEach(received) { r in
                    Panel { ReceivedRow(item: r).padding(Metrics.margin) }
                }
                ForEach(files) { job in
                    Panel { TransferRow(job: job, preview: $preview).padding(Metrics.margin) }
                }
            }
        }
        .padding(.bottom, 24)
        .quickLookPreview($preview)
    }

    private func label(_ link: DeviceOffer.Link) -> some View {
        switch link {
        case .files: RowLabel("Files", icon: "folder") { RowChevron() }
        case .commands: RowLabel("Commands", icon: "terminal") { RowChevron() }
        case .smartHome: RowLabel("Smart home", icon: "house") { RowChevron() }
        case .microphone: RowLabel("Use iPhone as microphone", icon: "mic") { RowChevron() }
        case .remote: RowLabel("Trackpad and keyboard", icon: "rectangle.and.hand.point.up.left") { RowChevron() }
        }
    }
}
