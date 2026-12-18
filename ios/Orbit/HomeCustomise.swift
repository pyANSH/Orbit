// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

// Customise Home (from Home's bar or Settings → Home look): the six looks as small drawn previews, the accents, and
// the sections, each with a reorder handle (the list is always in edit mode, iOS's way to reorder), a switch and its
// styles. Every change is saved at once (UserDefaults `home_layout`), so Home behind the sheet is already up to date.

struct HomeCustomise: View {
    @AppStorage(HomeLayout.key) private var json = ""
    @Environment(\.dismiss) private var dismiss
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var replace: HomeLook?

    var body: some View {
        let layout = HomePrefs.read(json)
        let accent = layout.accent.color
        NavigationStack {
            List {
                Section {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(alignment: .top, spacing: 8) {
                            ForEach(HomeLook.allCases, id: \.self) { look in
                                LookCard(look: look, selected: look == layout.look, changed: look == layout.look && layout.customised,
                                         accent: accent) { pick(look, layout) }
                            }
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 4)
                    }
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                } header: {
                    Text("Look")
                } footer: {
                    Text("Changes show on Home at once.")
                }
                Section {
                    AccentRow(current: layout.accent) { save(layout.withAccent($0)) }
                        .listRowBackground(Color.clear)
                } header: {
                    Text("Accent")
                } footer: {
                    Text("\(layout.accent.label): rings, charging and what is selected. Warnings keep their colours.")
                }
                Section {
                    SectionRow(setting: layout.setting(.header), accent: accent, onToggle: { _ in },
                               onStyle: { save(layout.withStyle(.header, $0)) })
                    let movable = Array(layout.blocks.dropFirst())
                    ForEach(Array(movable.enumerated()), id: \.element.block) { i, s in
                        SectionRow(setting: s, accent: accent,
                                   onToggle: { save(layout.toggle(s.block, on: $0)) },
                                   onStyle: { save(layout.withStyle(s.block, $0)) })
                            .accessibilityActions {
                                if i > 0 {
                                    Button("Move up") { save(layout.move(s.block, by: -1)) }
                                }
                                if i < movable.count - 1 {
                                    Button("Move down") { save(layout.move(s.block, by: 1)) }
                                }
                            }
                    }
                    .onMove { from, to in
                        // Indexes here skip the greeting (index 0 in the layout), which never moves.
                        guard let f = from.first else { return }
                        save(layout.moveTo(f + 1, (to > f ? to - 1 : to) + 1))
                    }
                } header: {
                    Text("Sections")
                } footer: {
                    Text("Drag a handle to reorder. Switch off what you don't need.")
                }
                Section {
                    Button { save(layout.reset()) } label: {
                        Label("Reset to \(layout.look.label)", systemImage: "arrow.counterclockwise")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderless)
                    .disabled(!layout.customised)
                }
            }
            .listStyle(.insetGrouped)
            // Always reordering: every section shows its handle (the greeting has none: it stays first).
            .environment(\.editMode, .constant(.active))
            .navigationTitle("Customise Home")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
            .alert("Replace your arrangement?", isPresented: Binding(get: { replace != nil }, set: { if !$0 { replace = nil } }),
                   presenting: replace) { look in
                Button("Use \(look.label)") { save(layout.withLook(look)); replace = nil }
                Button("Cancel", role: .cancel) { replace = nil }
            } message: { look in
                Text("Your order, switches and styles go back to how \(look.label) sets them. The accent stays.")
            }
        }
        .presentationDetents([.large])
    }

    private func save(_ l: HomeLayout) { json = HomePrefs.write(l) }

    /// Picking another look when the arrangement was changed asks first; the same look unchanged does nothing.
    private func pick(_ look: HomeLook, _ layout: HomeLayout) {
        if layout.customised { replace = look } else if look != layout.look { save(layout.withLook(look)) }
    }
}

/// A look: its drawn preview, name and what it is for; the chosen one outlined in the accent with a check.
struct LookCard: View {
    let look: HomeLook
    let selected: Bool
    let changed: Bool
    let accent: Color
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 6) {
                LookPreview(look: look, accent: accent)
                    .frame(width: 104, height: 184)
                    .background(HomeInk.page, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .stroke(selected ? accent : HomeInk.line, lineWidth: selected ? 2 : 1))
                HStack(spacing: 4) {
                    Text(look.label).font(.subheadline.weight(.semibold)).foregroundStyle(.primary).lineLimit(1)
                    Spacer(minLength: 0)
                    if selected { Image(systemName: "checkmark").font(.footnote.weight(.bold)).foregroundStyle(accent) }
                }
                Text(changed ? "Changed" : look.about)
                    .font(.caption).foregroundStyle(.secondary)
                    .lineLimit(2)
                    .frame(minHeight: 30, alignment: .topLeading)
            }
            .frame(width: 104)
            .padding(4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(look.label) look. \(look.about)" + (changed ? ". Changed" : ""))
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
    }
}

