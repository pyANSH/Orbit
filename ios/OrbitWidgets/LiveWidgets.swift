// SPDX-License-Identifier: GPL-3.0-or-later
import AppIntents
import SwiftUI
import WidgetKit

// Now playing, Clock, Ticker and Find. Each has a small size, the one StandBy shows on a charging iPhone on its side.
// The clock and a song's progress are drawn by iOS from times, so they move between two refreshes.

struct LiveEntry: TimelineEntry {
    var date: Date
    var snapshot: SharedSnapshot?
    /// When a PC last sent the list.
    var updated = Date()
    var off = false
    var page = 0
    var ringing: Set<String> = []
    /// This iPhone with its battery as it is now.
    var phone: Device?

    var batteries: [Device] { WidgetCards.batteries(devices, phone: phone) }
    var age: ReportAge { ReportAge(updated: updated, now: date) }
    var devices: [Device] { snapshot?.devices ?? [] }
    var paired: Set<String> { Set((snapshot?.agents ?? []).map(\.id)) }
    var player: Device? { WidgetCards.player(devices, paired: paired) }
    var ringable: [Device] { WidgetCards.ringable(devices, paired: paired, phoneId: snapshot?.phoneId ?? "") }
    var cards: [WidgetCard] {
        WidgetCards.cards(devices, phoneId: snapshot?.phoneId ?? "", media: Features.isOn("media"))
    }

    static func sample(_ date: Date = Date()) -> LiveEntry {
        let song = Media(app: "Music", title: "Weightless", artist: "Marconi Union", state: "playing", positionMs: 121_000,
                         durationMs: 485_000, at: IDs.iso(date), canPrev: true, canNext: true)
        return LiveEntry(date: date, snapshot: SharedSnapshot(
            phoneId: "", agents: [PairedAgent(id: "desk", name: "Desk", host: "", port: 0), PairedAgent(id: "lap", name: "Laptop", host: "", port: 0)],
            devices: [Device(id: "desk", name: "Desk", kind: "pc", agent: true, online: true, actions: ["ring"], media: song),
                      Device(id: "lap", name: "Laptop", kind: "laptop", agent: true, online: true, battery: Battery(level: 24), actions: ["ring"]),
                      Device(id: "tab", name: "Tablet", kind: "tablet", online: true, battery: Battery(level: 80, charging: true), actions: ["ring"]),
                      Device(id: "buds", name: "Earbuds", kind: "earbuds", source: "accessory", online: true, battery: Battery(level: 65),
                             parentId: "desk", connected: true, actions: ["ring"])],
            scenes: [], at: date), updated: date,
            phone: Device(id: "me", name: "iPhone", kind: "phone", os: "ios", online: true, battery: Battery(level: 91)))
    }
}

struct LiveProvider: TimelineProvider {
    enum Kind { case playing, clock, ticker, find, rings, bars }
    let kind: Kind

    func placeholder(in context: Context) -> LiveEntry { .sample() }

    func getSnapshot(in context: Context, completion: @escaping (LiveEntry) -> Void) {
        let off = AppGroup.readSwitches()
        let saved = AppGroup.load()
        guard !context.isPreview || (!off && saved != nil) else { return completion(.sample()) }
        Task { completion(entry(saved, off: off, now: Date(), phone: await phone())) }
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<LiveEntry>) -> Void) {
        Task {
            guard !AppGroup.readSwitches() else {
                completion(Timeline(entries: [LiveEntry(date: Date(), off: true)], policy: .never))
                return
            }
            var snap = AppGroup.load()
            if let saved = snap, let list = await OrbitProvider.fetch(saved) {
                let now = Date()
                snap?.devices = list
                snap?.at = now
                for d in list where d.isAgent && d.isOnline { snap?.seenAt?[d.id] = now.timeIntervalSince1970 }
            }
            let now = Date()
            let phone = await phone()
            let first = entry(snap, off: false, now: now, phone: phone)
            var next = now.addingTimeInterval(900)
            // iOS may refresh later than asked: the later entries let the widget say how old its report is.
            var dates = [1800, 3600, 7200].map { now.addingTimeInterval($0) }
            switch kind {
            case .playing: next = SongSpan.reload(first.player?.media, heard: first.updated, now: now)
            case .ticker: dates = WidgetCards.turns(after: now, count: 24)
            case .find: dates += Ringing.until(now: now).values
            case .clock, .rings, .bars: break
            }
            let later = dates.sorted().map { date in entry(snap, off: false, now: date, phone: phone) }
            completion(Timeline(entries: [first] + later, policy: .after(next)))
        }
    }

    @MainActor private func phone() -> Device? {
        guard kind == .rings || kind == .bars else { return nil }
        let own = UIDevice.current
        own.isBatteryMonitoringEnabled = true
        guard own.batteryLevel >= 0 else { return nil }
        let charging = own.batteryState == .charging || own.batteryState == .full
        return Device(id: AppGroup.load()?.phoneId ?? "", name: "iPhone", kind: "phone", os: "ios", online: true,
                      battery: Battery(level: Int((own.batteryLevel * 100).rounded()), charging: charging))
    }

    private func entry(_ snap: SharedSnapshot?, off: Bool, now: Date, phone: Device?) -> LiveEntry {
        var e = LiveEntry(date: now, snapshot: snap, off: off, phone: phone)
        if let snap {
            let shown = kind == .playing ? e.player.map { [$0] } ?? [] : snap.devices.filter(\.isAgent)
            e.updated = WidgetReport.updated(devices: shown.filter(\.isOnline), seenAt: snap.seenAt, fallback: snap.at)
        }
        if kind == .ticker { e.page = WidgetCards.page(at: now, offset: NextCardIntent.offset) }
        if kind == .find { e.ringing = Set(Ringing.until(now: now).keys) }
        return e
    }
}

