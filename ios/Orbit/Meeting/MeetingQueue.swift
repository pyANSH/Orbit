// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

@MainActor
final class MeetingQueue: ObservableObject {
    @Published private(set) var jobs: [PhoneMeeting] = []
    @Published private(set) var sending: String?
    @Published private(set) var progress: Double = 0
    @Published var problem: String?
    let files = MeetingFiles(root: URL.applicationSupportDirectory.appendingPathComponent("PhoneMeetings"))
    private weak var store: Store?
    private var worker: Task<Void, Never>?
    private var wake: Task<Void, Never>?
    private var background: UIBackgroundTaskIdentifier = .invalid
    private var active = false
    private var loaded = false

    init() {
        Features.changed.append { [weak self] id in
            guard id == "meetings" || id == "notes" else { return }
            Task { @MainActor in
                guard let self, let store = self.store else { return }
                self.configure(store, active: UIApplication.shared.applicationState == .active)
            }
        }
    }

    static var enabled: Bool {
        !OrbitOff.isOff && Features.isOn("meetings") && Features.isOn("notes")
    }

    func configure(_ store: Store, active: Bool) {
        self.store = store
        let foreground = active && !self.active
        self.active = active && Self.enabled
        wake?.cancel()
        wake = nil
        if !Self.enabled {
            worker?.cancel()
            endBackground()
            return
        }
        if active {
            endBackground()
            if !loaded {
                do {
                    let result = try files.load()
                    jobs = result.jobs
                    if result.unreadable > 0 { problem = "Some recordings couldn't be opened. Their files are still on this iPhone." }
                    loaded = true
                } catch { problem = error.localizedDescription }
            }
            if foreground { reconnected(nil) } else { start() }
        } else if worker != nil, background == .invalid {
            background = UIApplication.shared.beginBackgroundTask(withName: "Send meeting") { [weak self] in
                Task { @MainActor in
                    self?.worker?.cancel()
                    self?.endBackground()
                }
            }
        }
    }

    func reconnected(_ pcIDs: Set<String>?) {
        guard active, Self.enabled else { return }
        let now = Date()
        for index in jobs.indices where jobs[index].next > now {
            jobs[index].reconnected(pcIDs: pcIDs, now: now)
        }
        start()
    }

    private func endBackground() {
        if background != .invalid { UIApplication.shared.endBackgroundTask(background); background = .invalid }
    }

    func enqueue(_ job: PhoneMeeting) {
        jobs.insert(job, at: 0)
        start()
    }

    func retry(_ original: PhoneMeeting, withoutRoutine: Bool = false) {
        guard sending != original.id, var job = jobs.first(where: { $0.id == original.id }) else { return }
        do {
            if job.duration == 0 { try files.recover(&job) }
            if withoutRoutine { job.routine = "" }
            job.retry()
            try save(job)
            start()
        } catch { problem = error.localizedDescription }
    }

    func delete(_ job: PhoneMeeting) {
        guard sending != job.id else { problem = "This recording is sending. Try again when it finishes."; return }
        do {
            try FileManager.default.removeItem(at: files.folder(job))
            jobs.removeAll { $0.id == job.id }
            start()
        } catch { problem = error.localizedDescription }
    }

    private func save(_ job: PhoneMeeting) throws {
        try files.save(job)
        if let index = jobs.firstIndex(where: { $0.id == job.id }) { jobs[index] = job }
    }

    private func start() {
        guard worker == nil, active, Self.enabled else { return }
        wake?.cancel()
        wake = nil
        guard jobs.contains(where: { $0.due(.now) }) else {
            guard let next = jobs.filter(\.scheduled).map(\.next).min() else { return }
            wake = Task { [weak self] in
                try? await Task.sleep(for: .seconds(max(0, next.timeIntervalSinceNow)))
                if !Task.isCancelled { self?.start() }
            }
            return
        }
        worker = Task {
            defer {
                sending = nil
                worker = nil
                endBackground()
                start()
            }
            while !Task.isCancelled, Self.enabled, let job = jobs.first(where: { $0.due(.now) }) {
                sending = job.id
                progress = 0
                await send(job)
            }
        }
    }

