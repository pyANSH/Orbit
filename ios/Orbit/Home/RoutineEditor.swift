// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

struct RoutineEditor: View {
    @State var draft: RoutineDraft
    let home: HomeState?
    let pc: String
    let save: (HomeRules.Change) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var adding: RoutineStep.Kind?
    @State private var discard = false
    @State private var delete = false
    @State private var saving = false
    @State private var error: String?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField(draft.trigger == nil ? "Required" : "Optional", text: $draft.name)
                        .font(.headline)
                        .accessibilityLabel("Routine name")
                        .submitLabel(.done)
                } header: {
                    Text("Routine name").textCase(nil)
                } footer: {
                    if draft.hasOtherFields { Text("Other settings stay as you set them on the PC.") }
                }
                Section { trigger } header: { ListHeading("When") }
                Section { conditions } header: { ListHeading("Only if") } footer: {
                    if draft.conditions.count > 1 { Text("All conditions must match.") }
                }
                Section { steps } header: {
                    ListHeading("Steps") {
                        if !draft.steps.isEmpty {
                            Text("\(draft.steps.count) of 20").font(.caption).foregroundStyle(Palette.muted)
                        }
                    }
                } footer: {
                    if draft.dirty, let problem = draft.problem {
                        Text(problem).foregroundStyle(Palette.muted)
                    }
                }
                if !draft.isNew {
                    Button("Delete routine", role: .destructive) { delete = true }
                        .confirmationDialog("Delete this routine from \(pc)?", isPresented: $delete, titleVisibility: .visible) {
                            Button("Delete routine", role: .destructive) { submit(.delete(draft)) }
                            Button("Cancel", role: .cancel) {}
                        }
                }
            }
            .panelList()
            .scrollDismissesKeyboard(.interactively)
            .navigationTitle(draft.isNew ? "New routine" : "Edit routine")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        if draft.dirty { discard = true } else { dismiss() }
                    }
                    .confirmationDialog("Discard changes?", isPresented: $discard, titleVisibility: .visible) {
                        Button("Discard changes", role: .destructive) { dismiss() }
                        Button("Keep editing", role: .cancel) {}
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if saving { ProgressView() }
                    else {
                        Button("Save") { submit(.save(draft)) }
                            .disabled(!draft.dirty || draft.problem != nil)
                    }
                }
            }
            .disabled(saving)
            .alert("Couldn't save routines", isPresented: Binding(get: { error != nil }, set: { if !$0 { error = nil } })) {
                Button("OK", role: .cancel) {}
            } message: { Text(error ?? "") }
            .sheet(item: $adding) { kind in
                AddRoutineStep(step: RoutineStep(kind: kind), home: home) { draft.add($0) }
            }
        }
        .interactiveDismissDisabled(draft.dirty || saving)
    }

    @ViewBuilder private var trigger: some View {
        if let current = draft.trigger {
            Menu {
                Picker("Trigger", selection: Binding(get: { current }, set: { draft.choose($0) })) {
                    ForEach(RoutineTrigger.allCases, id: \.self) { Text($0.label).tag($0) }
                }
            } label: {
                HStack {
                    Text(current.label).multilineTextAlignment(.leading)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.footnote).foregroundStyle(Palette.muted)
                }
                .frame(minHeight: 36)
            }
            .accessibilityHint("Choose when the routine runs")
            if current != .arrive && current != .leave {
                let targets = current.targets(home)
                Picker("Device", selection: Binding(get: { draft.target }, set: {
                    draft.choose(current, device: $0, kind: draft.state, percent: draft.percent)
                })) {
                    Text("Any").tag("")
                    if !draft.target.isEmpty && !targets.contains(where: { $0.0 == draft.target }) {
                        Text("Set on the PC").tag(draft.target)
                    }
                    ForEach(targets, id: \.0) { Text($0.1).tag($0.0) }
                }
            }
            if !current.states.isEmpty {
                Picker("State", selection: Binding(get: { draft.state }, set: {
                    draft.choose(current, device: draft.target, kind: $0, percent: draft.percent)
                })) {
                    ForEach(current.states, id: \.0) { Text($0.1).tag($0.0) }
                }
            }
            if current == .inverter && draft.state == "battery_below" {
                Picker("Battery below", selection: Binding(get: { draft.percent }, set: {
                    draft.choose(current, device: draft.target, kind: draft.state, percent: $0)
                })) {
                    ForEach(Set([20, 30, 50, draft.percent]).sorted(), id: \.self) { Text("\($0)%").tag($0) }
                }
            }
        } else { Text("Set on the PC").foregroundStyle(Palette.muted) }
    }

    @ViewBuilder private var conditions: some View {
        if !draft.readableList("conditions") { Text("Set on the PC").foregroundStyle(Palette.muted) }
        ForEach(draft.conditions.indices, id: \.self) { index in
            let title = draft.conditionLabel(index)
            row(title: title) { draft.removeCondition(index) }
        }
        let available = draft.available
        if !available.isEmpty {
            Menu("Add condition", systemImage: "plus") {
                ForEach(available, id: \.self) { condition in
                    Button(condition.label) { draft.add(condition) }
                }
            }
        }
    }

    @ViewBuilder private var steps: some View {
        if !draft.readableList("actions") { Text("Set on the PC").foregroundStyle(Palette.muted) }
        ForEach(draft.steps.indices, id: \.self) { index in
            let title = RoutineStep.label(draft.steps[index], home: home)
            row(title: title, step: index) { draft.removeStep(index, home: home) }
        }
        if draft.canAddStep {
            Menu(draft.steps.isEmpty ? "Add first step" : "Add step", systemImage: "plus") {
                ForEach(RoutineStep.Kind.allCases.filter { $0.offered(home) }) { kind in
                    Button(kind.label, systemImage: kind.symbol) { adding = kind }
                }
            }
        }
    }

    private func row(title: String?, step: Int? = nil, remove: @escaping () -> Void) -> some View {
        HStack(spacing: 8) {
            if let step {
                Text("\(step + 1)").monospacedDigit().font(.subheadline.weight(.medium))
                    .frame(minWidth: 28, minHeight: 28)
                    .background(Palette.raised, in: Circle())
                    .accessibilityLabel("Step \(step + 1)")
            }
            Text(title ?? "Set on the PC").foregroundStyle(title == nil ? Palette.muted : Palette.text)
            Spacer(minLength: 0)
            if let step, step > 0 {
                Button { draft.moveUp(step) } label: {
                    Image(systemName: "arrow.up").frame(width: 44, height: 44)
                }
                .accessibilityLabel("Move step \(step + 1) up")
            }
            if let title {
                Button(role: .destructive, action: remove) {
                    Image(systemName: "minus.circle").frame(width: 44, height: 44)
                }
                .accessibilityLabel("Remove \(title)")
            }
        }
        .buttonStyle(.borderless)
        .listRowInsets(.vertical, 4)
    }

    private func submit(_ change: HomeRules.Change) {
        guard !saving else { return }
        saving = true
        Task {
            defer { saving = false }
            do {
                try await save(change)
                dismiss()
            } catch { self.error = HomeRules.explain(error, pc: pc) }
        }
    }
}

