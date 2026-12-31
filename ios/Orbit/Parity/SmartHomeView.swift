// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

/// Home (PROTOCOL 54) through a paired PC: its smart devices by kind with their switches, its scenes, and its cameras
/// with live video and clips. Asked again every 5 s while open. The PC decides (permission `home`).
struct SmartHomeView: View {
    let device: Device
    @EnvironmentObject var store: Store
    @Environment(\.scenePhase) private var phase
    @State private var view: HomeState?
    @State private var error: String?
    @State private var reads = LatestRequest()
    @State private var busy: Set<String> = []
    /// A protected device being turned off, and the command: the warning shows until answered (PROTOCOL 54.13).
    @State private var askOff: ProtectedAsk?

    var body: some View {
        List {
            if let error {
                Section {
                    NoticeRow(error).panelRow()
                    Button("Try again") { Task { await load() } }
                }
            } else if let v = view, v.running != true {
                Section { NoticeRow(v.error ?? "Home isn’t running on \(device.name).").panelRow() }
            }
            if view == nil && error == nil { WaitingRow("Loading Home…").panelRow() }
            Section {
                if device.features?.off?.contains("automation") != true {
                    NavigationLink { HomeRoutinesView(device: device, home: view) } label: {
                        Label("Routines", systemImage: "clock.arrow.circlepath").frame(minHeight: 36)
                    }
                }
                NavigationLink { HomeClipsView(device: device) } label: {
                    Label("Camera clips", systemImage: "film").frame(minHeight: 36)
                }
            } header: {
                ListHeading(device.name)
            }
            if let v = view {
                if v.running == true, v.scenes?.isEmpty != false, v.devices?.isEmpty != false, v.cameras?.isEmpty != false {
                    Text("Add devices and cameras in Orbithread on \(device.name).")
                }
                if let scenes = v.scenes, !scenes.isEmpty {
                    Section {
                        ForEach(scenes) { s in
                            let running = busy.contains("scene/" + s.id)
                            Button { Task { await runScene(s) } } label: {
                                RowLabel(s.name ?? "Scene", icon: "sparkles") {
                                    if running { ProgressView() } else { Image(systemName: "play.fill").font(.footnote) }
                                }
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Run \(s.name ?? "scene")")
                            .disabled(running)
                            .panelRow()
                        }
                    } header: { ListHeading("Scenes") }
                }
                ForEach(SmartHome.groups(v.devices ?? []), id: \.0) { g in
                    Section {
                        ForEach(g.1) { d in
                            SmartDeviceLine(d: d, busy: busy.contains(d.id), send: { c in await control(d, c) })
                        }
                    } header: { ListHeading(g.0) }
                }
                if let cams = v.cameras, !cams.isEmpty {
                    Section {
                        ForEach(cams) { c in SmartCameraLine(device: device, camera: c, client: client, arm: { on in await arm(c, on) }) }
                    } header: { ListHeading("Cameras") }
                }
            }
        }
        .panelList()
        .alert("\(askOff?.device.title ?? "This device") is protected", isPresented: Binding(get: { askOff != nil }, set: { if !$0 { askOff = nil } }),
               presenting: askOff) { a in
            Button("Turn off", role: .destructive) {
                var c = a.command
                c.confirm = true
                Task { await control(a.device, c) }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in Text("Turn it off anyway?") }
        .navigationTitle("Home")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await load() }
        // A lamp switched at the wall shows at once; the timer below stays for a PC without live updates.
        .onReceive(store.live.events) { update in
            if update.pc == device.id && update.event.kind == .home && Features.isOn(SmartHome.feature) { Task { await load() } }
        }
        .task(id: phase) {
            guard phase == .active else { return }
            while !Task.isCancelled && Features.isOn(SmartHome.feature) && !OrbitOff.isOff {
                await load()
                try? await Task.sleep(nanoseconds: SmartHome.pollSeconds * 1_000_000_000)
            }
        }
    }

    private var client: AgentClient? { store.agent(device.id).map { store.client($0) } }

    private func load() async {
        guard let client else { error = "Pair \(device.name) with this iPhone first."; return }
        let request = reads.start()
        do {
            let state = try await client.homeState()
            guard reads.isLatest(request) else { return }
            if view != state { view = state }
            error = nil
        } catch {
            guard reads.isLatest(request), !Task.isCancelled else { return }
            self.error = SmartHome.explain(error, pc: device.name)
        }
    }

    private func control(_ d: HomeDevice, _ c: HomeCommand) async {
        guard let client else { return }
        if SmartHome.needsConfirm(d, c) { askOff = ProtectedAsk(device: d, command: c); return }
        busy.insert(d.id)
        defer { busy.remove(d.id) }
        do {
            let s = try await client.homeControl(d.id, c)
            if var v = view, let i = v.devices?.firstIndex(where: { $0.id == d.id }) {
                v.devices?[i].state = s
                view = v
            }
        } catch {
            store.toast = SmartHome.explain(error, pc: device.name)
        }
    }

    private func runScene(_ s: HomeScene) async {
        guard let client else { return }
        busy.insert("scene/" + s.id)
        defer { busy.remove("scene/" + s.id) }
        do {
            let r = try await client.homeScene(s.id)
            store.toast = r.message ?? "\(s.name ?? "Scene") ran"
        } catch {
            store.toast = SmartHome.explain(error, pc: device.name)
        }
        await load()
    }

    private func arm(_ c: HomeCamera, _ on: Bool) async {
        guard let client else { return }
        do { try await client.homeArm(c.id, on: on) } catch { store.toast = SmartHome.explain(error, pc: device.name) }
        await load()
    }
}

/// A protected device's turn-off waiting for the user's answer.
private struct ProtectedAsk {
    let device: HomeDevice
    let command: HomeCommand
}

/// One device: its name and state line, and what it can do (a switch, brightness, open / close, lock, a target).
private struct SmartDeviceLine: View {
    let d: HomeDevice
    let busy: Bool
    let send: (HomeCommand) async -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(d.title).font(.headline)
                    Text(SmartHome.line(d, includeBrightness: HomeLevel.brightness.value(d) == nil))
                        .font(.subheadline).foregroundStyle(Palette.muted)
                }
                Spacer()
                if busy { ProgressView() }
                if SmartHome.switchable(d) {
                    Toggle(d.title, isOn: Binding(get: { d.state?.on ?? false }, set: { on in Task { await send(HomeCommand(on: on)) } }))
                        .labelsHidden()
                        .disabled(d.state?.online != true)
                } else if d.kind == SmartHome.lock, d.readOnly != true, let locked = d.state?.locked {
                    Button(locked ? "Unlock" : "Lock") { Task { await send(HomeCommand(locked: !locked)) } }.buttonStyle(.bordered)
                } else if d.kind == SmartHome.scene, d.readOnly != true {
                    Button("Run") { Task { await send(HomeCommand(on: true)) } }.buttonStyle(.bordered)
                }
            }
            ForEach(HomeLevel.allCases, id: \.self) { level in
                if let value = level.value(d) {
                    DeviceSlider(device: d.title, level: level, value: value, send: send)
                        .disabled(d.state?.online != true || busy)
                }
            }
            if d.kind == SmartHome.cover, d.readOnly != true {
                HStack {
                    Button("Open") { Task { await send(HomeCommand(position: 100)) } }
                    Button("Close") { Task { await send(HomeCommand(position: 0)) } }
                }
                .buttonStyle(.bordered)
            }
            if d.kind == SmartHome.ac, d.state?.on != false, let t = d.state?.target {
                HStack {
                    Button { Task { await send(HomeCommand(target: SmartHome.nudge(t, up: false))) } } label: { Image(systemName: "minus") }
                        .accessibilityLabel("Lower temperature")
                    Text(String(format: "%.1f°", t)).monospacedDigit()
                    Button { Task { await send(HomeCommand(target: SmartHome.nudge(t, up: true))) } } label: { Image(systemName: "plus") }
                        .accessibilityLabel("Raise temperature")
                }
                .buttonStyle(.bordered)
            }
        }
        .padding(.vertical, 4)
        .buttonStyle(.borderless)
        .disabled(busy)
    }
}

