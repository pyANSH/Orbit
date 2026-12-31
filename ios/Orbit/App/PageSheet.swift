// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

extension View {
    /// Next to a sheet or preview this page opens by itself: it closes when something is asked for from outside (a
    /// notification, a link), and the app-wide sheets wait until it is gone.
    func pageSheet(_ shown: Bool, close: @escaping () -> Void) -> some View { modifier(PageSheet(shown: shown, close: close)) }
}

private struct PageSheet: ViewModifier {
    @Environment(AppRouter.self) private var router
    let shown: Bool
    let close: () -> Void
    @State private var id = UUID()
    @State private var leaving: Task<Void, Never>?

    func body(content: Content) -> some View {
        content
            .onChange(of: shown) { _, shown in
                leaving?.cancel()
                if shown { router.pageSheets.insert(id) } else { leave() }
            }
            .onChange(of: router.arrivals) { if shown { close() } }
            .onDisappear { if router.pageSheets.contains(id) { leave() } } // its page was closed under it
    }

    /// A preview doesn't tell when it has left the screen: longer than the closing takes.
    private func leave() {
        leaving = Task { [router, id] in
            try? await Task.sleep(for: .milliseconds(700))
            if !Task.isCancelled { router.pageSheets.remove(id) }
        }
    }
}