/// The six accents as round swatches; the chosen one ringed and checked.
struct AccentRow: View {
    let current: HomeAccent
    let pick: (HomeAccent) -> Void

    var body: some View {
        HStack(spacing: 0) {
            ForEach(HomeAccent.allCases, id: \.self) { a in
                let on = a == current
                Button { pick(a) } label: {
                    ZStack {
                        if on { Circle().stroke(a.color, lineWidth: 2).frame(width: 44, height: 44) }
                        Circle().fill(a.color).frame(width: on ? 32 : 36, height: on ? 32 : 36)
                        if on { Image(systemName: "checkmark").font(.footnote.weight(.bold)).foregroundStyle(HomeInk.onAccent) }
                    }
                    .frame(width: 48, height: 48)
                    .contentShape(Circle())
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(a.label)
                .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
                .frame(maxWidth: .infinity)
            }
        }
    }
}

/// One section: its name, its styles as chips and a switch. The greeting stays first and on ("Always first", no
/// switch); the list's own handle reorders the others.
struct SectionRow: View {
    let setting: BlockSetting
    let accent: Color
    let onToggle: (Bool) -> Void
    let onStyle: (String) -> Void
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        let header = setting.block == .header
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(setting.block.label).font(.body.weight(.medium)).foregroundStyle(setting.on ? .primary : .secondary)
                    if header { Text("Always first").font(.footnote).foregroundStyle(.secondary) }
                }
                Spacer(minLength: 8)
                if !header {
                    Toggle(setting.block.label, isOn: Binding(get: { setting.on }, set: { onToggle($0) }))
                        .labelsHidden()
                }
            }
            if setting.block.styles.count > 1 {
                let columns = typeSize.isAccessibilitySize ? [GridItem(.flexible())] : [GridItem(.adaptive(minimum: 92), spacing: 6)]
                LazyVGrid(columns: columns, alignment: .leading, spacing: 6) {
                    ForEach(setting.block.styles, id: \.self) { st in
                        StyleChip(label: HomeStyle.label(st), selected: st == setting.style, enabled: setting.on, accent: accent) {
                            onStyle(st)
                        }
                    }
                }
            }
        }
        .padding(.vertical, 4)
    }
}

/// A style as a chip (32 pt tall, a 44 pt touch target): filled with the accent when chosen, dimmed while the section
/// is off.
struct StyleChip: View {
    let label: String
    let selected: Bool
    let enabled: Bool
    let accent: Color
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(label)
                .font(.subheadline.weight(.medium))
                .lineLimit(1)
                .minimumScaleFactor(0.8)
                .foregroundStyle(selected ? HomeInk.onAccent : Color.primary)
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity, minHeight: 32)
                .background(selected ? accent : HomeInk.raised, in: Capsule())
                .frame(minHeight: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.5)
        .accessibilityValue(selected ? "Chosen" : "")
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
    }
}

// MARK: the drawn previews

/// A miniature of `look`'s page: each section it turns on, drawn in its style with the look's surface and corners.
struct LookPreview: View {
    let look: HomeLook
    let accent: Color

    var body: some View {
        Canvas { ctx, size in
            LookSketch(look: look, ctx: ctx, width: size.width, live: accent).draw()
        }
        .accessibilityHidden(true)
    }
}

/// Draws a look in points: bars for text, small rings for devices, panels in the look's surface.
struct LookSketch {
    let look: HomeLook
    let ctx: GraphicsContext
    let width: CGFloat
    let live: Color

    let surface = HomeInk.surface
    let raised = HomeInk.raised
    let line = HomeInk.line
    let text = Color.primary
    let muted = Color.secondary
    let warn = Color.orange
    let m: CGFloat = 7

    private var w: CGFloat { width - 2 * m }
    private var r: CGFloat { max(CGFloat(look.radius) / 4, 1.5) }

