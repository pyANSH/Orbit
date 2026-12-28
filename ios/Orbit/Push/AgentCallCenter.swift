// SPDX-License-Identifier: GPL-3.0-or-later
import AVFAudio
import CallKit
import PushKit
import SwiftUI
import UIKit
import UserNotifications

/// An agent's call on a closed iPhone (docs/PROTOCOL.md 44.7): the relay's VoIP push starts Orbithread, which opens the
/// box, rings through CallKit and, once answered, speaks the question; the answer is given on the question's screen.
/// Off by default, under Notifications while closed. Without it (or in China, or in a build without the background
/// mode) the relay sends calls as time-sensitive notifications.
///
/// Apple's rule: every VoIP push is reported to CallKit at once, or iOS stops delivering them. So a push that doesn't
/// open, came twice or came while Orbithread is off still shows as a call for a moment and ends by itself.
@MainActor
final class AgentCallCenter: NSObject, ObservableObject {
    static let shared = AgentCallCenter()

    private static let onKey = "push.calls"
    private let defaults = UserDefaults.standard
    @Published private(set) var on: Bool
    /// PushKit's token while calls are on.
    private(set) var token: String?
    private var registry: PKPushRegistry?
    private var provider: CXProvider?
    private let voice = AVSpeechSynthesizer()

    private struct Live {
        var uuid: UUID
        var call: AgentCall
        var message: PushMessage
        /// The sealed box, for the missed call's notification: its buttons open it again.
        var box: [String: Any]
        var answered = false
        var tasks: [Task<Void, Never>] = []
    }
    private var live: Live?

    override init() {
        on = UserDefaults.standard.bool(forKey: Self.onKey)
        super.init()
    }

    /// Why this iPhone can't take calls; nil when it can.
    static var unavailable: String? {
        let modes = Bundle.main.object(forInfoDictionaryKey: "UIBackgroundModes") as? [String] ?? []
        guard modes.contains("voip") else { return "This build of Orbithread can’t ring like a phone call. Calls come as notifications." }
        guard AgentCalls.callKitAllowed(region: Locale.current.region?.identifier) else {
            return "Apple doesn’t allow this in China. Calls come as notifications."
        }
        return nil
    }

    /// A question of PC `pc` is ringing or being spoken here.
    func has(pc: String, id: String) -> Bool { live?.call.pc == pc && live?.call.id == id }

    // MARK: switching

    func set(_ on: Bool) async {
        self.on = on
        defaults.set(on, forKey: Self.onKey)
        if on { start() } else { stop() }
        await PushCenter.shared.sync(force: true)
    }

    /// At launch and when push or calls are turned on. iOS starts a closed app for a VoIP push and expects the
    /// registry to be there right away.
    func start() {
        guard on, PushCenter.shared.on, Self.unavailable == nil, registry == nil else { return }
        let c = CXProviderConfiguration()
        c.supportsVideo = false
        c.maximumCallGroups = 1
        c.maximumCallsPerCallGroup = 1
        c.supportedHandleTypes = [.generic]
        c.includesCallsInRecents = false // an agent can't be called back
        let p = CXProvider(configuration: c)
        p.setDelegate(self, queue: .main)
        provider = p
        let r = PKPushRegistry(queue: .main)
        r.delegate = self
        r.desiredPushTypes = [.voIP]
        registry = r
        if let t = r.pushToken(for: .voIP) { token = Self.hex(t) }
    }

    func stop() {
        finish(.remoteEnded)
        registry?.desiredPushTypes = []
        registry?.delegate = nil
        registry = nil
        provider?.invalidate()
        provider = nil
        token = nil
    }

    fileprivate static func hex(_ d: Data) -> String { d.map { String(format: "%02x", $0) }.joined() }

    fileprivate func got(_ t: String?) {
        guard registry != nil, token != t else { return }
        token = t
        Task { await PushCenter.shared.sync(force: false) }
    }

    // MARK: a call comes in

