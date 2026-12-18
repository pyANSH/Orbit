// SPDX-License-Identifier: GPL-3.0-or-later
import AudioToolbox

enum Ringer {
    /// One alert sound with vibration (system sound 1005, the alarm tone).
    static func play() {
        AudioServicesPlayAlertSound(SystemSoundID(1005))
    }
}
