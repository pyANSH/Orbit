// SPDX-License-Identifier: GPL-3.0-or-later
import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

private struct NotePhoto: Transferable {
    let file: URL
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .image) { received in
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let file = dir.appendingPathComponent(received.file.lastPathComponent)
            try FileManager.default.copyItem(at: received.file, to: file)
            return Self(file: file)
        }
    }
}

struct NoteUploads: View {
    @Environment(NotesModel.self) private var model
    @EnvironmentObject private var store: Store
    @Environment(\.scenePhase) private var phase
    @Binding var busy: Bool
    var insert: ((String) -> Void)?
    @State private var photo: PhotosPickerItem?
    @State private var choosingPhoto = false
    @State private var choosingFile = false
    @State private var type: UTType = .data
    @State private var task: Task<Void, Never>?
    @State private var progress = 0.0
    @State private var problem: String?

    var body: some View {
        Group {
            if busy {
                Button { task?.cancel() } label: {
                    ZStack {
                        Circle().stroke(.secondary.opacity(0.3), lineWidth: 2).frame(width: 28, height: 28)
                        Circle().trim(from: 0, to: progress).stroke(lineWidth: 2).rotationEffect(.degrees(-90))
                            .frame(width: 28, height: 28)
                        Image(systemName: "stop.fill").font(.caption)
                    }.frame(width: 44, height: 44)
                }
                .accessibilityLabel("Cancel upload")
                .accessibilityValue(progress.formatted(.percent.precision(.fractionLength(0))))
            } else {
                Menu {
                    if insert != nil { Button("Add photo", systemImage: "photo") { choosingPhoto = true } }
                    Button(insert == nil ? "Import files" : "Add files", systemImage: "doc") { choose(.data) }
                    if insert == nil {
                        Button("Import folder", systemImage: "folder") { choose(.folder) }
                        Button("Unpack ZIP", systemImage: "doc.zipper") { choose(.zip) }
                    }
                } label: {
                    Image(systemName: insert == nil ? "square.and.arrow.down" : "paperclip").frame(minWidth: 44, minHeight: 44)
                }.accessibilityLabel(insert == nil ? "Import into Notes" : "Attach to note")
            }
        }
        .photosPicker(isPresented: $choosingPhoto, selection: $photo, matching: .images, preferredItemEncoding: .compatible)
        .onChange(of: photo) { _, item in
            guard let item else { return }
            photo = nil
            start {
                guard let image = try await item.loadTransferable(type: NotePhoto.self) else { throw CocoaError(.fileReadUnknown) }
                defer { try? FileManager.default.removeItem(at: image.file.deletingLastPathComponent()) }
                return try await upload([image.file], as: .image)
            }
        }
        .fileImporter(isPresented: $choosingFile, allowedContentTypes: [type], allowsMultipleSelection: type == .data) { result in
            start { try await upload(result.get(), as: type) }
        }
        .alert("Upload stopped", isPresented: Binding(get: { problem != nil }, set: { if !$0 { problem = nil } })) {
            Button("OK") {}
        } message: { Text(problem ?? "") }
        .onDisappear { task?.cancel() }
        .onChange(of: phase) { _, phase in if phase == .background { task?.cancel() } }
    }

    private func choose(_ type: UTType) {
        self.type = type
        choosingFile = true
    }

    private func start(_ work: @escaping @MainActor () async throws -> String) {
        busy = true
        progress = 0
        task = Task {
            defer { busy = false; task = nil }
            do {
                let message = try await work()
                if insert == nil { store.toast = message }
            } catch {
                problem = (Task.isCancelled ? "Upload canceled." : model.text(error)) + " Files already sent stay on the PC."
            }
            if phase == .active { model.requestSync() }
        }
    }

    private func upload(_ urls: [URL], as type: UTType) async throws -> String {
        let client = try model.client()
        let pc = model.pcId
        var count = 0
        for url in urls {
            let access = url.startAccessingSecurityScopedResource()
            defer { if access { url.stopAccessingSecurityScopedResource() } }
            let files = type == .folder ? try await Vault.importFiles(in: url) : [url]
            for (i, file) in files.enumerated() {
                try Vault.requireNotes()
                guard pc == model.pc?.id else { throw CancellationError() }
                let name = type == .folder ? String(file.path.dropFirst(url.deletingLastPathComponent().path.count + 1)) : file.lastPathComponent
                let total = Double(max(1, try FileSender.size(of: file)))
                let n = type == .folder ? files.count : urls.count
                let index = type == .folder ? i : count
                let result = try await client.uploadToVault(file, name: name, unpack: type == .zip,
                                                            folder: type == .folder ? "Imported" : "") { bytes in
                    Task { @MainActor in progress = (Double(index) + Double(bytes) / total) / Double(n) }
                }
                switch result {
                case .imported(let report): return report.message
                case .file(let entry):
                    insert?("\n" + Vault.attachment(entry.path) + "\n")
                    count += 1
                }
            }
        }
        return count == 1 ? "Imported 1 file" : "Imported \(count) files"
    }
}
