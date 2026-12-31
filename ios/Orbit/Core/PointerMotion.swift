// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// How a finger on the trackpad turns into pointer movement and scrolling on the PC (docs/PROTOCOL.md 15).
// The numbers to adjust when the trackpad feels wrong are the constants of PointerSpeed and ScrollSteps.

/// What the person chose in the viewer's Trackpad settings; kept on this iPhone.
struct PadSettings: Equatable {
    /// Multiplies the pointer's movement and the scrolling: 1 = as designed.
    var pointer = 1.0
    var scrolling = 1.0
    /// The page follows the fingers. Off: like a mouse wheel, fingers down scrolls down.
    var natural = true

    static let range = 0.4...2.5

    static func clamped(_ v: Double) -> Double { v.isFinite && v > 0 ? min(max(v, range.lowerBound), range.upperBound) : 1 }
}

/// Pointer acceleration: a slow finger moves the pointer precisely, a fast one takes it across the screen.
///
/// The PC's picture counts as `screen` points long, whatever its resolution and however large it is drawn. So the
/// same swipe covers the same part of the PC's screen in portrait, in landscape and without the picture. A picture
/// zoomed in past that size sets the speed itself, which makes the pointer finer the closer you look.
struct PointerSpeed {
    /// The PC screen's long side, in the points a finger moves.
    static let screen = 1600.0
    /// Pointer points per finger point below `slowAt`, and above `fastAt` (finger points per second).
    static let slow = 0.9
    static let fast = 5.0
    static let slowAt = 60.0
    static let fastAt = 1000.0
    /// The finger's speed is averaged over about this long, so one late touch doesn't make the pointer jump.
    static let smoothing = 0.04

    var setting = 1.0
    private var speed: Double?

    init(setting: Double = 1) { self.setting = setting }

    static func gain(at speed: Double) -> Double {
        let t = min(max((speed - slowAt) / (fastAt - slowAt), 0), 1)
        return slow + (fast - slow) * t * t * (3 - 2 * t)
    }

    /// A new touch: the last one's speed doesn't carry over.
    mutating func reset() { speed = nil }

    /// How far the pointer goes, in points of a screen `PointerSpeed.screen` long, for a finger that moved (dx, dy)
    /// in dt seconds.
    mutating func move(_ dx: Double, _ dy: Double, dt: Double) -> (Double, Double) {
        let t = min(max(dt, 0.001), 0.1)
        let now = hypot(dx, dy) / t
        let s = speed.map { $0 + (now - $0) * (1 - exp(-t / Self.smoothing)) } ?? now
        speed = s
        let g = Self.gain(at: s) * setting
        return (dx * g, dy * g)
    }

    /// That movement as a part (0..1) of the picture, which is `long` points long as drawn now.
    static func part(_ d: Double, of side: Double, long: Double) -> Double {
        guard side > 0, long > 0 else { return 0 }
        return d / (max(screen, long) * side / long)
    }
}

/// Whole steps out of movement that comes in fractions; what is left over counts next time.
struct Steps {
    private var x = 0.0
    private var y = 0.0

    mutating func add(_ dx: Double, _ dy: Double) -> (Int, Int) {
        x += dx
        y += dy
        let nx = Int(x), ny = Int(y)
        x -= Double(nx)
        y -= Double(ny)
        return (nx, ny)
    }

    mutating func reset() { x = 0; y = 0 }
}

/// Two fingers to the PC's wheel: smooth where the PC takes it (`info.wheel`), else whole notches.
struct ScrollSteps {
    /// Finger points for one wheel notch. A notch is about 100 pixels on Windows and 40 points on a Mac.
    static let perNotch = 24.0
    static let perNotchMac = 20.0
    /// A Mac without smooth scrolling moves one line (10 points) for each notch.
    static let perLineMac = 6.0

    var settings: PadSettings
    /// "wheel" units to a notch; 0 = whole notches only.
    var fine: Int
    var mac: Bool
    private var steps = Steps()

    init(settings: PadSettings = PadSettings(), fine: Int = 0, mac: Bool = false) {
        self.settings = settings
        self.fine = fine
        self.mac = mac
    }

    /// The event for fingers that moved (dx, dy); nil while it is less than a step.
    mutating func add(_ dx: Double, _ dy: Double) -> InputEvent? {
        let points = mac ? (fine > 0 ? Self.perNotchMac : Self.perLineMac) : Self.perNotch
        let k = settings.scrolling * Double(max(fine, 1)) / points * (settings.natural ? 1 : -1)
        // The page follows the fingers: down = wheel up (dy > 0), right = to the left (dx < 0).
        let (x, y) = steps.add(-dx * k, dy * k)
        guard x != 0 || y != 0 else { return nil }
        return fine > 0 ? ScreenEvents.wheel(y, dx: x) : ScreenEvents.scroll(y, dx: x)
    }

    mutating func reset() { steps.reset() }
}

/// Scrolling that goes on after the fingers left, slowing down like a page on the iPhone.
struct ScrollMomentum {
    /// The speed falls to 37 % in this many seconds.
    static let decay = 0.35
    /// Slower fingers than this stop where they are; the glide ends below `least` (points per second).
    static let start = 220.0
    static let least = 25.0

    private(set) var vx: Double
    private(set) var vy: Double

    init?(vx: Double, vy: Double) {
        guard vx.isFinite, vy.isFinite, hypot(vx, vy) >= Self.start else { return nil }
        self.vx = vx
        self.vy = vy
    }

    /// The movement of the next dt seconds; nil when it has stopped.
    mutating func step(_ dt: Double) -> (Double, Double)? {
        guard hypot(vx, vy) >= Self.least else { return nil }
        let keep = exp(-min(max(dt, 0), 0.1) / Self.decay)
        let travel = Self.decay * (1 - keep)
        let d = (vx * travel, vy * travel)
        vx *= keep
        vy *= keep
        return d
    }
}
