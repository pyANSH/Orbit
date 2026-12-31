// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// How well typed words match a result. Upper and lower case and accents don't matter, nor does the order of the words;
/// every word has to be found somewhere.
enum SearchMatch {
    /// The words of `s`, folded for comparing.
    static func words(_ s: String) -> [String] {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive, .widthInsensitive], locale: Locale(identifier: "en_US_POSIX"))
            .split { !$0.isLetter && !$0.isNumber }.map(String.init)
    }

    /// Nil when a word of `query` is in neither `title` nor `extra`; else more is better. A whole word counts more than
    /// its beginning, that more than its middle, and the title more than the words that don't show.
    static func score(_ query: [String], title: [String], extra: [String] = []) -> Int? {
        guard !query.isEmpty else { return nil }
        var sum = 0
        for q in query {
            guard let s = score(q, title: title, extra: extra) else { return nil }
            sum += s
        }
        if let first = title.first, first.hasPrefix(query[0]) { sum += 1 }
        return sum
    }

    private static func score(_ q: String, title: [String], extra: [String]) -> Int? {
        if title.contains(q) { return 8 }
        if title.contains(where: { $0.hasPrefix(q) }) { return 6 }
        // "macbook" finds "Mac Book".
        if title.indices.contains(where: { title[$0...].joined().hasPrefix(q) }) { return 4 }
        if extra.contains(q) { return 3 }
        // One letter is in the middle of nearly every name.
        if q.count > 1, title.contains(where: { $0.contains(q) }) { return 2 }
        return extra.contains { $0.hasPrefix(q) } ? 1 : nil
    }
}
