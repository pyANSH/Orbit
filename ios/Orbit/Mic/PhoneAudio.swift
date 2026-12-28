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
    private var resumeMeeting: (() -> Void)?
    private var suspended: (() -> Void)?
    private var callHasAudio = false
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
            guard let raw = n.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt,
                  let type = AVAudioSession.InterruptionType(rawValue: raw) else { return }
            let options = AVAudioSession.InterruptionOptions(rawValue: n.userInfo?[AVAudioSessionInterruptionOptionKey] as? UInt ?? 0)
            MainActor.assumeIsolated {
                guard let self else { return }
                if type == .began { self.suspend() }
                else if self.owner != .call && !self.callHasAudio { self.resumeIfAllowed(options.contains(.shouldResume)) }
            }
        })
        observers.append(center.addObserver(forName: AVAudioSession.routeChangeNotification, object: session, queue: .main) { [weak self] n in
            guard n.userInfo?[AVAudioSessionRouteChangeReasonKey] as? UInt == AVAudioSession.RouteChangeReason.oldDeviceUnavailable.rawValue else { return }
            // Input changes are handled by PhoneInput. Don't play PC sound through the speaker
            // when the person takes their headphones off.
            MainActor.assumeIsolated { if self?.owner == .listen { self?.interrupt?() } }
        })
        observers.append(center.addObserver(forName: AVAudioSession.mediaServicesWereResetNotification, object: session, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.interrupt?() }
        })
    }

    private func suspend() {
        if owner == .meeting { suspended = resumeMeeting }
        interrupt?()
    }

    private func resumeIfAllowed(_ allowed: Bool) {
        let resume = suspended
        suspended = nil
        if allowed, !OrbitOff.isOff { resume?() }
    }

    func cancelResume() { suspended = nil }

    func turnOff() {
        cancelResume()
        interrupt?()
    }

    func begin(_ use: Use, resume: (() -> Void)? = nil, interrupted: @escaping () -> Void) throws {
        if use == .call { suspend() }
        if let owner { throw APIError(message: "Stop \(owner.rawValue) first.", kind: .badAnswer) }
        guard !OrbitOff.isOff else { throw APIError(message: OrbitOff.message, kind: .badAnswer) }
        switch use {
        case .call:
            do { try session.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetoothHFP]) }
            catch { resumeIfAllowed(true); throw error }
        case .microphone: try session.setCategory(.playAndRecord, mode: .voiceChat, options: [.allowBluetoothHFP, .defaultToSpeaker])
        case .meeting: try session.setCategory(.record, mode: .default, options: [.allowBluetoothHFP])
        case .listen: try session.setCategory(.playback, mode: .moviePlayback)
        case .picture: try session.setCategory(.playback, mode: .moviePlayback, options: [.mixWithOthers])
        }
        if use != .call { try session.setActive(true) }
        if use == .meeting { cancelResume() }
        resumeMeeting = resume
        owner = use
        interrupt = interrupted
    }

    func end(_ use: Use) {
        guard owner == use else { return }
        owner = nil
        interrupt = nil
        resumeMeeting = nil
        if use == .call {
            if !callHasAudio { resumeIfAllowed(true) }
        } else {
            try? session.setActive(false, options: .notifyOthersOnDeactivation)
        }
    }

    /// The End action and CallKit's audio handback can arrive in either order.
    func callAudio(active: Bool) {
        callHasAudio = active
        if !active, owner != .call { resumeIfAllowed(true) }
    }

    static func permission() async -> Bool {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: return true
        case .denied: return false
        default: return await AVAudioApplication.requestRecordPermission()
        }
    }
}
