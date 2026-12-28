// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

struct MeetingFiles {
    let root: URL

    func folder(_ job: PhoneMeeting) -> URL { root.appendingPathComponent(job.id, isDirectory: true) }

    func create(_ job: PhoneMeeting) throws {
        try FileManager.default.createDirectory(at: folder(job), withIntermediateDirectories: true)
        #if os(iOS)
        var directory = folder(job)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try directory.setResourceValues(values)
        #endif
        try save(job)
    }

    func save(_ job: PhoneMeeting) throws {
        try JSONEncoder().encode(job).write(to: folder(job).appendingPathComponent("job.json"), options: .atomic)
    }

    /// A crash after saving the receipt but before removing the media is safe to clean up at launch.
    func clearConfirmed(_ job: PhoneMeeting) {
        guard job.receipt != nil else { return }
        for name in job.names { try? FileManager.default.removeItem(at: folder(job).appendingPathComponent(name)) }
    }

    func recover(_ job: inout PhoneMeeting, keepLocal: Bool = false) throws {
        let duration = try MeetingAudio.repair(folder(job).appendingPathComponent(PhoneMeeting.audio))
        job.finish(milliseconds: duration)
        if keepLocal { job.keepOnPhone() }
        try save(job)
    }

    func load() throws -> (jobs: [PhoneMeeting], unreadable: Int) {
        let manager = FileManager.default
        guard manager.fileExists(atPath: root.path) else { return ([], 0) }
        var jobs: [PhoneMeeting] = []
        var unreadable = 0
        for url in try manager.contentsOfDirectory(at: root, includingPropertiesForKeys: nil, options: .skipsHiddenFiles) {
            do {
                let data = try Data(contentsOf: url.appendingPathComponent("job.json"))
                var job = try JSONDecoder().decode(PhoneMeeting.self, from: data)
                guard job.id == url.lastPathComponent else { unreadable += 1; continue }
                if job.state == .recording {
                    do { try recover(&job) }
                    catch { job.state = .failed; job.error = error.localizedDescription }
                }
                clearConfirmed(job)
                jobs.append(job)
            } catch { unreadable += 1 }
        }
        return (jobs.sorted { $0.started > $1.started }, unreadable)
    }
}