struct NowPlayingWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "now.playing", provider: LiveProvider(kind: .playing)) { LiveWidgetView(entry: $0, kind: .playing) }
            .configurationDisplayName("Now playing")
            .description("What your PCs play, with play, pause and skip.")
            .supportedFamilies([.systemSmall, .systemMedium, .accessoryRectangular])
    }
}

struct ClockWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "clock", provider: LiveProvider(kind: .clock)) { LiveWidgetView(entry: $0, kind: .clock) }
            .configurationDisplayName("Clock and devices")
            .description("The time, with what matters most on your devices.")
            .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct TickerWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "ticker", provider: LiveProvider(kind: .ticker)) { LiveWidgetView(entry: $0, kind: .ticker) }
            .configurationDisplayName("Ticker")
            .description("Batteries, music and PCs that went offline, one after the other. Tap for the next.")
            .supportedFamilies([.systemSmall, .systemMedium, .accessoryRectangular, .accessoryInline])
    }
}

struct FindWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "find", provider: LiveProvider(kind: .find)) { LiveWidgetView(entry: $0, kind: .find) }
            .configurationDisplayName("Find")
            .description("Ring a PC, a phone or earbuds.")
            .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct LiveWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: LiveEntry
    let kind: LiveProvider.Kind

    var body: some View {
        LiveWidgetContent(entry: entry, kind: kind, family: family)
            .containerBackground(.fill.tertiary, for: .widget)
    }
}

struct LiveWidgetContent: View {
    let entry: LiveEntry
    let kind: LiveProvider.Kind
    let family: WidgetFamily

    var body: some View {
        // The time doesn't need a PC, so the clock stays a clock whatever else is wrong.
        if kind == .clock { ClockFace(entry: entry, wide: family == .systemMedium) }
        else if entry.off { WidgetNote(text: OrbitOff.message) }
        else if entry.snapshot == nil || entry.paired.isEmpty { WidgetNote(text: "Open Orbithread and pair a PC to see it here.") }
        else {
            switch kind {
            case .playing: NowPlayingFace(entry: entry, family: family)
            case .ticker: TickerFace(entry: entry, family: family)
            case .find: FindFace(entry: entry, wide: family == .systemMedium)
            case .rings: BatteryRingsFace(entry: entry, wide: family == .systemMedium)
            case .bars: BatteryBarsFace(entry: entry, wide: family == .systemMedium)
            case .clock: EmptyView()
            }
        }
    }
}

private extension WidgetCard.Tone {
    var color: Color {
        switch self {
        case .plain: return .secondary
        case .good: return .green
        case .warn: return .orange
        case .low: return .red
        }
    }
}

// MARK: Now playing

private struct NowPlayingFace: View {
    let entry: LiveEntry
    let family: WidgetFamily

