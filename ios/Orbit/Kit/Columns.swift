// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Equal columns; every row is as high as its highest tile. For the few tiles of a page: a LazyVGrid makes each one only
/// when it scrolls into view, and that is where a scroll stutters.
struct Columns: Layout {
    let count: Int
    var spacing: CGFloat = 8
    var rowSpacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.replacingUnspecifiedDimensions().width
        let heights = rowHeights(width, subviews)
        return CGSize(width: width, height: heights.reduce(0, +) + rowSpacing * CGFloat(max(0, heights.count - 1)))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let column = columnWidth(bounds.width)
        var y = bounds.minY
        for (row, height) in rowHeights(bounds.width, subviews).enumerated() {
            for (i, tile) in subviews[row * count ..< min((row + 1) * count, subviews.count)].enumerated() {
                tile.place(at: CGPoint(x: bounds.minX + CGFloat(i) * (column + spacing), y: y),
                           proposal: ProposedViewSize(width: column, height: height))
            }
            y += height + rowSpacing
        }
    }

    private func columnWidth(_ width: CGFloat) -> CGFloat { max(0, (width - spacing * CGFloat(count - 1)) / CGFloat(count)) }

    private func rowHeights(_ width: CGFloat, _ subviews: Subviews) -> [CGFloat] {
        let tile = ProposedViewSize(width: columnWidth(width), height: nil)
        return stride(from: 0, to: subviews.count, by: count).map { start in
            subviews[start ..< min(start + count, subviews.count)].map { $0.sizeThatFits(tile).height }.max() ?? 0
        }
    }
}