/// Track the drag locally so polling cannot move the thumb. Send one command on release.
private struct DeviceSlider: View {
    let device: String
    let level: HomeLevel
    let value: Int
    let send: (HomeCommand) async -> Void
    @State private var drag: Double?

    var body: some View {
        let current = drag ?? Double(max(level.minimum, min(value, 100)))
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(level.rawValue)
                Spacer()
                Text("\(Int(current))%").monospacedDigit()
            }
            .font(.caption)
            .accessibilityHidden(true)
            Slider(value: Binding(get: { current }, set: { drag = $0 }),
                   in: Double(level.minimum)...100, step: 1, onEditingChanged: { editing in
                if !editing, let drag { commit(Int(drag)) }
            })
            .accessibilityLabel("\(level.rawValue) for \(device)")
            .accessibilityValue("\(Int(current)) percent")
            .accessibilityAdjustableAction { direction in
                commit(Int(current) + (direction == .increment ? 5 : -5))
            }
        }
    }

    private func commit(_ newValue: Int) {
        Task {
            await send(level.command(newValue))
            drag = nil
        }
    }
}

private struct SmartCameraLine: View {
    let device: Device
    let camera: HomeCamera
    let client: AgentClient?
    let arm: (Bool) async -> Void
    @State private var picture: UIImage?
    @State private var takenAt: Date?
    @State private var loading = false
    @State private var failed: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(camera.title).font(.headline)
            Toggle(isOn: Binding(get: { camera.armed ?? false }, set: { on in Task { await arm(on) } })) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Motion detection")
                    Text(SmartHome.motionLine(camera)).font(.subheadline).foregroundStyle(Palette.muted)
                }
            }
            .accessibilityLabel("Arm \(camera.title)")
            NavigationLink {
                CameraView(device: device, camera: camera)
            } label: {
                Label("Watch live", systemImage: "video")
                    .frame(minHeight: 44)
                    .accessibilityLabel("Watch \(camera.title) live")
            }
            .buttonStyle(.borderless)
            if let picture {
                Image(uiImage: picture).resizable().scaledToFit().clipShape(RoundedRectangle(cornerRadius: 8))
                if let takenAt {
                    Text(takenAt.formatted(date: .omitted, time: .standard)).font(.caption).foregroundStyle(.secondary)
                }
            }
            if let failed { Text(failed).font(.footnote).foregroundStyle(.orange) }
            if camera.snapshot == true {
                Button(loading ? "Loading…" : picture == nil ? "Show snapshot" : "Refresh snapshot", systemImage: "camera") {
                    Task { await snap() }
                }
                .frame(minHeight: 44)
                .disabled(loading)
            }
        }
        .buttonStyle(.borderless)
    }

    private func snap() async {
        guard let client else { return }
        loading = true
        defer { loading = false }
        do {
            guard let img = UIImage(data: try await client.homeSnapshot(camera.id)) else {
                failed = "\(camera.title) sent no picture. Try again."
                return
            }
            picture = img
            takenAt = Date()
            failed = nil
        } catch {
            failed = error.localizedDescription
        }
    }
}
