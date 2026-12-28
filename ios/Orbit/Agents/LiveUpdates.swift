// SPDX-License-Identifier: GPL-3.0-or-later
import Combine
import SwiftUI

/// Subscribe with .onReceive(store.live.events) { update in ... }. Filter by update.pc
/// and update.event.kind (.home, .vault, .devices for media, .agenttalk for a session).
/// The event carries the original JSON. Read current state on .hello after a gap.
/// Delivery is on the main actor. A subscription never opens another connection.
@MainActor
final class LiveUpdates {
    struct Update {
        let pc: String
        let event: LiveEvent
    }

    private let changes = PassthroughSubject<Update, Never>()
    var events: AnyPublisher<Update, Never> { changes.eraseToAnyPublisher() }
    private var streams: [String: Task<Void, Never>] = [:]
    private var connected = Set<String>()
    private var messages: Task<Void, Never>?
    private var homeEnabled: Bool?

    var refreshSeconds: Int {
        LiveRetry.refreshSeconds(paired: Set(streams.keys), connected: connected)
    }

    func follow(_ pcs: [PairedAgent], home: Bool, store: Store) {
        let ids = Set(pcs.map(\.id))
        for id in streams.keys where !ids.contains(id) || homeEnabled != home {
            streams.removeValue(forKey: id)?.cancel()
            connected.remove(id)
        }
        homeEnabled = home
        if ids.isEmpty { messages?.cancel(); messages = nil }
        for id in ids where streams[id] == nil {
            streams[id] = Task { await self.listen(id, store: store) }
        }
    }

    private func listen(_ id: String, store: Store) async {
        var retry = LiveRetry()
        while !Task.isCancelled, !OrbitOff.isOff, let pc = store.agent(id) {
            var status: Int?
            if store.health.shouldAsk(id, now: Date()) {
                let client = store.client(pc)
                if let request = try? client.eventRequest() {
                    let (input, output) = AsyncStream<Packet>.makeStream(bufferingPolicy: .bufferingNewest(64))
                    var parser = EventParser()
                    let reader = StreamReader(request: request, pin: client.pin, idle: 45) { bytes in
                        for event in parser.feed(bytes) { output.yield(.event(event)) }
                        return true
                    } onEnd: { end in
                        if case .status(let code) = end { output.yield(.status(code)) }
                        output.finish()
                    }
                    defer { reader.cancel() }
                    for await packet in input {
                        guard !Task.isCancelled, !OrbitOff.isOff else { return }
                        switch packet {
                        case .status(let code): status = code
                        case .event(let event):
                            if event.kind == .hello { connected.insert(id) }
                            receive(event, pc: id, store: store)
                        }
                    }
                }
            }
            guard !Task.isCancelled else { return }
            let delay = retry.delay(status: status, connected: connected.remove(id) != nil)
            try? await Task.sleep(for: .seconds(delay))
        }
    }

    private enum Packet {
        case event(LiveEvent)
        case status(Int)
    }

    private func receive(_ event: LiveEvent, pc: String, store: Store) {
        switch event.kind {
        case .hello, .devices:
            if let reply = try? JSONDecoder().decode(DevicesResponse.self, from: event.data) {
                store.liveDevices(reply.devices, from: pc)
            }
        case .agentmsg where Features.isOn("agents"):
            // A burst often includes the same message, then a read receipt.
            if messages == nil {
                messages = Task {
                    try? await Task.sleep(for: .milliseconds(250))
                    guard !Task.isCancelled else { return }
                    messages = nil
                    if Features.isOn("agents") { await store.loadAgentMessages() }
                }
            }
        default: break
        }
        changes.send(Update(pc: pc, event: event))
    }
}

struct LiveConnections: ViewModifier {
    @EnvironmentObject var store: Store
    @ObservedObject var home: HomeNetwork
    let active: Bool

    private struct Targets: Equatable {
        let pcs: [PairedAgent]
        let home: Bool
    }

    func body(content: Content) -> some View {
        content.onChange(of: Targets(pcs: active ? store.agents : [], home: home.enabled), initial: true) { _, targets in
            store.live.follow(targets.pcs, home: targets.home, store: store)
        }
        .onDisappear { store.live.follow([], home: home.enabled, store: store) }
    }
}
