// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// The fingers on the PC's picture (or on the plain trackpad), as mouse actions. Fed with raw touches, so a slow
/// small movement counts at once: UIKit's own pan waits for 10 points, which made fine aiming impossible.
///
/// Trackpad: drag moves the pointer, tap clicks, hold then drag presses and drags (a second finger can take over, so
/// a long drag doesn't end at the edge of the phone), hold and lift right-clicks. Touch: a tap clicks where the
/// finger is, a drag drags there, hold right-clicks. Both: two fingers scroll, tap for a right click or pinch,
/// three-finger tap is the middle button.
struct TouchGestures {
    enum Action: Equatable {
        /// A finger came down: a scroll still gliding stops.
        case touched
        /// Trackpad: the pointer moves; dt = seconds since the last movement.
        case move(dx: Double, dy: Double, dt: Double)
        /// One finger tapped at (x, y).
        case tap(x: Double, y: Double)
        case rightTap(x: Double, y: Double)
        case middleTap(x: Double, y: Double)
        /// The hold took: the phone answers with a tick.
        case held
        /// The left button goes down (Touch: at x, y) and up again.
        case press(x: Double, y: Double)
        case release
        /// Touch: the drag is at (x, y) now.
        case drag(x: Double, y: Double)
        case scrollBegan(x: Double, y: Double)
        case scroll(dx: Double, dy: Double)
        /// The fingers left at this speed (points per second).
        case scrollEnded(vx: Double, vy: Double)
        case zoom(factor: Double, x: Double, y: Double, dx: Double, dy: Double)
    }

    /// A finger that moves less than this is still a tap or a hold; in the first moment more is allowed, because a
    /// quick tap often slides.
    static let slop = 4.0
    static let quickSlop = 10.0
    static let quick = 0.12
    /// Seconds until a resting finger is a hold; and the movement that then starts the drag.
    static let hold = 0.4
    static let holdSlop = 6.0
    /// Two fingers: movement that is a scroll, change of their distance that is a pinch, longest two-finger tap.
    static let scrollSlop = 8.0
    static let pinchSlop = 14.0
    static let multiTap = 0.4

    var trackpad = true
    /// Off without a picture: two fingers then always scroll.
    var canZoom = true

    private struct Finger {
        var x, y: Double
        let startX, startY: Double
    }

    private enum State: Equatable {
        case idle
        case pending   // one finger, not moved yet
        case pointing  // trackpad: moving the pointer
        case holding   // trackpad: held, the button not pressed yet
        case dragging  // the left button is down
        case two       // two fingers, not decided yet
        case scrolling
        case zooming
        case three
        case done      // nothing more until every finger is up
    }

    private var state = State.idle
    private var fingers: [Int: Finger] = [:]
    private var first = 0
    private var began = 0.0
    private var last = 0.0
    private var center = (x: 0.0, y: 0.0)
    private var span = 0.0
    private var startCenter = (x: 0.0, y: 0.0)
    private var startSpan = 0.0
    /// Scrolling along one axis when the fingers clearly started that way: x and y factors.
    private var axis = (x: 1.0, y: 1.0)
    private var speeds: [(t: Double, dx: Double, dy: Double)] = []

    init(trackpad: Bool = true, canZoom: Bool = true) {
        self.trackpad = trackpad
        self.canZoom = canZoom
    }

    /// When `tick` should be called: a resting finger becomes a hold then.
    var holdAt: Double? { state == .pending ? began + Self.hold : nil }

    var isIdle: Bool { fingers.isEmpty }

    mutating func down(_ id: Int, _ x: Double, _ y: Double, at t: Double) -> [Action] {
        let out = tick(t)
        fingers[id] = Finger(x: x, y: y, startX: x, startY: y)
        switch (state, fingers.count) {
        case (_, 1):
            state = .pending
            first = id
            began = t
        case (.pending, 2), (.pointing, 2):
            if state == .pointing { began = t } // the pointer's movement isn't part of a two-finger tap
            state = .two
            measure()
            startCenter = center
            startSpan = span
        case (.two, 3):
            state = .three
        case (.two, 2): // one finger lifted and came back
            measure()
            startCenter = center
            startSpan = span
        case (.dragging, _) where trackpad, (.holding, _), (.done, _):
            break
        case (.scrolling, _), (.zooming, _), (.dragging, _):
            measure()
        default:
            state = .done
        }
        last = t
        return out + (fingers.count == 1 ? [.touched] : [])
    }

