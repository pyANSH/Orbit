// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Where the PC's picture sits on the phone: fitted into the view, then zoomed (1–5×) and moved. Points are the
/// view's own (points, not pixels); picture positions are 0..1 of the picture, as input events want them.
struct PictureLayout: Equatable {
    struct Rect: Equatable {
        var x, y, w, h: Double
        var maxX: Double { x + w }
        var maxY: Double { y + h }
    }

    var viewW: Double = 0
    var viewH: Double = 0
    var picW: Double = 16
    var picH: Double = 9
    var zoom: Double = 1
    var offX: Double = 0
    var offY: Double = 0
    /// While the keyboard is open in landscape: the view's height without it. The picture keeps that size (it would
    /// shrink to a stamp) and the view shows the part with the pointer.
    var fullH: Double = 0

    static let maxZoom = 5.0

    /// The picture fitted into the view at zoom 1, centred.
    var fit: Rect {
        guard viewW > 0, viewH > 0, picW > 0, picH > 0 else { return Rect(x: 0, y: 0, w: viewW, h: viewH) }
        let s = min(viewW / picW, max(viewH, fullH) / picH)
        let w = picW * s, h = picH * s
        return Rect(x: (viewW - w) / 2, y: (viewH - h) / 2, w: w, h: h)
    }

    /// Where the picture is drawn now.
    var shown: Rect {
        let f = fit
        return Rect(x: f.x + offX, y: f.y + offY, w: f.w * zoom, h: f.h * zoom)
    }

    /// A view point as 0..1 of the picture (clamped); nil outside it by more than a finger's width.
    func picturePoint(_ px: Double, _ py: Double) -> (Double, Double)? {
        let r = shown
        guard r.w > 0, r.h > 0, px >= r.x - 24, px <= r.maxX + 24, py >= r.y - 24, py <= r.maxY + 24 else { return nil }
        return (min(max((px - r.x) / r.w, 0), 1), min(max((py - r.y) / r.h, 0), 1))
    }

    /// A picture position (0..1) as a view point.
    func viewPoint(_ x: Double, _ y: Double) -> (Double, Double) {
        let r = shown
        return (r.x + x * r.w, r.y + y * r.h)
    }

    /// Zooms by factor around a view point (the fingers' centre), which stays where it is.
    mutating func zoom(by factor: Double, at cx: Double, _ cy: Double) {
        let old = shown
        let z = min(max(zoom * factor, 1), Self.maxZoom)
        guard old.w > 0, old.h > 0 else { zoom = z; return }
        let rx = (cx - old.x) / old.w, ry = (cy - old.y) / old.h
        zoom = z
        let f = fit
        offX = cx - rx * f.w * z - f.x
        offY = cy - ry * f.h * z - f.y
        clamp()
    }

    mutating func pan(_ dx: Double, _ dy: Double) {
        offX += dx
        offY += dy
        clamp()
    }

    /// Keeps a zoomed picture covering the view (a smaller one centred).
    mutating func clamp() {
        let f = fit
        let w = f.w * zoom, h = f.h * zoom
        offX = w <= viewW ? (viewW - w) / 2 - f.x : min(max(offX, viewW - w - f.x), -f.x)
        offY = h <= viewH ? (viewH - h) / 2 - f.y : min(max(offY, viewH - h - f.y), -f.y)
    }

    /// The picture is larger than the view (zoomed in, or the keyboard covers part of it).
    var isCropped: Bool { shown.w > viewW + 0.5 || shown.h > viewH + 0.5 }

    /// Moves a zoomed view just enough that a picture position (the trackpad pointer) stays inside it, margin
    /// points from the edge.
    mutating func follow(_ x: Double, _ y: Double, margin: Double = 40) {
        guard isCropped else { return }
        let margin = min(margin, viewW / 4, viewH / 4)
        let (px, py) = viewPoint(x, y)
        if px < margin { offX += margin - px } else if px > viewW - margin { offX -= px - (viewW - margin) }
        if py < margin { offY += margin - py } else if py > viewH - margin { offY -= py - (viewH - margin) }
        clamp()
    }

    mutating func reset() {
        zoom = 1
        offX = 0
        offY = 0
    }
}

/// Sticky modifiers of the keyboard panel: a tap holds one for the next key, a second tap locks it, a third lets
/// go.
struct StickyMods: Equatable {
    private(set) var state: [String: Int] = [:] // key name → 1 once, 2 locked

    var active: [String] { ScreenEvents.modOrder.filter { (state[$0] ?? 0) > 0 } }

    func level(_ k: String) -> Int { state[k] ?? 0 }

    mutating func tap(_ k: String) {
        let n = ((state[k] ?? 0) + 1) % 3
        state[k] = n == 0 ? nil : n
    }

    /// Drops the one-shot modifiers after a key, character or click used them.
    mutating func consume() { state = state.filter { $0.value == 2 } }

    /// events wrapped in keydown / keyup of the active modifiers (Ctrl+click, Shift+click), using them up. also: those
    /// held on a connected keyboard.
    mutating func wrap(_ events: [InputEvent], also: Set<String> = []) -> [InputEvent] {
        let m = ScreenEvents.modOrder.filter { active.contains($0) || also.contains($0) }
        guard !m.isEmpty else { return events }
        consume()
        return m.map(ScreenEvents.keyDown) + events + m.reversed().map(ScreenEvents.keyUp)
    }

    /// What one typed string sends: with modifiers each character becomes a combo ("ctrl+c"); without, text (a
    /// new line is Enter).
    mutating func typed(_ s: String) -> [InputEvent] {
        let m = active
        if !m.isEmpty {
            var out: [InputEvent] = []
            for c in s {
                if let k = ScreenEvents.comboKey(c) {
                    out.append(ScreenEvents.key(ScreenEvents.combo(m, k, upper: c.isUppercase)))
                } else {
                    out += ScreenEvents.texts(String(c))
                }
            }
            consume()
            return out
        }
        var out: [InputEvent] = []
        var run = ""
        for c in s {
            if c == "\n" || c == "\r" {
                out += ScreenEvents.texts(run)
                run = ""
                out.append(ScreenEvents.key("enter"))
            } else {
                run.append(c)
            }
        }
        out += ScreenEvents.texts(run)
        return out
    }

    /// A special key with the active modifiers ("ctrl+shift+tab").
    mutating func key(_ k: String) -> InputEvent {
        let e = ScreenEvents.key(ScreenEvents.combo(active, k))
        consume()
        return e
    }
}
