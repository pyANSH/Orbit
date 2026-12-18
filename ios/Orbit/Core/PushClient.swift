// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// A PC's side of iPhone push (docs/PROTOCOL.md 44.6). Kept apart from PushWire.swift, which the Notification
// Service Extension also builds (it has no AgentClient).

extension AgentClient {
    /// Gives this PC what it needs to push to this iPhone. 409 = iPhone push is off on that PC.
    func putPush(_ r: PushRegisterRequest) async throws -> PushRegisterReply {
        try await send("PUT", "/api/push", body: r, retry: true)
    }

    func deletePush() async throws {
        let _: ActionResponse = try await send("DELETE", "/api/push", retry: true)
    }
}
