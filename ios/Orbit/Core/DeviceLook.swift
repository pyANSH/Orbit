// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// How a PC says it looks (PROTOCOL 69). A value this version doesn't know counts as absent.
struct DeviceLook: Codable, Hashable {
    var form: String?
    var finish: String?
    var model: String?
    var maker: String?
    /// Ids of its images, which change when the image does.
    var wallpaper: String?
    var picture: String?

    enum Image: String, CaseIterable { case wallpaper, picture }

    func id(of image: Image) -> String? {
        let id = image == .wallpaper ? wallpaper : picture
        return id?.isEmpty == false ? id : nil
    }
}

/// What a device looks like from the front.
enum DeviceForm: String, CaseIterable, Identifiable {
    /// A laptop; a computer beside its screen; one with the screen built in; a small box beside its screen; a box alone.
    case laptop, tower, allInOne, mini, server
    case tablet, phone

    var id: Self { self }

    /// What a PC can be told to look like.
    static let ofPCs: [DeviceForm] = [.laptop, .tower, .allInOne, .mini, .server]

    var label: String {
        switch self {
        case .laptop: return "Laptop"
        case .tower: return "Tower"
        case .allInOne: return "All-in-one"
        case .mini: return "Mini"
        case .server: return "Server"
        case .tablet: return "Tablet"
        case .phone: return "Phone"
        }
    }

    /// The form the PC named, else what its kind suggests; nil for what has no drawing: earbuds, watches and the like.
    static func of(kind: String?, look: DeviceLook?) -> DeviceForm? {
        if let named = look?.form.flatMap(DeviceForm.init), ofPCs.contains(named) { return named }
        switch kind {
        case "laptop": return .laptop
        case "pc": return .tower
        case "server": return .server
        case "tablet": return .tablet
        case "phone": return .phone
        default: return nil
        }
    }
}

enum DeviceFinish: String, CaseIterable, Identifiable {
    case silver, graphite, black

    var id: Self { self }
    var label: String { rawValue.prefix(1).uppercased() + rawValue.dropFirst() }

    static func of(os: String?, look: DeviceLook?) -> DeviceFinish {
        if let named = look?.finish.flatMap(DeviceFinish.init) { return named }
        return ["darwin", "mac", "macos"].contains(os?.lowercased()) ? .silver : .graphite
    }
}

/// How the images of the PCs' looks are kept on this iPhone (Devices/DeviceLooks.swift).
enum DeviceLookFiles {
    static func name(device: String, image: DeviceLook.Image, id: String) -> String {
        [device, image.rawValue, id].map(hex).joined(separator: "-")
    }

    /// Files that no known look names: an older image, or a PC that is gone.
    static func stale(_ files: [String], looks: [String: DeviceLook]) -> [String] {
        let wanted = Set(looks.flatMap { device, look in
            DeviceLook.Image.allCases.compactMap { i in look.id(of: i).map { name(device: device, image: i, id: $0) } }
        })
        return files.filter { !wanted.contains($0) }
    }

    /// Ids come from a PC and may hold anything, a "/" too.
    private static func hex(_ s: String) -> String { Data(s.utf8.prefix(64)).map { String(format: "%02x", $0) }.joined() }
}

/// PROTOCOL 69: a PC's images and what is chosen for it there.
extension AgentClient {
    private struct Choice: Encodable {
        var form: String?
        var finish: String?
    }

    func lookImage(_ image: DeviceLook.Image) async throws -> Data { try await raw("GET", "/api/look/\(image.rawValue)", retry: true) }

    /// "" lets the PC find it again.
    func setLook(form: String? = nil, finish: String? = nil) async throws -> DeviceLook {
        try await forPrompt.send("PUT", "/api/look", body: Choice(form: form, finish: finish))
    }

    func setLookPicture(_ data: Data, type: String) async throws -> DeviceLook {
        try decode(try await forPrompt.raw("PUT", "/api/look/picture", body: data, headers: ["Content-Type": type]))
    }

    func removeLookPicture() async throws -> DeviceLook { try await forPrompt.send("DELETE", "/api/look/picture") }
}