    var body: some View {
        if !Features.isOn("media") {
            WidgetNote(text: "Media is off in Features.")
        } else if let d = entry.player, let m = d.media {
            let title = m.title?.isEmpty == false ? m.title! : m.app ?? "Playing"
            let artist = m.artist ?? ""
            switch family {
            case .accessoryRectangular:
                VStack(alignment: .leading, spacing: 0) {
                    Label(title, systemImage: m.isPlaying ? "play.fill" : "pause.fill").font(.headline).widgetAccentable()
                    if !artist.isEmpty { Text(artist) }
                    Text(d.name).foregroundStyle(.secondary)
                }
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
            case .systemMedium:
                HStack(spacing: 14) {
                    cover(m, d, side: 104)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(title).font(.headline).lineLimit(2)
                            Spacer(minLength: 4)
                            age
                        }
                        Text([artist, d.name].filter { !$0.isEmpty }.joined(separator: " · ")).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                        Spacer(minLength: 2)
                        progress(m)
                        controls(m, d)
                    }
                }
            default:
                VStack(alignment: .leading, spacing: 0) {
                    HStack(alignment: .top) {
                        cover(m, d, side: 44)
                        Spacer(minLength: 6)
                        VStack(alignment: .trailing, spacing: 0) {
                            Text(d.name).font(.caption2).foregroundStyle(.secondary)
                            age
                        }
                    }
                    Spacer(minLength: 4)
                    Text(title).font(.subheadline.weight(.semibold))
                    if !artist.isEmpty { Text(artist).font(.caption).foregroundStyle(.secondary) }
                    Spacer(minLength: 4)
                    controls(m, d)
                }
                .lineLimit(1)
            }
        } else {
            WidgetNote(text: "Nothing is playing on your PCs.")
        }
    }

    private var age: some View { ReportAge(updated: entry.updated, now: entry.date) }

    private func cover(_ m: Media, _ d: Device, side: CGFloat) -> some View {
        Group {
            if let data = m.artData, let image = UIImage(data: data) {
                Image(uiImage: image).resizable().widgetAccentedRenderingMode(.fullColor).scaledToFill()
            } else {
                Rectangle().fill(.quaternary)
                    .overlay { Image(systemName: "music.note").font(.system(size: side * 0.4)).foregroundStyle(.secondary) }
            }
        }
        .frame(width: side, height: side)
        .clipShape(.rect(cornerRadius: side * 0.16))
        .accessibilityHidden(true)
    }

    @ViewBuilder private func progress(_ m: Media) -> some View {
        if let span = SongSpan(m, heard: entry.updated) {
            Group {
                if m.isPlaying {
                    ProgressView(timerInterval: span.start...span.end, countsDown: false) { EmptyView() } currentValueLabel: { EmptyView() }
                } else {
                    ProgressView(value: entry.updated.timeIntervalSince(span.start), total: span.end.timeIntervalSince(span.start))
                }
            }
            .tint(.primary)
            .accessibilityLabel("Playback position")
        }
    }

    private func controls(_ m: Media, _ d: Device) -> some View {
        HStack(spacing: 0) {
            button("previous", "backward.fill", "Previous", d, size: 17, enabled: m.canPrev ?? false)
            button("play_pause", m.isPlaying ? "pause.circle.fill" : "play.circle.fill", m.isPlaying ? "Pause" : "Play", d, size: 34)
            button("next", "forward.fill", "Next", d, size: 17, enabled: m.canNext ?? false)
        }
    }

    private func button(_ action: String, _ symbol: String, _ name: String, _ d: Device, size: CGFloat, enabled: Bool = true) -> some View {
        Button(intent: MediaIntent(pc: d.id, action: action)) {
            Image(systemName: symbol).font(.system(size: size)).frame(maxWidth: .infinity, minHeight: 38).contentShape(.rect)
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.3)
        .accessibilityLabel(name)
    }
}

// MARK: Clock

private struct ClockFace: View {
    let entry: LiveEntry
    let wide: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if wide {
                HStack(alignment: .firstTextBaseline) {
                    time
                    Spacer(minLength: 8)
                    VStack(alignment: .trailing, spacing: 0) { day; age }
                }
            } else {
                time
                HStack(alignment: .firstTextBaseline) { day; Spacer(minLength: 4); age }
            }
            Spacer(minLength: 4)
            if entry.off {
                Text(OrbitOff.message).font(.caption).foregroundStyle(.secondary)
            } else if !entry.paired.isEmpty {
                if wide, !batteries.isEmpty {
                    HStack(spacing: 0) {
                        ForEach(batteries) { d in BatteryRing(device: d).frame(maxWidth: .infinity) }
                    }
                } else if let card = entry.cards.first {
                    HStack(alignment: .firstTextBaseline, spacing: 5) {
                        Image(systemName: card.symbol).foregroundStyle(card.tone.color)
                        VStack(alignment: .leading, spacing: 0) {
                            Text(card.title).fontWeight(.medium)
                            if !card.detail.isEmpty { Text(card.detail).foregroundStyle(.secondary) }
                        }
                    }
                    .font(.caption)
                    .lineLimit(1)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }

    private var time: some View {
        Text(.currentDate, format: .dateTime.hour(.defaultDigits(amPM: .omitted)).minute())
            .font(.system(size: 50, weight: .semibold, design: .rounded).monospacedDigit())
            .lineLimit(1)
            .minimumScaleFactor(0.6)
    }

    private var day: some View {
        Text(.currentDate, format: .dateTime.weekday(.abbreviated).day().month(.abbreviated))
            .font(.subheadline)
            .foregroundStyle(.secondary)
            .lineLimit(1)
            .minimumScaleFactor(0.8)
    }

    @ViewBuilder private var age: some View {
        if !entry.off, !entry.paired.isEmpty { ReportAge(updated: entry.updated, now: entry.date) }
    }

    private var batteries: [Device] {
        Array(entry.devices.filter { $0.id != entry.snapshot?.phoneId && DeviceStatus.here($0) && DeviceStatus.level($0) != nil }.prefix(5))
    }
}

private struct BatteryRing: View {
    let device: Device

