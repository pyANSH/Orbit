// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// A page of panels as a List, for rows that can be swiped or that there may be many of. Give each section's rows
// `panelRow()`, and its header a `ListHeading`.

extension View {
    func panelList() -> some View {
        listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(Palette.page)
    }

    /// A row that brings its own padding, like RowLabel; the line under it starts where RowLabel's text does.
    func panelRow() -> some View {
        listRowInsets(EdgeInsets())
            .listRowBackground(Palette.surface)
            .listRowSeparatorTint(Palette.line)
            .alignmentGuide(.listRowSeparatorLeading) { _ in Metrics.margin + Metrics.rowIcon + 12 }
    }
}

/// SectionHeading as a List section's header.
struct ListHeading<Trailing: View>: View {
    let title: String
    @ViewBuilder var trailing: Trailing

    init(_ title: String, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.title = title
        self.trailing = trailing()
    }

    var body: some View {
        SectionHeading(title) { trailing }
            .foregroundStyle(Palette.text)
            .textCase(nil)
            .listRowInsets(EdgeInsets(top: 0, leading: 0, bottom: 8, trailing: 0))
    }
}

/// Something is wrong or missing, in a sentence.
struct NoticeRow: View {
    let text: String
    var icon = "exclamationmark.triangle"

    init(_ text: String, icon: String = "exclamationmark.triangle") {
        self.text = text
        self.icon = icon
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Image(systemName: icon).foregroundStyle(Palette.warn).frame(width: Metrics.rowIcon).accessibilityHidden(true)
            Text(text).font(.subheadline).frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, Metrics.margin)
        .padding(.vertical, 12)
    }
}

/// Something is being fetched.
struct WaitingRow: View {
    let text: String

    init(_ text: String) { self.text = text }

    var body: some View {
        HStack(spacing: 12) {
            ProgressView().frame(width: Metrics.rowIcon)
            Text(text).foregroundStyle(Palette.muted)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Metrics.margin)
        .frame(minHeight: 52)
        .accessibilityElement(children: .combine)
    }
}
