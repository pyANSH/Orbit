// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UserNotifications

extension IOSStatus {
    @MainActor static func current() async -> IOSStatus {
        let notifications = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
        let camera = AVCaptureDevice.authorizationStatus(for: .video)
        let mic = AVAudioApplication.shared.recordPermission
        return IOSStatus(find: Features.isOn("find"), cameraEnabled: Features.isOn("phone-mic"),
                         camera: camera == .authorized ? .allowed : camera == .notDetermined ? .ask : .denied,
                         microphone: mic == .granted ? .allowed : mic == .undetermined ? .ask : .denied,
                         notifications: notifications == .notDetermined ? .ask : notifications == .denied ? .denied : .allowed,
                         push: PushCenter.available ? (PushCenter.shared.on ? .on : .off) : .unavailable)
    }
}

struct MicPushPermissionRows: View {
    @Environment(\.scenePhase) private var phase
    @State private var mic = AVAudioApplication.shared.recordPermission
    @State private var settings: UNNotificationSettings?

    var body: some View {
        Group {
            PermissionRow(icon: "mic", title: "Microphone",
                          why: "Start the microphone from a PC's page on this iPhone or record a meeting.",
                          state: mic == .granted ? .allowed : mic == .denied ? .refused : .notAsked,
                          action: mic == .undetermined ? ("Allow microphone", askMic) : nil)
            if let settings {
                let notify = settings.authorizationStatus
                PermissionRow(icon: "bell", title: "Notifications",
                              why: PushCenter.available
                                  ? "For battery alerts and meeting reminders. To ring while locked, also set up Notifications while closed."
                                  : "For battery alerts and meeting reminders. This build has no push notifications. Keep Orbithread open to ring this iPhone.",
                              state: notify == .notDetermined ? .notAsked : notify == .denied ? .refused : .allowed,
                              action: notify == .notDetermined ? ("Allow notifications", askNotifications) : nil)
                if PushCenter.available && notify == .authorized {
                    PermissionRow(icon: "bell.badge", title: "Time sensitive notifications",
                                  why: "Ring alerts can pass through a Focus that allows them. Silent mode still applies.",
                                  state: settings.timeSensitiveSetting == .enabled ? .allowed : .refused)
                }
            }
        }
        .task(id: phase) {
            guard phase == .active else { return }
            mic = AVAudioApplication.shared.recordPermission
            settings = await UNUserNotificationCenter.current().notificationSettings()
        }
    }

    private func askMic() {
        Task {
            _ = await AVAudioApplication.requestRecordPermission()
            mic = AVAudioApplication.shared.recordPermission
        }
    }

    private func askNotifications() {
        Task {
            let center = UNUserNotificationCenter.current()
            _ = try? await center.requestAuthorization(options: [.alert, .sound, .badge])
            settings = await center.notificationSettings()
        }
    }
}