    fileprivate func incoming(_ info: [AnyHashable: Any], done: @escaping () -> Void) {
        guard let provider else { // turned off a moment ago
            done()
            return
        }
        let quiet = AppGroup.readSwitches() || !Features.isOn("agents")
        let m = quiet ? nil : PushBox.message(userInfo: info)
        let call = m.flatMap(AgentCall.init(push:))
        let uuid = UUID()
        let u = CXCallUpdate()
        u.remoteHandle = CXHandle(type: .generic, value: call?.caller ?? "Orbithread")
        u.localizedCallerName = call.map { $0.pcName.isEmpty ? $0.caller : "\($0.caller) · \($0.pcName)" } ?? "Orbithread"
        u.hasVideo = false
        u.supportsHolding = false
        u.supportsGrouping = false
        u.supportsUngrouping = false
        u.supportsDTMF = false
        var box: [String: Any] = [:]
        box["o"] = info["o"]
        box["t"] = info["t"]
        let takes = call != nil && live == nil
        let again = call != nil && live?.call.key == call?.key // the same call came twice: it rings already
        if takes, let call, let m { live = Live(uuid: uuid, call: call, message: m, box: box) }
        provider.reportNewIncomingCall(with: uuid, update: u) { error in
            let refused = error != nil // Do Not Disturb, a Focus or a blocked caller
            Task { @MainActor in
                if refused || !takes {
                    if !refused { provider.reportCall(with: uuid, endedAt: nil, reason: .failed) }
                    if self.live?.uuid == uuid { self.live = nil }
                    // Not rung: the question still shows, without a sound.
                    if let m, call != nil, !again { self.notify(m, box: box) }
                } else {
                    self.watch(uuid)
                }
                done()
            }
        }
    }

    /// Ends the ring after 30 s, a call left open after 3 minutes, and either as soon as the PC says the question is
    /// answered or over (from another device, or here).
    private func watch(_ uuid: UUID) {
        guard live?.uuid == uuid, let call = live?.call else { return }
        PushCenter.shared.store?.callKitRings(call)
        let limit = Task { [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(AgentCalls.ringSeconds * 1e9))
            guard let self, !Task.isCancelled, let l = self.live, l.uuid == uuid else { return }
            if !l.answered {
                self.notify(l.message, box: l.box)
                self.finish(.unanswered)
                return
            }
            try? await Task.sleep(nanoseconds: UInt64((AgentCalls.longestCall - AgentCalls.ringSeconds) * 1e9))
            if !Task.isCancelled, self.live?.uuid == uuid { self.finish(.remoteEnded) }
        }
        let check = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: UInt64(AgentCalls.checkEvery * 1e9))
                guard let self, !Task.isCancelled, self.live?.uuid == uuid else { return }
                guard let c = await PushCenter.shared.reach(call.pc), let list = try? await c.agentMessages().messages,
                      !Task.isCancelled, self.live?.uuid == uuid else { continue }
                switch AgentCalls.end(list.first { $0.id == call.id }, now: Date()) {
                case .answered?: self.finish(.answeredElsewhere)
                case .over?, .missed?: self.finish(.remoteEnded)
                case nil: break
                }
            }
        }
        live?.tasks = [limit, check]
    }

    /// The question was answered or dismissed on this iPhone.
    func closed(pc: String, id: String) {
        if has(pc: pc, id: id) { finish(.remoteEnded) }
    }

    private func finish(_ reason: CXCallEndedReason) {
        guard let l = live else { return }
        provider?.reportCall(with: l.uuid, endedAt: nil, reason: reason)
        clear()
    }

    fileprivate func clear() {
        live?.tasks.forEach { $0.cancel() }
        live = nil
        PhoneAudio.shared.end(.call)
        voice.stopSpeaking(at: .immediate)
    }

    /// The missed call as a quiet notification with the question's answer buttons.
    private func notify(_ m: PushMessage, box: [String: Any]) {
        let c = UNMutableNotificationContent()
        guard PushNotification.apply(m, to: c), let p = PushContent.of(m) else { return }
        c.title = "Missed call from \(AgentCall(push: m)?.caller ?? "your AI agent")"
        c.sound = nil
        for (k, v) in box { c.userInfo[k] = v }
        PushNotification.register(p) {
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "call." + m.id, content: c, trigger: nil))
        }
    }

    // MARK: CallKit's buttons

    /// Answered: the question opens in Orbithread, and is spoken once CallKit hands over the sound.
    fileprivate func answer(_ uuid: UUID) -> Bool {
        guard live?.uuid == uuid, let call = live?.call else { return false }
        do { try PhoneAudio.shared.begin(.call) { [weak self] in self?.silence() } }
        catch { return false }
        live?.answered = true
        PushCenter.shared.open(pc: call.pc, id: call.id)
        return true
    }

    fileprivate func speak() {
        guard let l = live, l.answered else { return }
        let u = AVSpeechUtterance(string: AgentCalls.script(l.call))
        u.preUtteranceDelay = 0.5
        voice.speak(u)
    }

    fileprivate func silence() { voice.stopSpeaking(at: .immediate) }
}

