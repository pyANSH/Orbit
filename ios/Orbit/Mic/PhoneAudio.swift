// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import Foundation

/// CallKit owns activation for calls. Every other user must release its engine before giving the session back.
@MainActor
final class PhoneAudio {
    static let shared = PhoneAudio()
    enum Use: String {
        case meeting = "the meeting recording"
        case microphone = "the microphone link"
        case listen = "PC audio"
        case call = "the call"
        case picture = "Picture in Picture"
    }

    private let session = AVAudioSession.sharedInstance()
    private var owner: Use?
    private var interrupt: (() -> Void)?
    private var observers: [NSObjectProtocol] = []

    private init() {
        Features.changed.append { id in
            guard !Features.isOn(id) else { return }
            Task { @MainActor in
                let audio = PhoneAudio.shared
                switch (audio.owner, id) {
                case (.listen, "phone-mic"), (.microphone, "phone-mic"), (.meeting, "meetings"),
                     (.meeting, "notes"), (.picture, "screen"): audio.interrupt?()
                default: break
                }
            }
        }
        let center = NotificationCenter.default
        observers.append(center.addObserver(forName: AVAudioSession.interruptionNotification, object: session, queue: .main) { [weak self] n in
            guard n.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt == AVAudioSession.InterruptionType.began.rawValue else { return }
            MainActor.assumeIsolated { self?.interrupt?() }
        })
        observers.append(center.addObserver(forName: AVAudioSession.routeChangeNotification, object: session, queue: .main) { [weak self] n in
            guard n.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt == AVAudioSession.RouteChangeReason.oldDeviceUnavailable.rawValue else { return }
            MainActor.assumeIsolated { self?.interrupt?() }
        })
        observers.append(center.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification, object: session, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.interrupt?() }
        })
    }

    func begin(_ use: Use, interrupted: @escaping () -> Void) throws {
        if use == .call { interrupt?() }
        if let owner { throw APIError(message: "Stop \(owner.rawValue) first.", kind: .badAnswer) }
        guard !OrbitOff.isOff else { throw APIError(message: OrbitOff.message, kind: .badAnswer) }
        switch use {
        case .call: try session.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetoothHFP])
        case .microphone: try session.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetoothHFP, .defaultToSpeaker])
        case .meeting: try session.setCategory(.record, mode: .default, options: [.allowBluetoothHFP])
        case .listen, .picture: try session.setCategory(.playback, mode: .moviePlayback)
        }
        if use != .call { try session.setActive(true) }
        owner = use
        interrupt = interrupted
    }

    func end(_ use: Use) {
        guard owner == use else { return }
        owner = nil
        interrupt = nil
        if use != .call { try? session.setActive(false, options: .notifyOthersOnDeactivation) }
    }

    static func permission() async -> Bool {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: return true
        case .denied: return false
        default: return await AVAudioApplication.requestRecordPermission()
        }
    }
}
