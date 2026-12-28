// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct PhoneRoutine: Decodable, Identifiable {
    let id: String
    let name: String?
    let when: String?
}

struct PhoneMeetingStatus: Decodable {
    let state: String
    var title: String?
    var notes: Bool?
    var error: String?
}

/// The manifest stays next to the sound until the PC confirms the entire meeting (PROTOCOL 66.7).
struct PhoneMeeting: Codable, Identifiable {
    struct Mark: Codable { let at: Int; let note: String }
    struct Photo: Codable { let at: Int; let fileId: String }
    struct Submission: Encodable {
        let client, title, kind, routine, device, audio, camera: String
        let started, duration: Int
        let photos: [Photo]
        let marks: [Mark]
    }

    enum State: String, Codable { case recording, queued, waiting, reading, writing, done, failed }
    var id = UUID().uuidString
    let pc, pcName, device: String
    var title, routine: String
    let started: Int
    var duration = 0
    var marks: [Mark] = []
    var photoTimes: [Int] = []
    var state = State.recording
    var files: [String: String] = [:]
    var upload: String?
    var receipt: String?
    var notes: Bool?
    var error: String?
    var tries = 0
    var next = Date.distantPast

    static let audio = "audio.wav"
    static func photo(_ index: Int) -> String { "photo-\(index).jpg" }
    var names: [String] { [Self.audio] + photoTimes.indices.map(Self.photo) }
    var pending: String? { names.first { files[$0] == nil } }
    var label: String { title.isEmpty ? "Meeting" : title }
    var routineMissing: Bool { !routine.isEmpty && error?.localizedCaseInsensitiveContains("no such routine") == true }
    var status: String {
        if let error { return error }
        switch state {
        case .recording: return "Recording"
        case .queued: return "Waiting to send to \(pcName)"
        case .waiting: return "Waiting for \(pcName) to come online"
        case .reading: return "Reading on \(pcName)"
        case .writing: return "Writing notes on \(pcName)"
        case .done:
            guard let notes else { return "Recording read on \(pcName)" }
            return notes ? "Notes ready on \(pcName)" : "Too little speech for notes on \(pcName)"
        case .failed: return "Couldn't send to \(pcName)"
        }
    }

    mutating func finish(milliseconds: Int) {
        duration = milliseconds
        state = .queued
        marks = marks.map { Mark(at: min($0.at, duration), note: $0.note) }
        photoTimes = photoTimes.map { min($0, duration) }
    }

    var submission: Submission? {
        guard duration > 0, receipt == nil, let audio = files[Self.audio], pending == nil else { return nil }
        let photos = photoTimes.enumerated().map { Photo(at: $1, fileId: files[Self.photo($0)]!) }
        return Submission(client: id, title: title, kind: "meeting", routine: routine, device: device,
                          audio: audio, camera: photos.isEmpty ? "off" : "photos", started: started,
                          duration: duration, photos: photos, marks: marks)
    }

    mutating func accepted(_ id: String) {
        receipt = id
        files = [:]
        marks = []
        routine = ""
        upload = nil
        state = .reading
        tries = 0
        error = nil
        next = .distantPast
    }

    mutating func update(_ result: PhoneMeetingStatus, now: Date) {
        error = nil
        tries = 0
        next = now.addingTimeInterval(10)
        if let name = result.title, !name.isEmpty { title = name }
        switch result.state {
        case "done": state = .done; notes = result.notes
        case "failed": state = .failed; error = result.error ?? "Choose Read again on \(pcName)."
        case "writing": state = .writing
        default: state = .reading
        }
    }

    var scheduled: Bool { [.queued, .waiting, .reading, .writing].contains(state) }

    func due(_ now: Date) -> Bool { scheduled && next <= now }

    /// A foreground transition or the destination coming online ends an offline backoff.
    /// Leave refusals, retained recordings, other PCs and ordinary status polling alone.
    mutating func reconnected(pcIDs: Set<String>?, now: Date) {
        guard state == .waiting || (state == .reading && tries > 0),
              pcIDs?.contains(pc) != false else { return }
        next = now
    }

    mutating func keepOnPhone() {
        state = .failed
        error = "Saved on this iPhone. Tap Retry to send to \(pcName)."
    }

    mutating func retry() {
        guard duration > 0 else { return }
        state = receipt == nil ? .queued : .reading
        next = .distantPast
        error = nil
        tries = 0
    }

    mutating func failed(_ cause: Error, now: Date) {
        let api = cause as? APIError
        let code = api?.status ?? 0
        let message = cause.localizedDescription
        let text = message.lowercased()
        tries += 1
        next = now.addingTimeInterval(min(1800, 30 * pow(2, Double(min(tries - 1, 6)))))
        state = .failed
        error = message
        if code == 404 && receipt == nil && text.contains("upload it first") {
            files.removeAll()
            upload = nil
            state = .waiting
        } else if upload != nil && (code == 404 || code == 422) {
            upload = nil
            state = .waiting
        } else if code == 404 && receipt == nil {
            error = "Update Orbithread on \(pcName) to send recordings."
        } else if api?.kind == .unreachable || api?.kind == .dropped || api?.kind == .tailscaleOff ||
                    [408, 409, 429].contains(code) || (code >= 500 && code != 507) ||
                    (code == 403 && (text.contains(" is paused on ") || text.contains(" is off on "))) {
            state = receipt == nil ? .waiting : .reading
            error = code == 0 ? nil : message
        } else if code == 403 {
            error = text.contains("module off") ? "Turn on Meetings on \(pcName)." : "Allow Files for this iPhone on \(pcName)."
        }
    }
}

extension AgentClient {
    func phoneRoutines() async throws -> [PhoneRoutine] {
        struct Reply: Decodable { let routines: Lenient<PhoneRoutine>? }
        let reply: Reply = try await send("GET", "/api/meeting/phone/routines")
        return reply.routines?.items ?? []
    }

    func submitMeeting(_ body: PhoneMeeting.Submission) async throws -> String {
        struct Reply: Decodable { let id: String }
        let reply: Reply = try await forPrompt.send("POST", "/api/meeting/phone", body: body, retry: true)
        guard !reply.id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            throw APIError(message: "The PC didn't confirm the recording.", kind: .badAnswer)
        }
        return reply.id
    }

    func phoneMeeting(_ id: String) async throws -> PhoneMeetingStatus {
        try await send("GET", "/api/meeting/phone/\(Self.segment(id))")
    }
}