// PushKit and CallKit were both given the main queue, so their calls are on the main actor already.

extension AgentCallCenter: PKPushRegistryDelegate {
    nonisolated func pushRegistry(_ registry: PKPushRegistry, didUpdate pushCredentials: PKPushCredentials, for type: PKPushType) {
        MainActor.assumeIsolated { got(Self.hex(pushCredentials.token)) }
    }

    nonisolated func pushRegistry(_ registry: PKPushRegistry, didInvalidatePushTokenFor type: PKPushType) {
        MainActor.assumeIsolated { got(nil) }
    }

    nonisolated func pushRegistry(_ registry: PKPushRegistry, didReceiveIncomingPushWith payload: PKPushPayload, for type: PKPushType,
                                  completion: @escaping () -> Void) {
        MainActor.assumeIsolated { incoming(payload.dictionaryPayload, done: completion) }
    }
}

extension AgentCallCenter: CXProviderDelegate {
    nonisolated func providerDidReset(_ provider: CXProvider) {
        MainActor.assumeIsolated { clear(); PhoneAudio.shared.callAudio(active: false) }
    }

    nonisolated func provider(_ provider: CXProvider, perform action: CXAnswerCallAction) {
        MainActor.assumeIsolated { if answer(action.callUUID) { action.fulfill() } else { action.fail() } }
    }

    /// Declined or hung up: the question stays open, in Orbithread and on the PC.
    nonisolated func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
        MainActor.assumeIsolated { clear() }
        action.fulfill()
    }

    nonisolated func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) {
        MainActor.assumeIsolated { PhoneAudio.shared.callAudio(active: true); speak() }
    }

    nonisolated func provider(_ provider: CXProvider, didDeactivate audioSession: AVAudioSession) {
        MainActor.assumeIsolated { silence(); PhoneAudio.shared.callAudio(active: false) }
    }
}

/// An agent calls while Orbithread is open (no push needed): it rings here for up to 30 s, then the question waits in
/// the inbox.
struct AgentRingView: View {
    let item: AgentItem
    let answer: () -> Void
    let later: () -> Void

    var body: some View {
        VStack(spacing: 24) {
            Spacer()
            Image(systemName: "phone.arrow.down.left.fill")
                .font(.system(size: 64))
                .foregroundStyle(.green)
                .accessibilityHidden(true)
            Text("\(item.msg.agent?.isEmpty == false ? item.msg.agent! : "Your AI agent") is calling")
                .font(.title2.weight(.semibold))
                .multilineTextAlignment(.center)
            VStack(spacing: 8) {
                Text(item.msg.title ?? "A question for you").font(.headline).multilineTextAlignment(.center)
                if let why = item.msg.callReason, !why.isEmpty {
                    Text(why).font(.callout).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                Text("on \(item.agentName)").font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            Button(action: answer) { Text("Open the question") }
                .buttonStyle(.primary)
            Button(action: later) { Text("Not now").frame(maxWidth: .infinity) }
                .buttonStyle(.bordered)
                .controlSize(.large)
        }
        .padding(32)
        .task {
            let end = Date().addingTimeInterval(AgentCalls.ringSeconds)
            while !Task.isCancelled, Date() < end {
                Ringer.play() // follows the ring / silent switch
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
            if !Task.isCancelled { later() }
        }
    }
}
