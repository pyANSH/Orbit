// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents

/// Orbit's actions in Shortcuts, Siri and Spotlight (the intents are in Shared/OrbitIntents.swift).
struct OrbitShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: LockPCIntent(), phrases: ["Lock my PC with \(.applicationName)"],
                    shortTitle: "Lock a PC", systemImageName: "lock.fill")
        AppShortcut(intent: MutePCIntent(), phrases: ["Mute my PC with \(.applicationName)"],
                    shortTitle: "Mute a PC", systemImageName: "speaker.slash.fill")
        AppShortcut(intent: RunSceneIntent(), phrases: ["Run a scene with \(.applicationName)"],
                    shortTitle: "Run a scene", systemImageName: "sparkles")
        AppShortcut(intent: ReportBatteryIntent(), phrases: ["Report battery with \(.applicationName)"],
                    shortTitle: "Report battery", systemImageName: "battery.75percent")
    }
}