    func draw() {
        let gap: CGFloat = look.isCompact ? 4 : (look == .focus ? 8 : 6)
        var y: CGFloat = 10
        // The bar of icons.
        for i in 0..<4 { dot(width - m - 2 - CGFloat(i) * 8, y, 1.6, muted.opacity(0.5)) }
        y += 8
        let shown = look.blocks.filter(\.on)
        let half: Set<HomeBlock> = [.agents, .notes]
        var i = 0
        while i < shown.count {
            let s = shown[i]
            if look.isBoard, half.contains(s.block), i + 1 < shown.count, half.contains(shown[i + 1].block) {
                let hw = (w - 4) / 2
                panel(m, y, hw, 18, r)
                panel(m + hw + 4, y, hw, 18, r)
                bar(m + 4, y + 11, hw * 0.5, 3, muted)
                bar(m + hw + 8, y + 11, hw * 0.5, 3, muted)
                y += 18 + gap
                i += 2
                continue
            }
            y += section(s, y) + gap
            i += 1
        }
    }

    private func panel(_ x: CGFloat, _ top: CGFloat, _ pw: CGFloat, _ ph: CGFloat, _ radius: CGFloat) {
        let rect = CGRect(x: x, y: top, width: pw, height: ph)
        switch look.surface {
        case .filled:
            ctx.fill(Path(roundedRect: rect, cornerRadius: radius), with: .color(surface))
        case .outlined:
            ctx.stroke(Path(roundedRect: rect, cornerRadius: radius), with: .color(line), lineWidth: 1)
        case .flat:
            ctx.fill(Path(CGRect(x: x, y: top, width: pw, height: 1)), with: .color(line))
            ctx.fill(Path(CGRect(x: x, y: top + ph - 1, width: pw, height: 1)), with: .color(line))
        }
    }

    private func bar(_ x: CGFloat, _ top: CGFloat, _ bw: CGFloat, _ bh: CGFloat, _ color: Color) {
        ctx.fill(Path(roundedRect: CGRect(x: x, y: top, width: bw, height: bh), cornerRadius: bh / 2), with: .color(color))
    }

    private func dot(_ cx: CGFloat, _ cy: CGFloat, _ radius: CGFloat, _ color: Color) {
        ctx.fill(Path(ellipseIn: CGRect(x: cx - radius, y: cy - radius, width: 2 * radius, height: 2 * radius)), with: .color(color))
    }

    private func ring(_ cx: CGFloat, _ cy: CGFloat, _ radius: CGFloat, _ sweep: Double, _ color: Color) {
        ctx.stroke(Path(ellipseIn: CGRect(x: cx - radius, y: cy - radius, width: 2 * radius, height: 2 * radius)),
                   with: .color(line), lineWidth: 1.2)
        var arc = Path()
        arc.addArc(center: CGPoint(x: cx, y: cy), radius: radius, startAngle: .degrees(-90),
                   endAngle: .degrees(-90 + sweep), clockwise: false)
        ctx.stroke(arc, with: .color(color), lineWidth: 1.6)
    }

