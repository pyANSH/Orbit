// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// An accessory drawn as what it is (Core/AccessoryForm), in a square. Orbithread's own drawings, as DeviceArt's are.
struct AccessoryArt: View {
    let form: AccessoryForm

    var body: some View {
        Canvas { context, size in
            // The shadow is part of the drawing: around the view, iOS would work it out for every frame of a scroll.
            var shaded = context
            shaded.addFilter(.shadow(color: .black.opacity(0.12), radius: 1, y: 0.8))
            shaded.drawLayer { layer in
                layer.scaleBy(x: size.width / 100, y: size.height / 100)
                AccessoryPen(c: layer).draw(form)
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .accessibilityHidden(true)
    }
}

/// Draws in a square of 100 by 100.
private struct AccessoryPen {
    let c: GraphicsContext

    /// From the lit edge to the shaded one.
    private static let white = [Color(white: 1), Color(white: 0.94), Color(white: 0.78)]
    private static let metal = [Color(white: 0.92), Color(white: 0.78), Color(white: 0.60)]
    private static let graphite = [Color(white: 0.50), Color(white: 0.34), Color(white: 0.22)]
    private static let black = [Color(white: 0.36), Color(white: 0.22), Color(white: 0.13)]
    private static let dark = Color(white: 0.09)

    func draw(_ form: AccessoryForm) {
        switch form {
        case .airPods: pair { $0.airPod(pro: false) }
        case .airPodsPro: pair { $0.airPod(pro: true) }
        case .earbuds: pair { $0.earbud() }
        case .airPodsMax: airPodsMax()
        case .headphones: headphones()
        case .mouse: mouse()
        case .ergonomicMouse: ergonomicMouse()
        case .flatMouse: flatMouse()
        case .trackpad: trackpad()
        case .keyboard: keyboard()
        case .controller: controller()
        case .speaker: speaker()
        case .watch: watch()
        case .phone: phone()
        case .tag: tag()
        }
    }

    // MARK: Strokes and fills

    private func fill(_ p: Path, _ colors: [Color], from: UnitPoint = .topLeading, to: UnitPoint = .bottomTrailing) {
        let r = p.boundingRect
        func at(_ u: UnitPoint) -> CGPoint { CGPoint(x: r.minX + r.width * u.x, y: r.minY + r.height * u.y) }
        c.fill(p, with: .linearGradient(Gradient(colors: colors), startPoint: at(from), endPoint: at(to)))
    }

    private func fill(_ p: Path, _ color: Color) { c.fill(p, with: .color(color)) }

    private func line(_ p: Path, _ color: Color, _ width: CGFloat) {
        c.stroke(p, with: .color(color), style: StrokeStyle(lineWidth: width, lineCap: .round, lineJoin: .round))
    }

    /// The light along the upper edge, which also parts a dark accessory from a dark panel.
    private func rim(_ p: Path, _ strength: Double = 0.45) {
        let r = p.boundingRect
        c.stroke(p, with: .linearGradient(Gradient(colors: [.white.opacity(strength), .white.opacity(strength * 0.25)]),
                                          startPoint: CGPoint(x: r.midX, y: r.minY), endPoint: CGPoint(x: r.midX, y: r.maxY)), lineWidth: 0.9)
    }

    /// The thin shade around something white, which parts it from a white panel.
    private func edge(_ p: Path) { c.stroke(p, with: .color(.black.opacity(0.16)), lineWidth: 0.7) }

    private func box(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat, _ radius: CGFloat) -> Path {
        Path(roundedRect: CGRect(x: x, y: y, width: w, height: h), cornerRadius: radius, style: .continuous)
    }

    private func oval(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat) -> Path {
        Path(ellipseIn: CGRect(x: x, y: y, width: w, height: h))
    }

    private func turned(_ degrees: Double, around p: CGPoint) -> AccessoryPen {
        var t = c
        t.translateBy(x: p.x, y: p.y)
        t.rotate(by: .degrees(degrees))
        t.translateBy(x: -p.x, y: -p.y)
        return AccessoryPen(c: t)
    }

    private var mirrored: AccessoryPen {
        var m = c
        m.translateBy(x: 100, y: 0)
        m.scaleBy(x: -1, y: 1)
        return AccessoryPen(c: m)
    }

    /// The left one, and its mirror image on the right.
    private func pair(_ one: (AccessoryPen) -> Void) {
        one(self)
        one(mirrored)
    }

    // MARK: In and over the ears

    private static let chrome: [Color] = [.gray, .white, Color(white: 0.8), Color(white: 0.32), .white]
    private static let ceramic: [Color] = [Color(white: 0.76), .white, Color(white: 0.96), Color(white: 0.74)]

    private func dome(_ shape: Path, colors: [Color], x: CGFloat, y: CGFloat, radius: CGFloat) {
        c.fill(shape, with: .radialGradient(Gradient(colors: colors), center: CGPoint(x: x, y: y),
                                            startRadius: 0, endRadius: radius))
    }

    private func airPod(pro: Bool) {
        let t = turned(pro ? 0 : 9, around: CGPoint(x: 35, y: 40))
        if pro {
            let tip = t.turned(-32, around: CGPoint(x: 15, y: 45))
            let silicone = box(4, 32, 23, 26, 12)
            tip.fill(silicone, Self.white, from: .top, to: .bottom)
            tip.edge(silicone)
            tip.fill(oval(11, 32, 14, 26), Self.metal)
        }
        let head = pro ? oval(12, 20, 35, 36) : oval(7, 15, 40, 38)
        t.dome(head, colors: [.white, Color(white: 0.96), Color(white: 0.67), Color(white: 0.84)],
               x: 26, y: 24, radius: 34)
        t.edge(head)
        let stem = box(33, 26, 13, pro ? 54 : 57, 6.5)
        t.fill(stem, Self.ceramic, from: .leading, to: .trailing)
        let end: CGFloat = pro ? 76 : 79
        t.fill(oval(34, end - 1, 11, 4), Self.chrome, from: .leading, to: .trailing)
        t.fill(box(37, end, 7, 1.7, 0.8), Self.dark)
        t.fill(box(34, 51, 1.6, 17, 0.8), .black.opacity(0.09))
        t.turned(-20, around: CGPoint(x: 38, y: 30)).fill(box(34.5, 25, 7, 11, 3.5), Self.black)
        if pro {
            t.turned(-32, around: CGPoint(x: 18, y: 46)).fill(box(16, 40, 4, 12, 2), Self.dark)
        } else {
            t.turned(-12, around: CGPoint(x: 14, y: 35)).fill(oval(9, 26, 9, 18), Self.dark)
            t.fill(oval(24, 42, 3.6, 3.6), Self.dark)
        }
    }

    private func earbud() {
        let t = turned(-14, around: CGPoint(x: 28, y: 50))
        let tip = oval(17, 60, 20, 18)
        t.fill(tip, [Color(white: 0.46), Color(white: 0.28)])
        t.rim(tip, 0.25)
        let body = oval(7, 24, 39, 45)
        t.dome(body, colors: Self.graphite + [Self.dark], x: 19, y: 34, radius: 32)
        t.rim(body)
        let touch = oval(15.5, 29, 24, 24)
        t.fill(touch, [Color(white: 0.44), Color(white: 0.20)])
        t.rim(touch, 0.3)
        t.fill(oval(25, 58, 4, 2), Self.dark)
        t.fill(oval(20, 71, 14, 5), Self.dark)
    }

    private func band(_ width: CGFloat, top: CGFloat, foot: CGFloat, inset: CGFloat) -> Path {
        var p = Path()
        p.move(to: CGPoint(x: inset, y: foot))
        p.addCurve(to: CGPoint(x: 100 - inset, y: foot), control1: CGPoint(x: inset + 1, y: top), control2: CGPoint(x: 99 - inset, y: top))
        return p.strokedPath(StrokeStyle(lineWidth: width, lineCap: .round))
    }

    private func airPodsMax() {
        let canopy = Path { p in
            p.move(to: CGPoint(x: 16, y: 26))
            p.addCurve(to: CGPoint(x: 84, y: 26), control1: CGPoint(x: 29, y: -2), control2: CGPoint(x: 71, y: -2))
            p.addCurve(to: CGPoint(x: 16, y: 26), control1: CGPoint(x: 63, y: 10), control2: CGPoint(x: 37, y: 10))
        }
        fill(canopy, Self.metal, from: .top, to: .bottom)
        var mesh = c
        mesh.clip(to: canopy)
        var threads = Path()
        for i in 0..<78 {
            let x = 15 + CGFloat(i) * 0.9
            threads.move(to: CGPoint(x: x, y: 4))
            threads.addLine(to: CGPoint(x: x + (50 - x) * 0.08, y: 27))
        }
        mesh.stroke(threads, with: .color(.black.opacity(0.3)), lineWidth: 0.35)
        let arch = Path { p in
            p.move(to: CGPoint(x: 9, y: 46))
            p.addCurve(to: CGPoint(x: 50, y: 5), control1: CGPoint(x: 10, y: 21), control2: CGPoint(x: 26, y: 5))
            p.addCurve(to: CGPoint(x: 91, y: 46), control1: CGPoint(x: 74, y: 5), control2: CGPoint(x: 90, y: 21))
        }
        let frame = arch.strokedPath(StrokeStyle(lineWidth: 5))
        fill(frame, Self.white, from: .top, to: .bottom)
        edge(frame)
        pair { p in
            let post = p.box(7.4, 45, 3.3, 10, 1.6)
            p.fill(post, Self.chrome, from: .leading, to: .trailing)
            p.fill(p.box(6.5, 44, 5, 2, 0.5), Self.metal)
            let t = p.turned(-28, around: CGPoint(x: 10, y: 54))
            let cup = p.box(3, 52, 14, 48, 7)
            t.fill(cup, [Color(white: 0.61), .white, Color(white: 0.87), Color(white: 0.52), Color(white: 0.32)],
                   from: .leading, to: .trailing)
            t.edge(cup)
            t.fill(p.box(8, 56, 0.9, 3.1, 0.45), .black.opacity(0.44))
            let pad = p.box(16, 51, 13.5, 46, 6.75)
            t.fill(pad, [Color(white: 0.28), Color(white: 0.49), Color(white: 0.64), Color(white: 0.39)],
                   from: .leading, to: .trailing)
            t.rim(pad)
            t.fill(p.oval(25, 57, 4, 33), .black.opacity(0.36))
            var fabric = t.c
            fabric.clip(to: pad)
            var weave = Path()
            for i in 0..<15 {
                let x = 16 + CGFloat(i) * 0.9
                weave.move(to: CGPoint(x: x, y: 51))
                weave.addLine(to: CGPoint(x: x, y: 97))
            }
            fabric.stroke(weave, with: .color(.white.opacity(0.15)), lineWidth: 0.32)
        }
        let crown = mirrored.turned(-28, around: CGPoint(x: 10, y: 54))
        crown.fill(box(5, 50, 6, 3.2, 1.3), Self.chrome, from: .leading, to: .trailing)
        crown.fill(oval(5, 49.8, 6, 1.8), Self.graphite)
    }

    private func headphones() {
        let frame = band(9, top: -6, foot: 49, inset: 16)
        fill(frame, Self.black, from: .top, to: .bottom)
        rim(frame)
        pair { p in
            p.fill(p.box(12, 35, 8, 18, 3), Self.graphite)
            p.fill(p.box(12, 39, 8, 2, 0.4), Self.metal)
            let t = p.turned(-14, around: CGPoint(x: 18, y: 49))
            let cushion = p.box(24, 45, 15, 43, 7)
            t.fill(cushion, [Self.dark, Color(white: 0.35), Self.dark], from: .leading, to: .trailing)
            t.rim(cushion)
            let cup = p.oval(6, 43, 24, 46)
            t.fill(cup, Self.graphite + [Self.dark], from: .leading, to: .trailing)
            t.rim(cup)
            let face = p.oval(7, 48, 15, 36)
            t.fill(face, Self.black)
            t.rim(face, 0.32)
        }
    }

    // MARK: On the desk

    private func wheel(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat) {
        fill(box(x - 1.4, y - 1.6, w + 2.8, h + 3.2, (w + 2.8) / 2), Self.dark)
        fill(box(x, y, w, h, w / 2), [Color(white: 0.45), Color(white: 0.95), Color(white: 0.45)], from: .top, to: .bottom)
        for i in 1..<5 {
            let at = y + h * CGFloat(i) / 5
            line(Path { $0.move(to: CGPoint(x: x + 1, y: at)); $0.addLine(to: CGPoint(x: x + w - 1, y: at)) }, .black.opacity(0.35), 0.6)
        }
    }

    private func mouse() {
        let body = box(25, 8, 50, 84, 25)
        dome(body, colors: Self.graphite + [Self.dark], x: 42, y: 34, radius: 72)
        rim(body, 0.7)
        fill(box(47.5, 50, 5, 2, 1), Self.dark)
        fill(oval(49, 50.4, 1.2, 1.2), .white)
        line(Path { $0.move(to: CGPoint(x: 50, y: 9)); $0.addLine(to: CGPoint(x: 50, y: 44)) }, .black.opacity(0.55), 1)
        line(Path {
            $0.move(to: CGPoint(x: 25.6, y: 42))
            $0.addQuadCurve(to: CGPoint(x: 74.4, y: 42), control: CGPoint(x: 50, y: 48))
        }, .black.opacity(0.4), 1)
        wheel(47, 19, 6, 15)
    }

    private func ergonomicMouse() {
        let body = Path { p in
            p.move(to: CGPoint(x: 32, y: 12))
            p.addCurve(to: CGPoint(x: 68, y: 11), control1: CGPoint(x: 34, y: 2), control2: CGPoint(x: 52, y: 6))
            p.addCurve(to: CGPoint(x: 80, y: 37), control1: CGPoint(x: 79, y: 14), control2: CGPoint(x: 79, y: 19))
            p.addCurve(to: CGPoint(x: 69, y: 91), control1: CGPoint(x: 81, y: 56), control2: CGPoint(x: 90, y: 79))
            p.addCurve(to: CGPoint(x: 21, y: 79), control1: CGPoint(x: 54, y: 99), control2: CGPoint(x: 43, y: 93))
            p.addCurve(to: CGPoint(x: 17, y: 46), control1: CGPoint(x: 12, y: 74), control2: CGPoint(x: 15, y: 59))
            p.addCurve(to: CGPoint(x: 32, y: 12), control1: CGPoint(x: 19, y: 34), control2: CGPoint(x: 32, y: 47))
            p.closeSubpath()
        }
        dome(body, colors: [Self.dark, Color(white: 0.23), Color(white: 0.46)], x: 32, y: 55, radius: 61)
        rim(body, 0.6)
        for i in 0..<6 {
            let x = 17 + CGFloat(i) * 2.3
            line(Path { p in
                p.move(to: CGPoint(x: x, y: 53 - CGFloat(i)))
                p.addQuadCurve(to: CGPoint(x: 24 + CGFloat(i) * 5, y: 77 + CGFloat(i) * 2.7),
                               control: CGPoint(x: x, y: 70))
            }, .white.opacity(0.09), 0.8)
        }
        let buttons = Path { p in
            p.move(to: CGPoint(x: 32, y: 41))
            p.addLine(to: CGPoint(x: 49, y: 37))
            p.addLine(to: CGPoint(x: 49, y: 15))
            p.addLine(to: CGPoint(x: 61, y: 16))
            p.addLine(to: CGPoint(x: 61, y: 38))
            p.addLine(to: CGPoint(x: 77, y: 44))
            p.addQuadCurve(to: CGPoint(x: 75, y: 16), control: CGPoint(x: 78, y: 19))
            p.addQuadCurve(to: CGPoint(x: 37, y: 8), control: CGPoint(x: 44, y: 3))
            p.addQuadCurve(to: CGPoint(x: 32, y: 41), control: CGPoint(x: 31, y: 10))
        }
        fill(buttons, Self.graphite)
        line(buttons, Self.dark, 0.65)
        line(Path { p in
            p.move(to: CGPoint(x: 55, y: 8.7))
            p.addLine(to: CGPoint(x: 55, y: 15))
        }, Self.dark, 0.8)
        wheel(51.6, 18, 7, 15)
        fill(box(52, 38, 6, 7, 1.6), Self.dark)
        fill(box(52.6, 38.6, 4.8, 5.8, 1), Self.graphite)
        wheel(29, 43, 4, 12)
        fill(box(29, 57, 4, 8, 2), Self.dark)
    }

    private func flatMouse() {
        let shell = box(26, 6, 48, 88, 24)
        fill(shell, Self.chrome, from: .leading, to: .trailing)
        edge(shell)
        let glass = box(27, 6, 46, 86, 23)
        fill(glass, Self.ceramic, from: .leading, to: .trailing)
        dome(glass, colors: [.white, .white.opacity(0.56), .clear], x: 44, y: 27, radius: 62)
        edge(glass)
    }

    private func trackpad() {
        let base = box(5, 19, 90, 63, 7)
        fill(base, Self.chrome, from: .leading, to: .trailing)
        edge(base)
        let glass = box(5, 18, 90, 61.8, 7)
        fill(glass, [.white, Color(white: 0.95), Color(white: 0.86)])
        edge(glass)
    }

    private func keyboard() {
        let body = box(2, 29, 96, 42, 4)
        fill(body, Self.graphite, from: .top, to: .bottom)
        rim(body, 0.6)
        fill(box(4, 31, 92, 37, 2), Self.dark)
        let rows: [[CGFloat]] = [
            Array(repeating: 1, count: 16),
            Array(repeating: 1, count: 13) + [2, 1],
            [1.5] + Array(repeating: 1, count: 12) + [1.5, 1],
            [1.75] + Array(repeating: 1, count: 11) + [2.25, 1],
            [2.25] + Array(repeating: 1, count: 10) + [1.75, 1, 1],
            [1.25, 1.25, 1.25, 6.25, 1, 1, 1, 1, 1, 1],
        ]
        let unit: CGFloat = 89.2 / 16, high: CGFloat = 5.8
        for (r, row) in rows.enumerated() {
            var x: CGFloat = 5.4
            for (k, wide) in row.enumerated() {
                if r == 4 && k == row.count - 1 { break }
                let arrow = (r == 4 && k == row.count - 2) || (r == 5 && k >= row.count - 3)
                let y = 31.5 + CGFloat(r) * high + (r == 0 ? 0 : 1) + (arrow ? 0.6 : 0)
                let w = wide * unit
                if r == 0 && k == 15 {
                    let dial = oval(x, y, 5.6, 5.6)
                    fill(dial, Self.chrome)
                    fill(oval(x + 0.6, y + 0.6, 4.4, 4.4), Self.black)
                    break
                }
                let key = box(x + 0.5, y + 0.2, w - 1, high - 1.6, 0.85)
                // Letters and the space bar are light, the keys around them darker.
                let light = (wide == 1 && r > 0 && r < 5 && k < row.count - (r == 4 ? 2 : 1)) || wide > 6
                fill(box(x + 0.2, y, w - 0.4, high - 0.35, 0.9), light ? Self.graphite : Self.black)
                fill(key, light ? [Color(white: 0.96), Color(white: 0.80)] : [Color(white: 0.58), Color(white: 0.44)], from: .top, to: .bottom)
                if arrow {
                    let angle: Double = r == 4 ? 0 : [-90, 180, 90][k - 7]
                    let keycap = turned(angle, around: CGPoint(x: x + w / 2, y: y + 2.4))
                    keycap.line(Path { p in
                        p.move(to: CGPoint(x: x + 1.8, y: y + 2.8))
                        p.addLine(to: CGPoint(x: x + 2.8, y: y + 1.8))
                        p.addLine(to: CGPoint(x: x + 3.8, y: y + 2.8))
                    }, .white, 0.5)
                } else if wide < 2 {
                    fill(box(x + 1.5, y + 1.2, 1.1, 0.8, 0.2), .black.opacity(0.45))
                }
                x += w
            }
        }
    }

    private func controller() {
        func half(_ p: inout Path, _ x: (CGFloat) -> CGFloat, down: Bool) {
            func at(_ a: CGFloat, _ b: CGFloat) -> CGPoint { CGPoint(x: x(a), y: b) }
            if down {
                p.addLine(to: at(38, 22))
                p.addCurve(to: at(15, 35), control1: at(30, 20), control2: at(19, 20))
                p.addCurve(to: at(5, 74), control1: at(9, 49), control2: at(4, 62))
                p.addCurve(to: at(23, 77), control1: at(6, 83), control2: at(16, 84))
                p.addCurve(to: at(38, 65), control1: at(28, 71), control2: at(31, 66))
            } else {
                p.addLine(to: at(38, 65))
                p.addCurve(to: at(23, 77), control1: at(31, 66), control2: at(28, 71))
                p.addCurve(to: at(5, 74), control1: at(16, 84), control2: at(6, 83))
                p.addCurve(to: at(15, 35), control1: at(4, 62), control2: at(9, 49))
                p.addCurve(to: at(38, 22), control1: at(19, 20), control2: at(30, 20))
            }
        }
        pair { $0.fill($0.box(20, 19, 16, 10, 5), Self.metal) }
        var body = Path()
        body.move(to: CGPoint(x: 50, y: 22))
        half(&body, { $0 }, down: true)
        half(&body, { 100 - $0 }, down: false)
        body.closeSubpath()
        fill(body, Self.white, from: .top, to: .bottom)
        edge(body)
        pair { p in
            p.line(Path { path in
                path.move(to: CGPoint(x: 9, y: 51))
                path.addQuadCurve(to: CGPoint(x: 28, y: 71), control: CGPoint(x: 19, y: 54))
            }, .black.opacity(0.14), 0.55)
        }
        for (x, y) in [(26.0, 38.0), (61.0, 54.0)] {
            fill(oval(x - 7.5, y - 7.5, 15, 15), Self.dark)
            let stick = oval(x - 5.6, y - 5.6, 11.2, 11.2)
            fill(stick, [Color(white: 0.20), Color(white: 0.44)])
            rim(stick, 0.5)
            fill(oval(x - 4.5, y - 4.5, 9, 9), Self.black)
        }
        fill(oval(32, 47, 14, 14), Self.black)
        for r in [box(36.8, 48, 4.4, 12, 0.5), box(33, 51.8, 12, 4.4, 0.5)] { fill(r, Color(white: 0.34)) }
        for (x, y) in [(74.0, 31.5), (74.0, 44.5), (67.5, 38.0), (80.5, 38.0)] {
            fill(oval(x - 3.4, y - 3.4, 6.8, 6.8), Self.dark)
            fill(oval(x - 2.8, y - 3, 5.6, 5.6), Self.graphite + [Self.dark])
        }
        fill(oval(46, 26, 8, 8), Self.black)
        fill(box(47, 44, 6, 3, 1.5), Self.graphite)
        for x in [43.0, 54.0] { fill(oval(x, 38.5, 3, 3), Color(white: 0.55)) }
    }

    // MARK: The rest

    private func speaker() {
        let body = box(23, 10, 54, 82, 17)
        fill(body, [Self.dark, Color(white: 0.45), Color(white: 0.32), Self.dark], from: .leading, to: .trailing)
        var cloth = c
        cloth.clip(to: body)
        for row in 0..<15 {
            for col in 0..<13 {
                let x = 25 + CGFloat(col) * 4.1 + (row.isMultiple(of: 2) ? 0 : 2), y = 27 + CGFloat(row) * 4.1
                cloth.fill(oval(x, y, 1.7, 1.7), with: .color(.black.opacity(0.4)))
            }
        }
        rim(body, 0.5)
        fill(oval(26, 10, 48, 14), Self.metal)
        fill(oval(27, 10.5, 46, 12), Self.dark)
        for x in [41.0, 50, 59] { fill(oval(x - 1.4, 15.8, 2.8, 2.4), Color(white: 0.8)) }
    }

    private func watch() {
        let strap = box(32, 3, 36, 94, 9)
        fill(strap, Self.black, from: .leading, to: .trailing)
        rim(strap, 0.35)
        fill(box(74, 37, 5, 12, 1.6), Self.metal)
        let body = box(24, 21, 52, 60, 16)
        fill(body, Self.chrome)
        edge(body)
        fill(box(26, 23, 48, 56, 14), [Color(white: 0.25), .black, Self.dark])
        for i in 0..<12 {
            turned(Double(i) * 30, around: CGPoint(x: 50, y: 51)).fill(box(49.4, 31, 1.2, i.isMultiple(of: 3) ? 5 : 3, 0.6), Color(white: 0.6))
        }
        let middle = CGPoint(x: 50, y: 51)
        turned(-52, around: middle).fill(box(48.7, 39, 2.6, 13, 1.3), .white)
        turned(56, around: middle).fill(box(49, 34, 2, 18, 1), .white)
        fill(oval(48, 49, 4, 4), .white)
    }

    private func phone() {
        fill(box(26, 27, 2, 12, 1), Self.metal)
        fill(box(72, 32, 2, 16, 1), Self.metal)
        let body = box(27, 4, 46, 92, 11)
        fill(body, Self.chrome)
        edge(body)
        fill(box(28.4, 5.4, 43.2, 89.2, 9.8), Self.dark)
        fill(box(30, 7, 40, 86, 8.4), [Color(white: 0.62), Color(white: 0.34)], from: .topTrailing, to: .bottomLeading)
        let screen = box(30, 7, 40, 86, 8.4)
        var glass = c
        glass.clip(to: screen)
        let wallpaper = AccessoryPen(c: glass)
        wallpaper.fill(oval(12, 33, 73, 75), [.white, Color(white: 0.36), Self.dark])
        wallpaper.fill(oval(31, 57, 68, 69), [Self.dark, Color(white: 0.68)])
        fill(box(44, 9.6, 12, 3.4, 1.7), Self.dark)
    }

    private func tag() {
        let ring = oval(14, 14, 72, 72)
        fill(ring, Self.white)
        edge(ring)
        let disc = oval(23, 23, 54, 54)
        fill(disc, Self.chrome)
        let cap = oval(24.5, 24.5, 51, 51)
        c.fill(cap, with: .conicGradient(Gradient(colors: [.gray, .white, .gray, .white, .gray]),
                                         center: CGPoint(x: 50, y: 50)))
        edge(disc)
    }
}

#Preview {
    LazyVGrid(columns: [GridItem(.adaptive(minimum: 90))]) {
        ForEach(AccessoryForm.allCases) { AccessoryArt(form: $0).padding(8) }
    }
}
