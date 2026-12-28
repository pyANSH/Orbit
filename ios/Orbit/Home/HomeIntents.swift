// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import Foundation

private func reportPresence(_ home: Bool) async throws {
    let snapshot = try ParityIntentsSend.snapshot(feature: SmartHome.feature)
    let message = SmartHome.presence(home: home, phoneID: snapshot.phoneId, now: Date())
    guard await ParityIntentsSend.post(message, snapshot) else {
        throw IntentFailure("No PC accepted the update. Check your connection and Smart triggers on your PC.")
    }
}

struct ArriveHomeIntent: AppIntent {
    static var title: LocalizedStringResource = "I'm home"
    static var description = IntentDescription("Tell your PCs you're home. Add this action to an Arrive automation in Shortcuts.")
    static var openAppWhenRun = false

    func perform() async throws -> some IntentResult {
        try await reportPresence(true)
        return .result()
    }
}

struct LeaveHomeIntent: AppIntent {
    static var title: LocalizedStringResource = "I left"
    static var description = IntentDescription("Tell your PCs you left home. Add this action to a Leave automation in Shortcuts.")
    static var openAppWhenRun = false

    func perform() async throws -> some IntentResult {
        try await reportPresence(false)
        return .result()
    }
}
