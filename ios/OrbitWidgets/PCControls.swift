// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

struct ChoosePC: ControlConfigurationIntent {
    static var title: LocalizedStringResource = "Choose a PC"
    @Parameter(title: "PC") var pc: PCEntity?
    var selected: PCEntity { pc ?? PCEntity(id: "", name: "Choose a PC") }
}

struct ChooseScene: ControlConfigurationIntent {
    static var title: LocalizedStringResource = "Choose a scene"
    @Parameter(title: "Scene") var scene: SceneEntity?
    var selected: SceneEntity { scene ?? SceneEntity(id: "", name: "Choose a scene") }
}

struct LockControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "control.lock", intent: ChoosePC.self) { config in
            ControlWidgetButton(action: LockPCIntent(pc: config.selected)) {
                Label("Lock \(config.selected.name)", systemImage: "lock.fill")
            }
        }.displayName("Lock a PC")
    }
}

struct SceneControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "control.scene", intent: ChooseScene.self) { config in
            ControlWidgetButton(action: RunSceneIntent(scene: config.selected)) {
                Label(config.selected.name, systemImage: "sparkles")
            }
        }.displayName("Run a scene")
    }
}

struct ClipboardControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "control.clipboard", intent: ChoosePC.self) { config in
            ControlWidgetButton(action: OpenPCControlIntent(pc: config.selected, clipboard: true)) {
                Label("Send clipboard to \(config.selected.name)", systemImage: "clipboard")
            }
        }.displayName("Send clipboard")
    }
}

struct ScreenshotControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "control.shot", intent: ChoosePC.self) { config in
            ControlWidgetButton(action: OpenPCControlIntent(pc: config.selected, clipboard: false)) {
                Label("Screenshot of \(config.selected.name)", systemImage: "camera.viewfinder")
            }
        }.displayName("Take a PC screenshot")
    }
}

struct PCControlProvider: AppIntentControlValueProvider {
    struct Value {
        var pc: PCEntity
        var muted: Bool?
        var coding: Bool?
    }

    func previewValue(configuration: ChoosePC) -> Value { Value(pc: configuration.selected) }

    func currentValue(configuration: ChoosePC) async throws -> Value {
        let pc = configuration.selected
        guard let device = try? await PCActions.perform(on: pc.id, { client, _ in
            try await client.devices().devices.first { $0.id == pc.id }
        }) else { return Value(pc: pc) }
        return Value(pc: pc, muted: device.volume?.muted, coding: device.codingMode?.on)
    }
}

struct MuteControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "control.mute", provider: PCControlProvider()) { value in
            ControlWidgetButton(action: MutePCIntent(pc: value.pc)) {
                Label(value.muted == true ? "Unmute \(value.pc.name)" : "Mute \(value.pc.name)",
                      systemImage: value.muted == true ? "speaker.slash.fill" : "speaker.wave.2.fill")
            }
        }.displayName("Mute or unmute a PC")
    }
}

struct CodingControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "control.coding", provider: PCControlProvider()) { value in
            ControlWidgetButton(action: CodingControlIntent(pc: value.pc)) {
                Label(value.coding == true ? "End coding on \(value.pc.name)" : "Code on \(value.pc.name)",
                      systemImage: "chevron.left.forwardslash.chevron.right")
            }
        }.displayName("Coding mode")
    }
}