    private func send(_ original: PhoneMeeting) async {
        var job = original
        do {
            guard let store, let agent = store.agent(job.pc) else {
                throw APIError(message: "Pair \(job.pcName) again, then retry.", kind: .badAddress)
            }
            let client = store.client(agent)
            if let id = job.receipt {
                job.update(try await client.phoneMeeting(id), now: .now)
                try save(job)
                return
            }
            let sender = FileSender(client: client, pcId: job.pc, pcName: job.pcName, phoneId: store.phoneId)
            while let name = job.pending {
                try Task.checkCancellation()
                let url = files.folder(job).appendingPathComponent(name)
                let size = try FileSender.size(of: url)
                let upload: UploadSession
                if let id = job.upload {
                    upload = try await client.uploadStatus(id)
                } else {
                    upload = try await client.forPrompt.createUpload(name: name, size: size, to: job.pc)
                    job.upload = upload.uploadId
                    try save(job)
                }
                guard upload.size == size, (0...size).contains(upload.offset) else { throw FileSendError.changed(name) }
                let sent = job.files.count, count = job.names.count
                let result = try await sender.sendParts(upload, url, name: name, size: size) { [weak self] offset in
                    let fraction = (Double(sent) + Double(offset) / Double(max(1, size))) / Double(count)
                    Task { @MainActor in
                        if self?.sending == original.id { self?.progress = fraction }
                    }
                }
                job.files[name] = result.fileId
                job.upload = nil
                try save(job)
            }
            try Task.checkCancellation()
            guard let body = job.submission else { throw MeetingAudio.Failure.empty }
            job.accepted(try await client.submitMeeting(body))
            try save(job)
            files.clearConfirmed(job)
        } catch {
            if Task.isCancelled { return }
            job.failed(error, now: .now)
            do { try save(job) } catch {
                problem = "Couldn't save upload progress. Free up space on this iPhone and retry."
                if let i = jobs.firstIndex(where: { $0.id == job.id }) {
                    jobs[i].state = .failed
                    jobs[i].error = problem
                }
            }
        }
    }
}

struct MeetingLifecycle: ViewModifier {
    @EnvironmentObject var store: Store
    @Environment(\.scenePhase) private var phase
    @StateObject private var queue = MeetingQueue()
    @StateObject private var recorder = MeetingRecorder()

    func body(content: Content) -> some View {
        let enabled = !store.orbitOff && MeetingQueue.enabled
        let online = Set(store.devices.filter(\.isOnline).map(\.id))
        content
            .safeAreaInset(edge: .top, spacing: 0) {
                if enabled && recorder.job != nil {
                    Button { recorder.showingControls = true } label: {
                        RecordingTime(recorder: recorder)
                            .font(.headline.monospacedDigit())
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .contentShape(Rectangle())
                    }
                    .accessibilityHint("Opens recording controls")
                    .background(.bar)
                }
            }
            .modifier(RecordingControls(onDevice: false))
            .environmentObject(queue)
            .environmentObject(recorder)
            .onReceive(store.$orbitOff.removeDuplicates()) { off in
                if off {
                    queue.configure(store, active: false)
                    recorder.stop(keepLocal: true)
                    PhoneAudio.shared.turnOff()
                }
            }
            .onChange(of: enabled, initial: true) { _, enabled in
                queue.configure(store, active: phase == .active)
                if !enabled { recorder.stop(keepLocal: true) }
            }
            .onChange(of: online) { previous, current in
                let gained = current.subtracting(previous)
                if !gained.isEmpty { queue.reconnected(gained) }
            }
            .onChange(of: phase) { _, phase in
                if phase != .inactive { queue.configure(store, active: phase == .active) }
                if phase == .background { recorder.notifyIfAway() }
            }
    }
}

/// A PC's controls already occupy the sheet presenter, so open over them when that page is up.
struct RecordingControls: ViewModifier {
    @Environment(AppRouter.self) private var router
    @EnvironmentObject private var recorder: MeetingRecorder
    let onDevice: Bool

    func body(content: Content) -> some View {
        content.sheet(isPresented: Binding(
            get: { router.showsControls == onDevice && recorder.showingControls },
            set: { recorder.showingControls = $0 }
        )) { MeetingRecordView() }
    }
}