    /// Draws one section at `y`; returns its height.
    private func section(_ s: BlockSetting, _ y: CGFloat) -> CGFloat {
        let rowH: CGFloat = look.isCompact ? 7 : 9
        switch s.block {
        case .header:
            if s.style == HomeStyle.greeting {
                bar(m, y + 2, w * 0.62, 7, text); bar(m, y + 12, w * 0.45, 3, muted)
                return 18
            }
            if s.style == HomeStyle.title {
                bar(m, y, w * 0.5, 5, text); bar(m, y + 7, w * 0.35, 3, muted); bar(m, y + 13, w * 0.5, 6, raised)
                return 20
            }
            bar(m, y, w * 0.3, 4, text); bar(m + w * 0.34, y + 0.5, w * 0.4, 3, muted)
            return 6
        case .needs:
            panel(m, y, w, 10, r); dot(m + 5, y + 5, 2, warn); bar(m + 10, y + 3.5, w * 0.5, 3, muted)
            return 10
        case .summary:
            if s.style == HomeStyle.row {
                panel(m, y, w, 10, r)
                for k in 0..<3 { ctx.fill(Path(CGRect(x: m + w * CGFloat(k + 1) / 4, y: y + 2, width: 1, height: 6)), with: .color(line)) }
                for k in 0..<4 { bar(m + w * CGFloat(k) / 4 + 3, y + 4, w / 4 - 8, 2.5, text) }
                return 10
            }
            let across: CGFloat = look.isBoard ? 4 : 2
            let cw = (w - (across - 1) * 3) / across
            let ch: CGFloat = look.isBoard ? 11 : 12
            let rows = 4 / across
            for k in 0..<4 {
                let x = m + CGFloat(k % Int(across)) * (cw + 3)
                let top = y + CGFloat(k / Int(across)) * (ch + 3)
                panel(x, top, cw, ch, r * 0.8)
                bar(x + 3, top + 3, cw * 0.4, 3, text)
                if !look.isBoard { ring(x + cw - 6, top + ch / 2, 3, 240, live) }
            }
            return rows * ch + (rows - 1) * 3
        case .pc:
            if s.style == HomeStyle.compact {
                let h = rowH + 3
                panel(m, y, w, h, r); ring(m + 6, y + h / 2, 3.2, 360, live)
                bar(m + 12, y + h / 2 - 1.5, w * 0.35, 3, text)
                for k in 0..<3 { dot(m + w - 6 - CGFloat(k) * 7, y + h / 2, 1.6, muted) }
                return h
            }
            panel(m, y, w, 26, r); ring(m + 8, y + 8, 4.5, 360, live)
            bar(m + 16, y + 6, w * 0.4, 4, text)
            let bw = (w - 6 - 9) / 4
            for k in 0..<4 {
                ctx.fill(Path(roundedRect: CGRect(x: m + 3 + CGFloat(k) * (bw + 3), y: y + 15, width: bw, height: 8), cornerRadius: r * 0.6),
                         with: .color(raised))
            }
            return 26
        case .shortcuts:
            if s.style == HomeStyle.grid {
                let across: CGFloat = look.isBoard ? 4 : 3
                let cw = (w - (across - 1) * 3) / across
                let ch: CGFloat = look.isBoard ? cw : 12
                for k in 0..<Int(across) {
                    let x = m + CGFloat(k) * (cw + 3)
                    panel(x, y, cw, ch, r * 0.8); dot(x + cw / 2, y + ch / 2, 1.8, muted)
                }
                return ch
            }
            if s.style == HomeStyle.list {
                panel(m, y, w, 3 * rowH, r)
                for k in 0..<3 {
                    let cy = y + rowH * CGFloat(k) + rowH / 2
                    dot(m + 5, cy, 1.6, muted); bar(m + 10, cy - 1.2, w * 0.45, 2.5, text)
                }
                return 3 * rowH
            }
            for k in 0..<3 { bar(m + CGFloat(k) * (w * 0.33), y, w * 0.3, 7, raised) }
            return 7
        case .devices:
            return devices(s.style, y, rowH)
        case .agents, .notes:
            panel(m, y, w, 2 * rowH, r)
            for k in 0..<2 { bar(m + 4, y + rowH * CGFloat(k) + rowH / 2 - 1.2, w * 0.6, 2.5, k == 0 ? text : muted) }
            return 2 * rowH
        }
    }

    private func devices(_ style: String, _ y: CGFloat, _ rowH: CGFloat) -> CGFloat {
        switch style {
        case HomeStyle.rings:
            let cx = m + w / 2
            let cy = y + 26
            ring(cx, cy, 10, 260, live)
            for k in 0..<7 {
                let a = (-90 + Double(k) * 360 / 7) * Double.pi / 180
                ring(cx + 21 * CGFloat(cos(a)), cy + 21 * CGFloat(sin(a)), 4, k == 3 ? 360 : 220 + Double(k) * 15, k == 5 ? warn : live)
            }
            return 52
        case HomeStyle.cards:
            let cw = (w - 3) / 2
            for k in 0..<4 {
                let x = m + CGFloat(k % 2) * (cw + 3)
                let top = y + CGFloat(k / 2) * 15
                panel(x, top, cw, 12, r * 0.8); ring(x + 5, top + 6, 3, 200 + Double(k) * 40, live)
                bar(x + 10, top + 4.5, cw * 0.4, 3, text)
            }
            return 27
        case HomeStyle.batteries:
            panel(m, y, w, 3 * rowH, r)
            for (k, f) in [0.15, 0.6, 0.85].enumerated() {
                let cy = y + rowH * CGFloat(k) + rowH / 2
                bar(m + 3, cy - 1.2, w * 0.25, 2.5, text)
                bar(m + w * 0.35, cy - 1.2, w * 0.55, 2.5, line)
                bar(m + w * 0.35, cy - 1.2, w * 0.55 * CGFloat(f), 2.5, k == 0 ? warn : live)
            }
            return 3 * rowH
        case HomeStyle.line:
            panel(m, y, w, 10, r); ring(m + 5, y + 5, 2.8, 280, live); bar(m + 11, y + 3.5, w * 0.55, 3, text)
            return 10
        default:
            panel(m, y, w, 4 * rowH, r)
            for k in 0..<4 {
                let cy = y + rowH * CGFloat(k) + rowH / 2
                ring(m + 5, cy, 3, 160 + Double(k) * 50, k == 2 ? warn : live)
                bar(m + 11, cy - 1.2, w * 0.4, 2.5, text)
                bar(m + w - 12, cy - 1, 8, 2, live)
            }
            return 4 * rowH
        }
    }
}
