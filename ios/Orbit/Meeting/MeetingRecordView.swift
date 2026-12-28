// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import SwiftUI

struct MeetingRecordView: View {
    @EnvironmentObject private var queue: MeetingQueue
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var recorder: MeetingRecorder
    @AppStorage("meetingPC") private var pcID = ""
    @State private var title = ""
    @State private var routine = ""
    @State private var routines: [PhoneRoutine] = []
    @State private var loading = false
    @State private var refusal: String?
    @State private var old = false
    @State private var refresh = 0
    @State private var note = ""
    @State private var camera = false
    @State private var photoAt = 0

    private var pc: PairedAgent? { store.agent(pcID) ?? store.agents.first }

    var body: some View {
        NavigationStack {
            Form {
                if let job = recorder.job { recording(job) } else { setup.disabled(recorder.starting) }
                if let message = recorder.problem { Text(message).foregroundStyle(.secondary) }
            }
            .navigationTitle(recorder.job?.label ?? "Record a meeting")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                Button(recorder.job == nil ? "Cancel" : "Close") {
                    recorder.cancelStart()
                    dismiss()
                }
            }
        }
        .interactiveDismissDisabled(recorder.starting)
        .onDisappear { recorder.cancelStart() }
        .onChange(of: recorder.job?.id) { previous, now in
            if previous != nil && now == nil { camera = false; dismiss() }
        }
        .fullScreenCover(isPresented: $camera) {
            MeetingCamera { image in
                if let image { recorder.photo(image, at: photoAt) }
                camera = false
            }.ignoresSafeArea()
        }
    }

    @ViewBuilder private var setup: some View {
        Section {
            TextField("Title (optional)", text: $title)
            Picker("Process on", selection: Binding(get: { pc?.id ?? "" }, set: { pcID = $0; routine = "" })) {
                ForEach(store.agents) { Text($0.name).tag($0.id) }
            }
            if loading { ProgressView("Getting routines…") }
            else if let refusal {
                Text(refusal)
                Button("Try again") { refresh += 1 }
            } else {
                Picker("Routine", selection: $routine) {
                    Text("None").tag("")
                    ForEach(routines) { Text($0.name ?? $0.id).tag($0.id) }
                }
            }
        } footer: {
            Text("Recording continues when you leave Orbithread. When you stop, this iPhone sends the audio, marks and photos to your PC for notes.")
        }
        .task(id: "\(pc?.id ?? "")/\(refresh)") { await fetch() }
        Button("Start recording", systemImage: "record.circle") {
            guard let pc else { return }
            Task { await recorder.start(pc, device: store.phoneName, title: title, routine: routine, queue: queue) }
        }.disabled(pc == nil || old)
    }

    private func fetch() async {
        guard let pc else { return }
        routine = ""
        loading = true
        refusal = nil
        old = false
        do {
            let result = try await store.client(pc).phoneRoutines()
            guard !Task.isCancelled else { return }
            routines = result
        } catch {
            guard !Task.isCancelled else { return }
            old = (error as? APIError)?.status == 404
            refusal = old ? "Update Orbithread on \(pc.name) to send recordings." :
                "Couldn't get routines. \(error.localizedDescription) You can still record and send later."
        }
        loading = false
    }

    @ViewBuilder private func recording(_ job: PhoneMeeting) -> some View {
        Section {
            RecordingTime(recorder: recorder).font(.title2.monospacedDigit())
            Button(recorder.paused ? "Resume" : "Pause", systemImage: recorder.paused ? "play" : "pause") {
                if recorder.paused { recorder.resume() } else { recorder.pause() }
            }
            Button("Stop and send to \(job.pcName)", systemImage: "stop.fill", role: .destructive) { recorder.stop() }
        }
        Section {
            TextField("Note for this moment (optional)", text: $note)
            Button("Mark this moment", systemImage: "bookmark") {
                recorder.mark(note)
                if recorder.problem == nil { note = "" }
            }.disabled(job.marks.count >= 200)
            Button("Take a photo", systemImage: "camera") {
                Task {
                    guard UIImagePickerController.isSourceTypeAvailable(.camera),
                          await AVCaptureDevice.requestAccess(for: .video) else {
                        recorder.problem = "Allow camera access for Orbithread in iPhone Settings."
                        return
                    }
                    guard recorder.job != nil else { return }
                    photoAt = recorder.elapsed
                    camera = true
                }
            }.disabled(job.photoTimes.count >= 2000)
        } footer: {
            Text("Marks saved: \(job.marks.count). Photos saved: \(job.photoTimes.count).")
        }
    }
}

private struct MeetingCamera: UIViewControllerRepresentable {
    let finish: (UIImage?) -> Void
    func makeCoordinator() -> Coordinator { Coordinator(finish) }
    func makeUIViewController(context: Context) -> UIImagePickerController {
        let picker = UIImagePickerController()
        picker.sourceType = .camera
        picker.delegate = context.coordinator
        return picker
    }
    func updateUIViewController(_ picker: UIImagePickerController, context: Context) {}

    final class Coordinator: NSObject, UINavigationControllerDelegate, UIImagePickerControllerDelegate {
        let finish: (UIImage?) -> Void
        init(_ finish: @escaping (UIImage?) -> Void) { self.finish = finish }
        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) { finish(nil) }
        func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
            finish(info[.originalImage] as? UIImage)
        }
    }
}


struct RecordingTime: View {
    @ObservedObject var recorder: MeetingRecorder

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { _ in
            let time = Duration.milliseconds(recorder.elapsed).formatted(.time(pattern: .hourMinuteSecond))
            Label("\(recorder.paused ? "Paused" : "Recording") \(time)", systemImage: recorder.paused ? "pause.circle" : "record.circle")
                .foregroundStyle(recorder.paused ? Color.primary : .red)
        }
    }
}