    var body: some View {
        let level = DeviceStatus.level(device) ?? 0
        VStack(spacing: 2) {
            DeviceRing(device: device)
            Text("\(level)%").font(.caption2.monospacedDigit())
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(device.name) battery \(level)%\(DeviceStatus.charging(device) ? ", charging" : "")")
    }
}

// MARK: Ticker

private struct TickerFace: View {
    let entry: LiveEntry
    let family: WidgetFamily

    var body: some View {
        let cards = entry.cards
        let shown = WidgetCards.page(cards, entry.page, count: family == .systemMedium ? 3 : 1)
        switch family {
        case .accessoryInline:
            if let c = shown.first { Label([c.title, c.detail].filter { !$0.isEmpty }.joined(separator: ", "), systemImage: c.symbol) }
        case .accessoryRectangular:
            if let c = shown.first {
                VStack(alignment: .leading, spacing: 0) {
                    Label(c.title, systemImage: c.symbol).font(.headline).widgetAccentable()
                    if !c.detail.isEmpty { Text(c.detail).foregroundStyle(.secondary) }
                }
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        default:
            if cards.count > shown.count {
                Button(intent: NextCardIntent()) { face(shown, of: cards) }.buttonStyle(.plain)
            } else {
                face(shown, of: cards)
            }
        }
    }

    private func face(_ shown: [WidgetCard], of cards: [WidgetCard]) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            if family == .systemMedium {
                ForEach(shown, id: \.title) { c in
                    HStack(spacing: 10) {
                        Image(systemName: c.symbol).foregroundStyle(c.tone.color).frame(width: 22)
                        Text(c.title).font(.subheadline.weight(.medium))
                        Spacer(minLength: 6)
                        Text(c.detail).font(.caption).foregroundStyle(.secondary)
                    }
                    .lineLimit(1)
                    .frame(maxHeight: .infinity)
                    .transition(.push(from: .bottom))
                }
                ReportAge(updated: entry.updated, now: entry.date)
            } else if let c = shown.first {
                HStack(alignment: .top) {
                    Image(systemName: c.symbol).font(.title2).foregroundStyle(c.tone.color)
                    Spacer(minLength: 4)
                    VStack(alignment: .trailing, spacing: 0) {
                        if cards.count > 1 {
                            Text("\(entry.page % cards.count + 1) of \(cards.count)").font(.caption2.monospacedDigit()).foregroundStyle(.secondary)
                        }
                        ReportAge(updated: entry.updated, now: entry.date)
                    }
                }
                Spacer(minLength: 4)
                VStack(alignment: .leading, spacing: 2) {
                    Text(c.title).font(.headline).lineLimit(3).minimumScaleFactor(0.8)
                    if !c.detail.isEmpty { Text(c.detail).font(.caption).foregroundStyle(.secondary).lineLimit(2) }
                }
                .id(c.title)
                .transition(.push(from: .bottom))
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .contentShape(.rect)
    }
}

// MARK: Find

private struct FindFace: View {
    let entry: LiveEntry
    let wide: Bool

    var body: some View {
        let devices = Array(entry.ringable.prefix(wide ? 6 : 4))
        if !Features.isOn("find") {
            WidgetNote(text: "Find my devices is off in Features.")
        } else if devices.isEmpty {
            WidgetNote(text: "Nothing that can ring is online.")
        } else {
            let columns = devices.count == 1 ? 1 : wide && devices.count != 4 ? min(3, devices.count) : 2
            WidgetGrid(items: devices, columns: columns) { tile($0) }
        }
    }

    private func tile(_ d: Device) -> some View {
        let ringing = entry.ringing.contains(d.id)
        return Button(intent: RingIntent(device: d.id, stop: ringing)) {
            WidgetTile(title: ringing ? "Stop" : d.name, symbol: ringing ? "bell.slash.fill" : "bell.fill", danger: ringing)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(ringing ? "Stop ringing \(d.name)" : "Ring \(d.name)")
    }
}
