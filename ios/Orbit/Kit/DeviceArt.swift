// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// A device drawn as what it is (Core/DeviceLook), with its own wallpaper on its screen. The drawings are Orbithread's own: makers'
// product pictures aren't ours to ship. A picture someone chose for a device replaces the drawing (Devices/DevicePicture).

private extension DeviceFinish {
    /// From the lit edge to the shaded one.
    var metal: [Color] {
        switch self {
        case .silver: [Color(white: 0.93), Color(white: 0.80), Color(white: 0.64)]
        case .graphite: [Color(white: 0.55), Color(white: 0.40), Color(white: 0.28)]
        case .black: [Color(white: 0.30), Color(white: 0.19), Color(white: 0.11)]
        }
    }
    var edge: Color { self == .silver ? Color(white: 0.55) : Color(white: self == .graphite ? 0.62 : 0.42) }
    var ink: Color { self == .silver ? Color(white: 0.22) : Color(white: 0.04) }
}

struct DeviceArt: View, Equatable {
    let form: DeviceForm
    var finish: DeviceFinish = .graphite
    var wallpaper: Image?
    /// A device that sleeps or is off has a dark screen.
    var on = true

    /// Every form stands on the same line in the same box, so a row of them lines up.
    static let ratio: CGFloat = 1.6

