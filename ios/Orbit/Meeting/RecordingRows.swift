// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct RecordingRows: View {
    @EnvironmentObject private var store: Store
    @EnvironmentObject private var queue: MeetingQueue
    @Environment(NotesModel.self) private var notes
    @EnvironmentObject private var recorder: MeetingRecorder
    @Environment(AppRouter.self) private var router
    @State private var deleting: PhoneMeeting?

    var body: some View {
        Section {
            if recorder.job == nil {
                Button { router.sheet = .recordMeeting } label: {
                    RowLabel("Record a meeting", icon: "record.circle") { RowChevron() }
                }.panelRow()
            }
            if let problem = queue.problem { NoticeRow(problem).panelRow() }
            ForEach(queue.jobs) { job in
                VStack(alignment: .leading, spacing: 8) {
                    let sending = queue.sending == job.id && job.receipt == nil
                    HStack(spacing: 8) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(job.label).font(.headline)
                            Text(Date(timeIntervalSince1970: Double(job.started) / 1000), format: .dateTime.day().month().hour().minute())
                                .font(.subheadline).foregroundStyle(Palette.muted)
                        }
                        Spacer(minLength: 0)
                        if !sending {
                            Menu {
                                Button(job.receipt == nil ? "Delete recording" : "Remove from list", systemImage: "trash", role: .destructive) {
                                    deleting = job
                                }
                            } label: {
                                Image(systemName: "ellipsis").frame(width: 44, height: 44).contentShape(.rect)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("More options for \(job.label)")
                        }
                    }
                    if sending {
                        ProgressView("Sending to \(job.pcName)", value: queue.progress)
                    } else {
                        Text(job.status)
                            .font(.subheadline)
                            .foregroundStyle(job.state == .failed ? Palette.warn : Palette.text)
                        if job.notes == true && job.pc != notes.pcId && store.agent(job.pc) != nil {
                            Button("Show meetings on \(job.pcName)") { notes.choose(job.pc) }.frame(minHeight: 44)
                        }
                        if job.state == .failed || job.state == .waiting {
                            Button(job.receipt == nil ? "Retry" : "Check again") { queue.retry(job) }.frame(minHeight: 44)
                            if job.routineMissing {
                                Button("Send without a routine") { queue.retry(job, withoutRoutine: true) }.frame(minHeight: 44)
                            }
                        }
                    }
                }
                .buttonStyle(PillButtonStyle())
                .padding(Metrics.margin)
                .panelRow()
            }
        } header: { ListHeading("On this iPhone") }
        .confirmationDialog("Delete this recording?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
                            presenting: deleting) { job in
            Button(job.receipt == nil ? "Delete recording" : "Remove from list", role: .destructive) { queue.delete(job) }
        } message: { job in
            Text(job.receipt == nil ? "The PC hasn't confirmed receipt. This deletes the audio and photos from this iPhone." :
                    "The recording stays on \(job.pcName).")
        }
        .onChange(of: queue.jobs.filter { $0.state == .done && $0.pc == notes.pcId }.map(\.id)) { _, _ in
            Task { await notes.load() }
        }
    }
}
