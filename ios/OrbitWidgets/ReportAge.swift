// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct ReportAge: View {
    let updated: Date
    let now: Date

    /// Inline widgets need one Text for both the battery and its age.
    func inline(_ reading: String) -> Text {
        guard let age = WidgetReport.age(since: updated, now: now) else { return Text(reading) }
        return Text("\(reading), \(age) ago")
    }

    var body: some View {
        if let age = WidgetReport.age(since: updated, now: now) {
            Text("\(age) ago").font(.caption2).foregroundStyle(.secondary)
                .lineLimit(1).minimumScaleFactor(0.65)
                .accessibilityLabel("Updated \(updated, style: .relative) ago")
        }
    }
}