    /// Fingers that moved, all of one moment together.
    mutating func move(_ moved: [(id: Int, x: Double, y: Double)], at t: Double) -> [Action] {
        var out = tick(t)
        var big = (dx: 0.0, dy: 0.0) // the finger that moved most: with two on a drag, one may rest
        for m in moved {
            guard var f = fingers[m.id] else { continue }
            let d = (dx: m.x - f.x, dy: m.y - f.y)
            if hypot(d.dx, d.dy) > hypot(big.dx, big.dy) { big = d }
            f.x = m.x
            f.y = m.y
            fingers[m.id] = f
        }
        let dt = max(t - last, 0)
        last = t
        switch state {
        case .pending:
            guard let f = fingers[first] else { break }
            let far = hypot(f.x - f.startX, f.y - f.startY)
            guard far > (t - began < Self.quick ? Self.quickSlop : Self.slop) else { break }
            if trackpad {
                state = .pointing // the movement so far only decided that; the pointer doesn't jump by it
            } else {
                state = .dragging
                out += [.press(x: f.startX, y: f.startY), .drag(x: f.x, y: f.y)]
            }
        case .pointing:
            if big.dx != 0 || big.dy != 0 { out.append(.move(dx: big.dx, dy: big.dy, dt: dt)) }
        case .holding:
            guard let f = fingers[first], hypot(f.x - f.startX, f.y - f.startY) >= Self.holdSlop else { break }
            state = .dragging
            out.append(.press(x: f.x, y: f.y))
        case .dragging:
            if trackpad {
                if big.dx != 0 || big.dy != 0 { out.append(.move(dx: big.dx, dy: big.dy, dt: dt)) }
            } else if let f = fingers[first], moved.contains(where: { $0.id == first }) {
                out.append(.drag(x: f.x, y: f.y))
            }
        case .two where fingers.count >= 2:
            measure()
            let way = (x: center.x - startCenter.x, y: center.y - startCenter.y)
            let far = hypot(way.x, way.y), pinch = abs(span - startSpan)
            if canZoom && pinch > Self.pinchSlop && pinch > far {
                state = .zooming
            } else if far > Self.scrollSlop {
                state = .scrolling
                axis = abs(way.y) >= 2 * abs(way.x) ? (0, 1) : abs(way.x) >= 2 * abs(way.y) ? (1, 0) : (1, 1)
                speeds = []
                out.append(.scrollBegan(x: center.x, y: center.y))
            }
        case .scrolling where fingers.count >= 2:
            let old = center
            measure()
            let d = (dx: (center.x - old.x) * axis.x, dy: (center.y - old.y) * axis.y)
            speeds.append((t, d.dx, d.dy))
            speeds.removeAll { t - $0.t > 0.1 }
            if d.dx != 0 || d.dy != 0 { out.append(.scroll(dx: d.dx, dy: d.dy)) }
        case .zooming where fingers.count >= 2:
            let old = center, before = span
            measure()
            out.append(.zoom(factor: before > 0 && span > 0 ? span / before : 1, x: center.x, y: center.y,
                             dx: center.x - old.x, dy: center.y - old.y))
        case .three:
            if fingers.values.contains(where: { hypot($0.x - $0.startX, $0.y - $0.startY) > 20 }) { state = .done }
        default:
            break
        }
        return out
    }

    mutating func up(_ id: Int, at t: Double) -> [Action] {
        var out = tick(t)
        guard let f = fingers.removeValue(forKey: id) else { return out }
        let left = !fingers.isEmpty
        switch state {
        case .pending:
            out.append(.tap(x: f.startX, y: f.startY))
        case .holding where !left:
            out.append(.rightTap(x: f.startX, y: f.startY))
        case .dragging where !left || (!trackpad && id == first):
            out.append(.release)
            state = .done
        case .two where !left:
            if t - began <= Self.multiTap { out.append(.rightTap(x: startCenter.x, y: startCenter.y)) }
        case .three where !left:
            if t - began <= Self.multiTap { out.append(.middleTap(x: startCenter.x, y: startCenter.y)) }
        case .scrolling:
            if fingers.count >= 2 { measure(); break }
            state = .done
            // Movement of the last 0.1 s only: fingers that rested before they left don't let the page glide.
            speeds.removeAll { t - $0.t > 0.1 }
            let time = max(t - (speeds.first?.t ?? t), 0.03)
            out.append(.scrollEnded(vx: speeds.reduce(0) { $0 + $1.dx } / time, vy: speeds.reduce(0) { $0 + $1.dy } / time))
        case .zooming:
            if fingers.count >= 2 { measure() } else { state = .done }
        default:
            break
        }
        if fingers.isEmpty { state = .idle }
        return out
    }

    /// iOS took the touches away (a call, the app switcher): nothing is clicked, a pressed button is let go.
    mutating func cancel() -> [Action] {
        let was = state
        fingers = [:]
        state = .idle
        switch was {
        case .dragging: return [.release]
        case .scrolling: return [.scrollEnded(vx: 0, vy: 0)]
        default: return []
        }
    }

    /// The clock: a finger that rests becomes a hold.
    mutating func tick(_ t: Double) -> [Action] {
        guard let at = holdAt, t >= at, let f = fingers[first] else { return [] }
        if trackpad {
            state = .holding
            return [.held]
        }
        state = .done
        return [.held, .rightTap(x: f.startX, y: f.startY)]
    }

    private mutating func measure() {
        let n = Double(fingers.count)
        guard n > 0 else { return }
        center = (fingers.values.reduce(0) { $0 + $1.x } / n, fingers.values.reduce(0) { $0 + $1.y } / n)
        span = 2 * fingers.values.reduce(0) { $0 + hypot($1.x - center.x, $1.y - center.y) } / n
    }
}
