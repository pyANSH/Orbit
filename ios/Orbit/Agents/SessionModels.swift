// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI
import Combine

/// Coalesce bursts while a read is in flight. A change during a read needs one
/// more read afterwards. Stop the timer and the subscription with the page.
struct SessionRefresh: ViewModifier {
    @EnvironmentObject var store: Store
    @Environment(\.scenePhase) var phase
    var pc: String?
    var session: String?
    let load: @MainActor () async -> Void

    func body(content: Content) -> some View {
        let active = phase == .active && !store.orbitOff && Features.isOn("agents")
        content.task(id: active) {
            guard active else { return }
            let (ticks, trigger) = AsyncStream<Void>.makeStream(bufferingPolicy: .bufferingNewest(1))
            let events = store.live.events
                .filter { (pc == nil || pc == $0.pc) && $0.event.changesSession(session) }
                .throttle(for: .milliseconds(400), scheduler: RunLoop.main, latest: true)
                .sink { _ in trigger.yield(()) }
            let timer = Timer.publish(every: 10, on: .main, in: .common).autoconnect()
                .sink { _ in trigger.yield(()) }
            defer { timer.cancel(); events.cancel(); trigger.finish() }
            trigger.yield(())
            for await _ in ticks {
                guard !Task.isCancelled else { break }
                await load()
            }
        }
        .refreshable { await load() }
    }
}

@MainActor @Observable
final class SessionIndex {
    private(set) var lists = [String: SessionList]()
    private(set) var errors = [String: String]()
    private(set) var loaded = false
    private var requests = LatestRequest()

    func load(_ store: Store) async {
        guard Features.isOn("agents"), !OrbitOff.isOff else { return }
        let request = requests.start()
        let pcs = store.agents
        var results = lists.filter { store.agent($0.key) != nil }
        var failures = [String: String]()
        await withTaskGroup(of: (PairedAgent, Result<SessionList, Error>).self) { group in
            for pc in pcs {
                guard store.health.shouldAsk(pc.id, now: Date()) else {
                    results[pc.id] = nil
                    failures[pc.id] = store.health.needsPair.contains(pc.id) ? "Pair this iPhone again." : "Try again in a minute."
                    continue
                }
                let client = store.client(pc)
                group.addTask {
                    do { return (pc, .success(try await client.agentSessions())) }
                    catch { return (pc, .failure(error)) }
                }
            }
            for await (pc, result) in group {
                switch result {
                case .success(let list): results[pc.id] = list
                case .failure(let error):
                    if (error as? APIError)?.status != nil { results[pc.id] = nil }
                    failures[pc.id] = AgentSession.error(error, pc: pc.name)
                }
            }
        }
        guard !Task.isCancelled, requests.isLatest(request) else { return }
        for (pc, list) in results where failures[pc] == nil {
            store.agentDrafts.keepSessions(Set(list.sessions.map(\.id)), on: pc)
        }
        lists = results
        errors = failures
        loaded = true
    }
}

@MainActor @Observable
final class SessionDetail {
    private(set) var page: SessionPage?
    private(set) var error: String?
    private(set) var busy = false
    private(set) var problem: String?
    private var requests = LatestRequest()

    func load(_ store: Store, pc: PairedAgent, id: String) async {
        guard Features.isOn("agents"), !OrbitOff.isOff, store.agent(pc.id) != nil else { return }
        let request = requests.start()
        guard store.health.shouldAsk(pc.id, now: Date()) else {
            page = nil
            error = store.health.needsPair.contains(pc.id) ? "Pair this iPhone again." : "Try again in a minute."
            return
        }
        do {
            let result = try await store.client(pc).agentSession(id)
            guard requests.isLatest(request), !Task.isCancelled else { return }
            let draft = store.agentDrafts[pc.id, id]
            if draft.confirmed(by: result.prompts?.items ?? []) {
                store.agentDrafts[pc.id, id] = SessionDraft(text: "")
            }
            page = result
            error = nil
        } catch {
            guard requests.isLatest(request), !Task.isCancelled else { return }
            if (error as? APIError)?.status != nil { page = nil }
            self.error = AgentSession.error(error, pc: pc.name)
        }
    }

    func change(_ store: Store, pc: PairedAgent, stop: String? = nil) {
        guard !busy, error == nil, let page, Features.isOn("agents"), !OrbitOff.isOff, store.agent(pc.id) != nil else { return }
        let id = page.session.id
        var draft = store.agentDrafts[pc.id, id]
        let message = SessionMessage(page: page, text: draft.text)
        guard stop != nil || message != nil else { return }
        busy = true
        problem = nil
        if stop == nil {
            // Persist before the POST so a lost response or app termination
            // can be reconciled the next time the session opens.
            draft.previous = Set(page.prompts?.items.map(\.id) ?? [])
            store.agentDrafts[pc.id, id] = draft
        }
        let client = store.client(pc)
        Task {
            defer { busy = false }
            do {
                if let stop { try await client.stopPrompt(stop) }
                else if let message {
                    _ = try await client.prompt(message)
                    if store.agentDrafts[pc.id, id] == draft {
                        store.agentDrafts[pc.id, id] = SessionDraft(text: "")
                    }
                }
            } catch {
                if stop != nil || (error as? APIError)?.status != nil {
                    if stop == nil, store.agentDrafts[pc.id, id] == draft {
                        store.agentDrafts[pc.id, id] = SessionDraft(text: draft.text)
                    }
                    problem = AgentSession.error(error, pc: pc.name, writing: true)
                }
            }
            await load(store, pc: pc, id: id)
        }
    }
}
