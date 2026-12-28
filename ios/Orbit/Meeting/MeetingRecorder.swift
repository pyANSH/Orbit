// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI
import UserNotifications

/// File writes and fsync run off the audio thread. Marks and pauses use the sample count, never wall time.
private final class RecordingSink: @unchecked Sendable {
    private let queue = DispatchQueue(label: "dev.orbit.meeting")
    private let audio: MeetingAudio
    private let directory: URL
    private var failed = false
    private var closed = false
    var onFailure: (@MainActor (Error) -> Void)?

    static func available(_ directory: URL) -> Int? {
        try? directory.resourceValues(forKeys: [.volumeAvailableCapacityKey]).volumeAvailableCapacity
    }

    init(directory: URL) throws {
        self.directory = directory
        audio = try MeetingAudio(directory.appendingPathComponent(PhoneMeeting.audio))
    }

    func write(_ data: Data) {
        queue.async { [self] in
            guard !failed, !closed else { return }
            do { try audio.append(data) { Self.available(directory) } }
            catch {
                failed = true
                Task { @MainActor in self.onFailure?(error) }
            }
        }
    }

    var elapsed: Int { queue.sync { audio.milliseconds } }

    func close() throws {
        try queue.sync {
            closed = true
            try audio.close()
        }
    }
}

@MainActor
final class MeetingRecorder: ObservableObject {
    @Published private(set) var job: PhoneMeeting?
    @Published private(set) var paused = false
    @Published private(set) var starting = false
    @Published var problem: String?
    @Published var showingControls = false
    private var unexpectedPause = false
    private var alert: Task<Void, Never>?
    private let alertID = "meeting-paused"
    private var input: PhoneInput?
    private var sink: RecordingSink?
    private var queue: MeetingQueue?
    var elapsed: Int { sink?.elapsed ?? 0 }

    func start(_ pc: PairedAgent, device: String, title: String, routine: String, queue: MeetingQueue) async {
        guard !starting, job == nil else { return }
        starting = true
        defer { starting = false }
        guard await PhoneAudio.permission() else {
            problem = "Allow the microphone for Orbithread in iPhone Settings."
            return
        }
        guard !Task.isCancelled, starting, MeetingQueue.enabled, UIApplication.shared.applicationState == .active else { return }
        self.queue = queue
        let new = PhoneMeeting(pc: pc.id, pcName: pc.name, device: device, title: title.trimmingCharacters(in: .whitespacesAndNewlines),
                               routine: routine, started: Int(Date().timeIntervalSince1970 * 1000))
        let directory = queue.files.folder(new)
        do {
            if let free = RecordingSink.available(URL.documentsDirectory), free < MeetingAudio.reserve { throw MeetingAudio.Failure.full }
            try queue.files.create(new)
            let writer = try RecordingSink(directory: directory)
            sink = writer
            writer.onFailure = { [weak self, weak writer] error in
                guard let self, self.sink === writer else { return }
                self.stop()
                queue.problem = error.localizedDescription
            }
            try capture()
            job = new
        } catch {
            // No input tap started successfully, so this attempt contains no recording.
            try? sink?.close()
            sink = nil
            try? FileManager.default.removeItem(at: directory)
            problem = error.localizedDescription
        }
    }

    private func capture() throws {
        guard let sink, MeetingQueue.enabled else { return }
        let mic = PhoneInput()
        let interruption = { [weak self, weak mic] in
            guard let self, let mic, self.input === mic else { return }
            self.pause(interrupted: true)
        }
        try PhoneAudio.shared.begin(.meeting, resume: { [weak self] in self?.resume() }, interrupted: interruption)
        mic.interrupted = interruption
        mic.receive = { data, _ in sink.write(data) }
        do { try mic.start() }
        catch {
            mic.stop()
            PhoneAudio.shared.end(.meeting)
            throw error
        }
        input = mic
        unexpectedPause = false
        clearAlert()
        problem = nil
        paused = false
    }

    func pause(interrupted: Bool = false) {
        guard input != nil else { return }
        stopInput()
        unexpectedPause = interrupted
        mark(interrupted ? "Recording interrupted" : "Recording paused")
        if interrupted {
            problem = "Recording paused. Check the microphone before you resume."
            notifyIfAway()
        }
    }

    private func stopInput() {
        guard let input else { return }
        self.input = nil
        input.stop()
        PhoneAudio.shared.end(.meeting)
        paused = true
    }

    func resume() {
        guard paused, job != nil, MeetingQueue.enabled else { return }
        do { try capture() } catch {
            problem = error.localizedDescription
            notifyIfAway()
        }
    }

    private func clearAlert() {
        alert?.cancel()
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [alertID])
        center.removeDeliveredNotifications(withIdentifiers: [alertID])
    }

    func notifyIfAway() {
        guard paused, job != nil, unexpectedPause, MeetingQueue.enabled,
              UIApplication.shared.applicationState != .active else { return }
        alert?.cancel()
        alert = Task {
            let center = UNUserNotificationCenter.current()
            let status = await center.notificationSettings().authorizationStatus
            guard [.authorized, .provisional, .ephemeral].contains(status), !Task.isCancelled, paused,
                  job != nil, MeetingQueue.enabled, UIApplication.shared.applicationState != .active else { return }
            let content = UNMutableNotificationContent()
            content.title = "Recording paused"
            content.body = "Open Orbithread to check your meeting recording."
            content.sound = .default
            // Let the system deliver even if iOS suspends the app after the input stops.
            let trigger = UNTimeIntervalNotificationTrigger(timeInterval: 4, repeats: false)
            try? await center.add(UNNotificationRequest(identifier: alertID, content: content, trigger: trigger))
        }
    }

    func mark(_ note: String) {
        guard var updated = job, updated.marks.count < 200 else { return }
        updated.marks.append(.init(at: elapsed, note: String(note.unicodeScalars.prefix(500))))
        save(updated)
    }

    func photo(_ image: UIImage, at: Int) {
        guard var updated = job, let queue, updated.photoTimes.count < 2000,
              let jpeg = image.jpegData(compressionQuality: 0.8) else { problem = "Couldn't save this photo."; return }
        let url = queue.files.folder(updated).appendingPathComponent(PhoneMeeting.photo(updated.photoTimes.count))
        do {
            try jpeg.write(to: url, options: .atomic)
            updated.photoTimes.append(at)
            save(updated)
        } catch { problem = error.localizedDescription }
    }

    private func save(_ updated: PhoneMeeting) {
        do { try queue?.files.save(updated); job = updated; problem = nil }
        catch { problem = error.localizedDescription }
    }

    func cancelStart() { if starting { starting = false } }

    func stop(keepLocal: Bool = false) {
        cancelStart()
        if showingControls { showingControls = false }
        guard var finished = job, let queue, let sink else { return }
        PhoneAudio.shared.cancelResume()
        clearAlert()
        stopInput()
        job = nil
        problem = nil
        self.sink = nil
        do {
            try sink.close()
            try queue.files.recover(&finished, keepLocal: keepLocal)
        } catch {
            finished.state = .failed
            finished.error = error.localizedDescription
        }
        queue.enqueue(finished)
    }
}