    var body: some View {
        GeometryReader { g in
            let w = g.size.width, h = g.size.height
            ZStack(alignment: .bottom) {
                Soft(shape: Ellipse(), color: .black.opacity(0.38), blur: w * 0.018)
                    .frame(width: w * ground, height: h * 0.045).offset(y: h * 0.012)
                switch form {
                case .laptop: laptop(w, h)
                case .gamingLaptop: gamingLaptop(w, h)
                case .tower: HStack(alignment: .bottom, spacing: w * 0.035) { monitor(w * 0.72, h); tower(w * 0.2, h * 0.74) }
                case .allInOne: monitor(w * 0.8, h, chin: h * 0.1)
                case .mini: HStack(alignment: .bottom, spacing: -w * 0.07) { monitor(w * 0.76, h); box(w * 0.26, h * 0.115) }
                case .server: box(w * 0.62, h * 0.34)
                case .tablet: slab(w * 0.72, h * 0.86, radius: w * 0.04, bezel: w * 0.022)
                case .phone: slab(h * 0.45, h * 0.94, radius: w * 0.055, bezel: w * 0.01)
                }
            }
            .frame(width: w, height: h, alignment: .bottom)
        }
        .aspectRatio(Self.ratio, contentMode: .fit)
        .accessibilityHidden(true)
    }

    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.form == b.form && a.finish == b.finish && a.wallpaper == b.wallpaper && a.on == b.on
    }

    /// How wide the shadow on the ground is.
    private var ground: CGFloat {
        switch form {
        case .laptop, .gamingLaptop: 0.86
        case .tower: 0.88
        case .mini: 0.62
        case .allInOne: 0.36
        case .server: 0.6
        case .tablet: 0.68
        case .phone: 0.26
        }
    }

    private var metal: LinearGradient { LinearGradient(colors: finish.metal, startPoint: .top, endPoint: .bottom) }
    /// Across a cylinder or a bent stand: lit in the middle.
    private var metalAcross: LinearGradient {
        LinearGradient(colors: [finish.metal[2], finish.metal[0], finish.metal[1], finish.metal[2]], startPoint: .leading, endPoint: .trailing)
    }

    // MARK: The screen

    private func display(_ width: CGFloat, _ height: CGFloat, radius: CGFloat) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        return ZStack {
            Color(white: 0.03)
            if on {
                if let wallpaper {
                    wallpaper.resizable().aspectRatio(contentMode: .fill).frame(width: width, height: height)
                } else {
                    LinearGradient(colors: [Color(white: 0.42), Color(white: 0.24)], startPoint: .top, endPoint: .bottom)
                }
            }
            // Light falling on the glass.
            LinearGradient(stops: [.init(color: .white.opacity(on ? 0.10 : 0.13), location: 0), .init(color: .white.opacity(0.02), location: 0.42),
                                   .init(color: .clear, location: 0.421)], startPoint: .topTrailing, endPoint: .bottomLeading)
        }
        .frame(width: width, height: height)
        .clipShape(shape)
    }

    private func panel(_ width: CGFloat, _ height: CGFloat, radius: CGFloat, bezel: CGFloat) -> some View {
        let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
        return shape.fill(Color(white: 0.035))
            .overlay { display(width - bezel * 2, height - bezel * 2, radius: max(1, radius - bezel)) }
            .overlay { shape.strokeBorder(LinearGradient(colors: [finish.edge, finish.metal[2]], startPoint: .top, endPoint: .bottom), lineWidth: max(0.5, width * 0.0045)) }
            .frame(width: width, height: height)
    }

    // MARK: The forms

    private func laptop(_ w: CGFloat, _ h: CGFloat) -> some View {
        let lid = CGSize(width: w * 0.78, height: w * 0.78 / 1.55), deck = h * 0.05
        return VStack(spacing: 0) {
            panel(lid.width, lid.height, radius: w * 0.026, bezel: w * 0.012)
            ZStack(alignment: .top) {
                UnevenRoundedRectangle(topLeadingRadius: deck * 0.12, bottomLeadingRadius: deck * 0.85, bottomTrailingRadius: deck * 0.85, topTrailingRadius: deck * 0.12, style: .continuous)
                    .fill(metal)
                    .overlay(alignment: .top) { Rectangle().fill(.white.opacity(finish == .silver ? 0.7 : 0.3)).frame(height: max(0.5, deck * 0.09)) }
                    .overlay { // the ends turn away from the light
                        LinearGradient(stops: [.init(color: .black.opacity(0.35), location: 0), .init(color: .clear, location: 0.05), .init(color: .clear, location: 0.95), .init(color: .black.opacity(0.35), location: 1)],
                                       startPoint: .leading, endPoint: .trailing)
                            .clipShape(UnevenRoundedRectangle(bottomLeadingRadius: deck * 0.85, bottomTrailingRadius: deck * 0.85, style: .continuous))
                    }
                UnevenRoundedRectangle(bottomLeadingRadius: deck * 0.4, bottomTrailingRadius: deck * 0.4, style: .continuous)
                    .fill(LinearGradient(colors: [finish.metal[2].mix(with: .black, by: 0.35), finish.metal[1]], startPoint: .top, endPoint: .bottom))
                    .frame(width: w * 0.13, height: deck * 0.42)
            }
            .frame(width: w * 0.97, height: deck)
        }
    }

    /// A shallow view over the keyboard keeps the display square to the viewer.
    private func gamingLaptop(_ w: CGFloat, _ h: CGFloat) -> some View {
        let unit = min(w / 1000, h / 610)
        let paint = finish.metal
        let rim = finish.edge.mix(with: .white, by: 0.24)
        return ZStack(alignment: .top) {
            Canvas { context, _ in
                context.scaleBy(x: unit, y: unit)
                func shade(_ path: Path, _ colors: [Color], across: Bool = false) {
                    let box = path.boundingRect
                    let start = CGPoint(x: box.minX, y: box.minY)
                    let end = across ? CGPoint(x: box.maxX, y: box.minY) : CGPoint(x: box.minX, y: box.maxY)
                    context.fill(path, with: .linearGradient(Gradient(colors: colors), startPoint: start, endPoint: end))
                }
                func rect(_ x: CGFloat, _ y: CGFloat, _ width: CGFloat, _ height: CGFloat, _ radius: CGFloat = 0) -> Path {
                    Path(roundedRect: CGRect(x: x, y: y, width: width, height: height), cornerRadius: radius)
                }
                func oval(_ x: CGFloat, _ y: CGFloat, _ width: CGFloat, _ height: CGFloat) -> Path {
                    Path(ellipseIn: CGRect(x: x - width / 2, y: y - height / 2, width: width, height: height))
                }

                // The camera shares the bezel's outer lip.
                var lid = rect(130, 15, 740, 463, 10)
                let brow = Path { p in
                    p.addLines([CGPoint(x: 377, y: 17), CGPoint(x: 400, y: 2),
                                CGPoint(x: 600, y: 2), CGPoint(x: 623, y: 17)])
                    p.closeSubpath()
                }
                lid = lid.union(brow)
                shade(lid, [Color(white: 0.11), Color(white: 0.035), Color(white: 0.095)])
                context.stroke(lid, with: .color(rim.opacity(0.8)), lineWidth: max(3, 0.55 / unit))
                shade(oval(500, 15, 15, 15), [.black, .gray])
                context.fill(oval(500, 15, 11, 11), with: .color(.black))
                context.fill(oval(499, 14, 5, 5), with: .color(Color(white: 0.52)))
                for x: CGFloat in [447, 470, 530, 553] {
                    context.fill(oval(x, 15, 5, 5), with: .color(.black))
                }

                // Hinge barrels bridge the recessed strip behind the keyboard.
                shade(rect(136, 470, 728, 15, 3), [.black, paint[2]])
                for x: CGFloat in [188, 746] {
                    context.fill(rect(x - 2, 451, 70, 29, 3), with: .color(.black))
                    shade(rect(x, 454, 66, 28, 2), [rim, paint[2], paint[0], paint[1], paint[2]])
                }
                // Everything on the deck follows its perspective: `u` runs from its left side (-1) to its right one (1) at any depth.
                let back: CGFloat = 482, front: CGFloat = 580
                func onDeck(_ u0: CGFloat, _ u1: CGFloat, _ y0: CGFloat, _ y1: CGFloat) -> Path {
                    func half(_ y: CGFloat) -> CGFloat { 370 + (y - back) / (front - back) * 107 }
                    return Path { p in
                        p.addLines([CGPoint(x: 500 + u0 * half(y0), y: y0), CGPoint(x: 500 + u1 * half(y0), y: y0),
                                    CGPoint(x: 500 + u1 * half(y1), y: y1), CGPoint(x: 500 + u0 * half(y1), y: y1)])
                        p.closeSubpath()
                    }
                }
                let deck = onDeck(-1, 1, back, front)
                let palm = paint[1].mix(with: .white, by: finish == .black ? 0.12 : 0.02)
                shade(deck, [paint[0], palm, palm, paint[0]], across: true)
                context.stroke(deck, with: .color(rim), lineWidth: 2)
                context.fill(oval(500, 489, 31, 8), with: .color(.black))
                context.stroke(oval(500, 489, 27, 7), with: .color(on ? .white : rim), lineWidth: 2)

                // The last four units of each row are the number pad.
                let rows: [[CGFloat]] = [
                    Array(repeating: 1, count: 19),
                    [1] + Array(repeating: 1, count: 12) + [2, 1, 1, 1, 1],
                    [1.5] + Array(repeating: 1, count: 12) + [1.5, 1, 1, 1, 1],
                    [1.75] + Array(repeating: 1, count: 11) + [2.25, 1, 1, 1, 1],
                    [2.25] + Array(repeating: 1, count: 10) + [2.75, 1, 1, 1, 1],
                    [1.5, 1, 1, 1, 5.5, 1, 1, 1, 1, 1, 2, 1, 1]
                ]
                var y: CGFloat = 496
                for (row, keys) in rows.enumerated() {
                    let height = 5 + CGFloat(row) * 0.25, unitKey: CGFloat = 1.88 / 19
                    var u: CGFloat = -0.94
                    for size in keys {
                        let key = onDeck(u + 0.004, u + unitKey * size - 0.004, y, y + height)
                        context.fill(key, with: .color(Color(white: 0.075)))
                        context.stroke(key, with: .color(.white.opacity(on ? 0.64 : 0.12)), style: StrokeStyle(lineWidth: 0.9, lineJoin: .round))
                        u += unitKey * size
                    }
                    y += height + 1.1
                }
                let pad = onDeck(-0.585, 0.13, 541, 575)
                context.fill(pad, with: .color(.black.opacity(0.07)))
                context.stroke(pad, with: .color(.black.opacity(0.5)), style: StrokeStyle(lineWidth: 1.5, lineJoin: .round))

                // A narrow front lip over a bevel that recedes into shadow.
                let bevel = Path { p in
                    p.addLines([CGPoint(x: 25, y: 588), CGPoint(x: 975, y: 588),
                                CGPoint(x: 940, y: 604), CGPoint(x: 60, y: 604)])
                    p.closeSubpath()
                }
                shade(bevel, [paint[2], paint[2].mix(with: .black, by: 0.7)])
                shade(rect(23, 579, 954, 12, 4), [rim, paint[1], paint[2]])
                for x: CGFloat in [110, 800] {
                    context.fill(rect(x, 604, 90, 6, 2), with: .color(Color(white: 0.05)))
                }
            }
            display(712 * unit, 712 * unit * 9 / 16, radius: 2 * unit)
                .padding(.top, 28 * unit)
        }
        .frame(width: 1000 * unit, height: 610 * unit)
    }

    private func monitor(_ w: CGFloat, _ h: CGFloat, chin: CGFloat = 0) -> some View {
        let screenHeight = w / 1.68
        return ZStack(alignment: .bottom) {
            VStack(spacing: 0) {
                Rectangle().fill(metalAcross).frame(width: w * 0.15, height: h * 0.16)
                    .overlay(alignment: .top) { LinearGradient(colors: [.black.opacity(0.5), .clear], startPoint: .top, endPoint: .bottom).frame(height: h * 0.07) }
                RoundedRectangle(cornerRadius: h * 0.01, style: .continuous).fill(metal).frame(width: w * 0.34, height: h * 0.026)
            }
            VStack(spacing: 0) {
                if chin > 0 {
                    panel(w, screenHeight, radius: w * 0.022, bezel: w * 0.013)
                        .padding(.bottom, -w * 0.022)
                    UnevenRoundedRectangle(bottomLeadingRadius: w * 0.022, bottomTrailingRadius: w * 0.022, style: .continuous).fill(metal).frame(width: w, height: chin)
                } else {
                    panel(w, screenHeight, radius: w * 0.02, bezel: w * 0.011)
                }
            }
            .padding(.bottom, h * 0.13)
        }
    }

    private func tower(_ w: CGFloat, _ h: CGFloat) -> some View {
        let shape = RoundedRectangle(cornerRadius: w * 0.09, style: .continuous)
        return shape.fill(LinearGradient(colors: [finish.metal[1], finish.metal[2]], startPoint: .topLeading, endPoint: .bottomTrailing))
            .overlay {
                VStack(spacing: h * 0.022) {
                    ForEach(0..<13, id: \.self) { _ in Capsule().fill(finish.ink.opacity(0.75)).frame(height: h * 0.014) }
                }
                .padding(.horizontal, w * 0.17)
                .padding(.top, h * 0.2)
                .frame(maxHeight: .infinity, alignment: .top)
            }
            .overlay(alignment: .top) {
                HStack {
                    Capsule().fill(finish.ink).frame(width: w * 0.2, height: h * 0.014)
                    Spacer()
                    light.frame(width: w * 0.075, height: w * 0.075)
                }
                .padding(.horizontal, w * 0.17)
                .padding(.top, h * 0.085)
            }
            .overlay { shape.strokeBorder(LinearGradient(colors: [finish.edge, finish.metal[2]], startPoint: .top, endPoint: .bottom), lineWidth: max(0.5, w * 0.02)) }
            .frame(width: w, height: h)
    }

    private func box(_ w: CGFloat, _ h: CGFloat) -> some View {
        let shape = RoundedRectangle(cornerRadius: h * 0.22, style: .continuous)
        return shape.fill(metal)
            .overlay {
                HStack(spacing: w * 0.05) {
                    ForEach(0..<2, id: \.self) { _ in Capsule().fill(finish.ink).frame(width: h * 0.07, height: h * 0.27) }
                    Spacer()
                    light.frame(width: h * 0.09, height: h * 0.09)
                }
                .padding(.horizontal, w * 0.13)
            }
            .overlay { shape.strokeBorder(LinearGradient(colors: [.white.opacity(finish == .silver ? 0.8 : 0.35), .clear], startPoint: .top, endPoint: .center), lineWidth: max(0.5, h * 0.03)) }
            .frame(width: w, height: h)
            .background { Soft(shape: shape, color: .black.opacity(0.4), blur: w * 0.03).offset(y: h * 0.04) }
    }

    private func slab(_ w: CGFloat, _ h: CGFloat, radius: CGFloat, bezel: CGFloat) -> some View {
        panel(w, h, radius: radius, bezel: bezel)
    }

    private var light: some View { Circle().fill(Color.white.opacity(on ? 0.95 : 0.18)) }
}

/// A blurred shape, for a shadow. Drawn once: a blurred or shadowed view is worked out again for every frame of a scroll.
private struct Soft<S: Shape>: View {
    let shape: S
    let color: Color
    let blur: CGFloat

    var body: some View {
        let room = blur * 3
        Canvas { context, size in
            var c = context
            c.addFilter(.blur(radius: blur))
            c.fill(shape.path(in: CGRect(origin: .zero, size: size).insetBy(dx: room, dy: room)), with: .color(color))
        }
        .padding(-room)
    }
}
