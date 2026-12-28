// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import SwiftUI
import UserNotifications

/// Permissions → the microphone (this iPhone as a PC's microphone) and notifications (push while closed). Both are
/// asked only when that feature is turned on; here they show their state.
struct MicPushPermissionRows: View {
    @Environment(\.scenePhase) private var phase
    @State private var mic = AVAudioApplication.shared.recordPermission
    @State private var notify = UNAuthorizationStatus.notDetermined

    var body: some View {
        Group {
            PermissionRow(icon: "mic", title: "Microphone",
                          why: "To use this iPhone as a PC’s microphone, and to record meetings.",
                          state: mic == .granted ? .allowed : mic == .denied ? .refused : .notAsked)
            PermissionRow(icon: "bell", title: "Notifications",
                          why: "Only for Notifications while closed (a preview, in Settings): agent questions and calls, links, text, files, Find my phone and the alerts you choose from your PCs.",
                          state: notify == .authorized || notify == .provisional ? .allowed : notify == .denied ? .refused : .notAsked)
        }
        .task(id: phase) {
            guard phase == .active else { return }
            mic = AVAudioApplication.shared.recordPermission
            notify = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        }
    }
}
