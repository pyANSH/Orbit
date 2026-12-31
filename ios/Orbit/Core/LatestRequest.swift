// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Requests of which only the newest counts: an answer that comes after a later request was made is dropped.
struct LatestRequest {
    private var newest = 0

    /// Starts a request; keep the number to ask `isLatest` with when its answer comes.
    mutating func start() -> Int {
        newest += 1
        return newest
    }

    func isLatest(_ request: Int) -> Bool { request == newest }
}
