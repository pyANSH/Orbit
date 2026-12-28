// SPDX-License-Identifier: GPL-3.0-or-later
#if !canImport(OrbitCore)
import Combine
import XCTest
@testable import Orbit

/// A store that announces what didn't change redraws every page while it scrolls.
final class PublishedChangeTests: XCTestCase {
    private final class Model: ObservableObject {
        @PublishedChange var names: [String: String] = [:]
        @PublishedChange var error: String?
    }

    func testOnlyAChangeIsAnnounced() {
        let model = Model()
        var before: [String?] = []
        let watch = model.objectWillChange.sink { before.append(model.names["a"]) }
        defer { watch.cancel() }

        model.error = nil
        model.names["a"] = nil
        XCTAssertEqual(before.count, 0)

        model.names["a"] = "one"
        model.names["a"] = "one"
        model.names["a"] = "two"
        XCTAssertEqual(before, [nil, "one"], "announced before each change, once")
        XCTAssertEqual(model.names["a"], "two")
    }
}
#endif
