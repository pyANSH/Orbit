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

struct DeviceArt: View {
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
                Ellipse().fill(.black.opacity(0.38)).frame(width: w * ground, height: h * 0.045)
                    .blur(radius: w * 0.018).offset(y: h * 0.012)
                switch form {
                case .laptop: laptop(w, h)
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

    /// How wide the shadow on the ground is.
    private var ground: CGFloat {
        switch form {
        case .laptop: 0.86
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
                .mask { VStack(spacing: 0) { Rectangle(); Rectangle().frame(height: 1) } }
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
            .shadow(color: .black.opacity(0.4), radius: w * 0.03, y: h * 0.04)
    }

    private func slab(_ w: CGFloat, _ h: CGFloat, radius: CGFloat, bezel: CGFloat) -> some View {
        panel(w, h, radius: radius, bezel: bezel)
    }

    private var light: some View { Circle().fill(Color.white.opacity(on ? 0.95 : 0.18)) }
}
