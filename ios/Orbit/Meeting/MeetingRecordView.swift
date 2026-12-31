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
                if let message = recorder.problem { NoticeRow(message).panelRow() }
            }
            .panelList()
            .scrollDismissesKeyboard(.interactively)
            .navigationTitle(recorder.job?.label ?? "Record a meeting")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                Button(recorder.job == nil ? "Cancel" : "Close") {
                    recorder.cancelStart()
                    dismiss()
                }
            }
        }
        .orbitControls()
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
            TextField("Meeting title", text: $title)
                .accessibilityLabel("Meeting title, optional")
            if pc == nil {
                NoticeRow("Pair a PC to process the recording.", icon: "desktopcomputer").panelRow()
            } else {
                Picker("Process on", selection: Binding(get: { pc?.id ?? "" }, set: { pcID = $0; routine = "" })) {
                    ForEach(store.agents) { Text($0.name).tag($0.id) }
                }
                if loading { WaitingRow("Getting routines…").panelRow() }
                else if let refusal {
                    NoticeRow(refusal).panelRow()
                    Button("Try again") { refresh += 1 }
                } else if !routines.isEmpty {
                    Picker("Routine", selection: $routine) {
                        Text("None").tag("")
                        ForEach(routines) { Text($0.name ?? $0.id).tag($0.id) }
                    }
                }
            }
        } footer: {
            if let pc {
                Text("Recording continues when you leave the app. When you stop, this iPhone sends the audio, marks and photos to \(pc.name) for notes.")
            }
        }
        .listRowBackground(Palette.surface)
        .task(id: "\(pc?.id ?? "")/\(refresh)") { await fetch() }
        Button {
            guard let pc else { return }
            Task { await recorder.start(pc, device: store.phoneName, title: title, routine: routine, queue: queue) }
        } label: {
            if recorder.starting { ProgressView().tint(Tokens.accentText).accessibilityLabel("Starting recording") }
            else { Label("Start recording", systemImage: "record.circle") }
        }
        .buttonStyle(.primary)
        .disabled(pc == nil || old)
        .listRowInsets(EdgeInsets())
        .listRowBackground(Color.clear)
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
            VStack(alignment: .leading, spacing: 12) {
                RecordingTime(recorder: recorder, expanded: true)
                Button(recorder.paused ? "Resume recording" : "Pause recording", systemImage: recorder.paused ? "play.fill" : "pause.fill") {
                    if recorder.paused { recorder.resume() } else { recorder.pause() }
                }
                .buttonStyle(PillButtonStyle())
            }
            .padding(Metrics.margin)
            .panelRow()
        }
        Section {
            TextField("Optional note for this moment", text: $note, axis: .vertical)
                .lineLimit(1...4)
            let tooLong = note.unicodeScalars.count > 500
            if tooLong {
                Text("Shorten your note to 500 characters.").font(.subheadline).foregroundStyle(Palette.warn)
            }
            Button("Mark this moment", systemImage: "bookmark") {
                recorder.mark(note)
                if recorder.problem == nil { note = "" }
            }.disabled(job.marks.count >= 200 || tooLong)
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
            if !job.marks.isEmpty || !job.photoTimes.isEmpty {
                let marks = job.marks.count == 1 ? "1 mark" : "\(job.marks.count) marks"
                let photos = job.photoTimes.count == 1 ? "1 photo" : "\(job.photoTimes.count) photos"
                Text("Saved \(marks) and \(photos).")
                if job.marks.count >= 200 { Text("You've reached the limit of 200 marks.") }
                if job.photoTimes.count >= 2000 { Text("You've reached the limit of 2,000 photos.") }
            }
        }
        .listRowBackground(Palette.surface)
        Button("Stop and send to \(job.pcName)", systemImage: "stop.fill", role: .destructive) { recorder.stop() }
            .multilineTextAlignment(.center)
            .buttonStyle(.primaryStop)
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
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

    var expanded = false

    var body: some View {
        let layout = expanded ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout(spacing: 8))
        layout {
            Label(recorder.paused ? "Paused" : "Recording", systemImage: recorder.paused ? "pause.circle" : "record.circle")
                .foregroundStyle(recorder.paused ? Palette.muted : Palette.danger)
            TimelineView(.animation(minimumInterval: 1, paused: recorder.paused)) { _ in
                Text(Duration.milliseconds(recorder.elapsed).formatted(.time(pattern: .hourMinuteSecond)))
                    .font(expanded ? .largeTitle.weight(.semibold) : .headline)
                    .monospacedDigit()
                    .lineLimit(1)
                    .minimumScaleFactor(0.6)
            }
        }.accessibilityElement(children: .combine)
    }
}
