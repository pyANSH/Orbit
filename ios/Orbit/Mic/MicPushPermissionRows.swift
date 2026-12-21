// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import SwiftUI
import UIKit
import UserNotifications

/// Permissions → the microphone (this iPhone as a PC's microphone) and notifications (push while closed). Both are
/// asked only when that feature is turned on; here they show their state and lead to iPhone Settings.
struct MicPushPermissionRows: View {
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var phase
    @State private var mic = AVAudioApplication.shared.recordPermission
    @State private var notify = UNAuthorizationStatus.notDetermined

    var body: some View {
        Group {
            PermissionRow(icon: "mic", title: "Microphone",
                          why: "Only while you use this iPhone as a PC’s microphone, on that PC’s page. Asked the first time.",
                          state: mic == .granted ? .allowed : .off(onText: mic == .denied ? "Off" : "Not asked yet"),
                          action: openSettings, actionTitle: { mic == .denied ? "Open Settings" : nil })
            PermissionRow(icon: "bell", title: "Notifications",
                          why: "Only for Notifications while closed (a preview, in Settings): agent questions and calls, links, text, files and Find my phone from your PCs.",
                          state: notify == .authorized || notify == .provisional ? .allowed : .off(onText: notify == .denied ? "Off" : "Not asked yet"),
                          action: openSettings, actionTitle: { notify == .denied ? "Open Settings" : nil })
        }
        .task(id: phase) {
            guard phase == .active else { return }
            mic = AVAudioApplication.shared.recordPermission
            notify = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        }
    }

    private func openSettings() {
        if let u = URL(string: UIApplication.openSettingsURLString) { openURL(u) }
    }
}