private extension RoutineStep.Kind {
    var symbol: String {
        switch self {
        case .camera: "video"
        case .sensor: "sensor"
        case .device: "power"
        case .scene: "play"
        case .wait: "timer"
        case .notify: "bell"
        }
    }
}

private struct AddRoutineStep: View {
    @State var step: RoutineStep
    let home: HomeState?
    let add: (RoutineStep) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var discard = false
    private var dirty: Bool { step != RoutineStep(kind: step.kind) }

    var body: some View {
        NavigationStack {
            Form {
                let options = step.kind.targets(home)
                if !options.isEmpty {
                    Picker(step.kind == .notify ? "Open on tap" : "Target", selection: $step.target) {
                        if !options.contains(where: { $0.0.isEmpty }) { Text("Choose a target").tag("") }
                        ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
                    }
                }
                switch step.kind {
                case .camera, .sensor, .device:
                    Picker("Action", selection: $step.on) {
                        Text(step.kind == .device ? "Turn on" : "Arm").tag(true)
                        Text(step.kind == .device ? "Turn off" : "Disarm").tag(false)
                    }
                case .wait:
                    Section {
                        TextField("Seconds", text: $step.text).keyboardType(.numberPad)
                    } footer: {
                        Text("Enter 1 to 3,600 seconds.")
                    }
                case .notify:
                    Section {
                        TextField("Notification text", text: $step.text, axis: .vertical).lineLimit(3...8)
                    } footer: {
                        let count = step.text.trimmingCharacters(in: .whitespacesAndNewlines).unicodeScalars.count
                        Text("\(count) of 200 characters").monospacedDigit()
                            .foregroundStyle(count > 200 ? Palette.danger : Palette.muted)
                    }
                case .scene: EmptyView()
                }
            }
            .panelList()
            .scrollDismissesKeyboard(.interactively)
            .navigationTitle(step.kind.label)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") {
                        if dirty { discard = true } else { dismiss() }
                    }
                    .confirmationDialog("Discard this step?", isPresented: $discard, titleVisibility: .visible) {
                        Button("Discard step", role: .destructive) { dismiss() }
                        Button("Keep editing", role: .cancel) {}
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Add step") { add(step); dismiss() }.disabled(step.json == nil)
                }
            }
        }
        .interactiveDismissDisabled(dirty)
    }
}
