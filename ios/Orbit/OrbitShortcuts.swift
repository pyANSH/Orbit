// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents

/// Orbit's actions in Shortcuts, Siri and Spotlight (the intents are in Shared/OrbitIntents.swift).
struct OrbitShortcuts: AppShortcutsProvider {
    // iOS allows ten App Shortcuts. This list uses all ten.
    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: LockPCIntent(), phrases: ["Lock my PC with \(.applicationName)"],
                    shortTitle: "Lock a PC", systemImageName: "lock.fill")
        AppShortcut(intent: MutePCIntent(), phrases: ["Mute my PC with \(.applicationName)"],
                    shortTitle: "Mute a PC", systemImageName: "speaker.slash.fill")
        AppShortcut(intent: RunSceneIntent(), phrases: ["Run a scene with \(.applicationName)"],
                    shortTitle: "Run a scene", systemImageName: "sparkles")
        AppShortcut(intent: ReportBatteryIntent(), phrases: ["Report battery with \(.applicationName)"],
                    shortTitle: "Report battery", systemImageName: "battery.75percent")
        AppShortcut(intent: PCActionIntent(), phrases: ["Run a PC action with \(.applicationName)"],
                    shortTitle: "Run a PC action", systemImageName: "bolt")
        AppShortcut(intent: PCVolumeIntent(), phrases: ["Set PC volume with \(.applicationName)"],
                    shortTitle: "Set PC volume", systemImageName: "speaker.wave.2")
        AppShortcut(intent: PCTextIntent(), phrases: ["Send text to my PC with \(.applicationName)"],
                    shortTitle: "Send text", systemImageName: "paperplane")
        AppShortcut(intent: PCScreenshotIntent(), phrases: ["Take a PC screenshot with \(.applicationName)"],
                    shortTitle: "PC screenshot", systemImageName: "camera.viewfinder")
        AppShortcut(intent: PCAppendIntent(), phrases: ["Add text to a note with \(.applicationName)"],
                    shortTitle: "Add to a note", systemImageName: "note.text")
        AppShortcut(intent: PCCommandIntent(), phrases: ["Run a saved command with \(.applicationName)"],
                    shortTitle: "Run a command", systemImageName: "terminal")
    }
}
