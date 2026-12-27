// SPDX-License-Identifier: GPL-3.0-or-later
import CryptoKit
import Observation
import SwiftUI

/// The pictures chosen for accessories: a photo, or another drawing when the name and kind don't tell what one is.
/// Both are kept on this iPhone only, the photos as <Application Support>/Accessories/<hash of its ID>.
@MainActor
@Observable
final class AccessoryLooks {
    static let shared = AccessoryLooks()

    private var forms: [String: String]
    private var photos: [String: LookImage] = [:]
    @ObservationIgnored private var read: Set<String> = []
    @ObservationIgnored private let folder = URL.applicationSupportDirectory.appending(path: "Accessories", directoryHint: .isDirectory)
    private static let key = "accessoryForms"

    private init() { forms = UserDefaults.standard.dictionary(forKey: Self.key) as? [String: String] ?? [:] }

    func form(of d: Device) -> AccessoryForm? {
        forms[d.id].flatMap(AccessoryForm.init) ?? AccessoryForm.of(kind: d.kind, name: d.name)
    }

    func choose(_ form: AccessoryForm, for d: Device) {
        forms[d.id] = form == AccessoryForm.of(kind: d.kind, name: d.name) ? nil : form.rawValue
        UserDefaults.standard.set(forms, forKey: Self.key)
    }

    func photo(of d: Device) -> LookImage? { photos[d.id] }

    /// Reads its photo the first time it is shown.
    func load(_ d: Device) async {
        guard read.insert(d.id).inserted else { return }
        let url = file(d)
        guard let data = await Task.detached(operation: { try? Data(contentsOf: url) }).value else {
            // While this iPhone is locked the file is there but can't be read: again the next time.
            if FileManager.default.fileExists(atPath: url.path) { read.remove(d.id) }
            return
        }
        let image = await DeviceLooks.decode(data)
        if photos[d.id] == nil { photos[d.id] = image }
    }

    func use(_ photo: LookPhoto.Ready, for d: Device) async throws {
        var folder = folder
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        var values = URLResourceValues()
        values.isExcludedFromBackup = true // as every picture this app keeps
        try folder.setResourceValues(values)
        try photo.data.write(to: file(d), options: [.atomic, .completeFileProtection])
        read.insert(d.id)
        photos[d.id] = await DeviceLooks.decode(photo.data)
    }

    func removePhoto(of d: Device) {
        try? FileManager.default.removeItem(at: file(d))
        photos[d.id] = nil
    }

    /// Its ID comes from the PC and can be any text, a Bluetooth address for one.
    private func file(_ d: Device) -> URL {
        folder.appending(path: SHA256.hash(data: Data(d.id.utf8)).prefix(16).map { String(format: "%02x", $0) }.joined())
    }
}

/// An accessory's picture in a square: the photo chosen for it, else its drawing, else its symbol.
struct AccessoryPicture: View {
    let device: Device

    var body: some View {
        let looks = AccessoryLooks.shared
        Color.clear
            .aspectRatio(1, contentMode: .fit)
            .overlay {
                if let photo = looks.photo(of: device) {
                    if photo.cutOut {
                        Image(uiImage: photo.image).resizable().scaledToFit()
                    } else {
                        Color.clear.overlay { Image(uiImage: photo.image).resizable().scaledToFill() }.clipShape(.rect(cornerRadius: 8))
                    }
                } else if let form = looks.form(of: device) {
                    AccessoryArt(form: form)
                } else {
                    Image(systemName: device.symbol).resizable().scaledToFit().fontWeight(.light).scaleEffect(0.6).foregroundStyle(Palette.muted)
                }
            }
            .opacity(DeviceStatus.here(device) ? 1 : 0.5)
            .accessibilityHidden(true)
            .task(id: device.id) { await looks.load(device) }
    }
}
