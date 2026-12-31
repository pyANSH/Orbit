// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

// Commands saved on a PC, run from this iPhone (docs/PROTOCOL.md 57). The PC never sends a command's text, shell or
// folder; the iPhone names one by its id to start it and reads only the output of the runs it started.

/// A command as this iPhone sees it. `oneTap`: the person at the PC marked it safe for one tap; otherwise the
/// iPhone asks first.
struct PhoneCommand: Codable, Hashable, Identifiable {
    var id: String
    var name: String?
    var icon: String?
    var oneTap: Bool?
    var running: Bool?
    var last: PhoneRun?

    var title: String { (name?.isEmpty == false ? name : nil) ?? "Command" }
    var isRunning: Bool { (running ?? false) || last?.state == RunCommands.running }
}

/// How a run went, without what it printed. `mine`: this iPhone started it, so it may read its output.
struct PhoneRun: Codable, Hashable {
    var id: String
    var state: String?
    var exit: Int?
    var ms: Int64?
    var startedAt: String?
    var mine: Bool?
}

/// GET /api/run/commands. `ask`: the PC asks at its own screen before each run this iPhone starts.
struct PhoneCommandList: Codable {
    var commands: [PhoneCommand]?
    var ask: Bool?

    init(commands: [PhoneCommand]?, ask: Bool? = nil) {
        self.commands = commands
        self.ask = ask
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        commands = try c.list(PhoneCommand.self, .commands)
        ask = try c.decodeIfPresent(Bool.self, forKey: .ask)
    }
}

/// A run with what it printed so far (at most 64 KB; `cut`: there was more).
struct CommandRun: Codable, Hashable {
    var id: String
    var command: String?
    var name: String?
    var state: String?
    var exit: Int?
    var startedAt: String?
    var ms: Int64?
    var output: String?
    var cut: Bool?
    var error: String?

    var isRunning: Bool { state == RunCommands.running }
}

enum RunCommands {
    /// The PC feature (features.json "commands"); off there, the PC answers 403.
    static let feature = "commands"
    static let list = "/api/run/commands"
    static let running = "running"
    static let done = "done"
    static let failed = "failed"
    static let timeout = "timeout"
    static let stopped = "stopped"
    /// While a run is open its state is asked this often.
    static let pollSeconds = 1.2

    /// A command id as the PC makes them; anything else never reaches a URL.
    static func validId(_ id: String) -> Bool {
        (4...16).contains(id.count) && id.allSatisfy { ($0 >= "a" && $0 <= "z") || ($0 >= "0" && $0 <= "9") }
    }

    static func runPath(_ commandId: String) -> String { "\(list)/\(AgentClient.segment(commandId))" }
    static func statePath(_ runId: String) -> String { "/api/run/runs/\(AgentClient.segment(runId))" }
    static func stopPath(_ runId: String) -> String { statePath(runId) + "/stop" }

    /// The PC offers Commands: it said which features are on, and Commands is one of them.
    static func offered(_ f: PCFeatures?) -> Bool { f?.on?.contains(feature) == true }

    /// "Running", "Worked", "Failed, exit 3", "Ran out of time", "Stopped"; empty when it never ran.
    static func word(_ state: String?, exit: Int? = nil) -> String {
        switch state {
        case nil, "": return ""
        case running: return "Running"
        case done: return "Worked"
        case failed: return (exit ?? 0) > 0 ? "Failed, exit \(exit!)" : "Failed"
        case timeout: return "Ran out of time"
        case stopped: return "Stopped"
        case let s?: return s.prefix(1).uppercased() + s.dropFirst()
        }
    }

    /// "0.4 s", "48 s", "3 min 5 s", "1 h 2 min".
    static func took(_ ms: Int64) -> String {
        if ms < 950 { return "\(Double(max(1, Int((Double(ms) / 100).rounded()))) / 10) s" }
        let s = Int64((Double(ms) / 1000).rounded())
        if s < 60 { return "\(s) s" }
        if s < 3600 { return s % 60 == 0 ? "\(s / 60) min" : "\(s / 60) min \(s % 60) s" }
        return s % 3600 < 60 ? "\(s / 3600) h" : "\(s / 3600) h \((s % 3600) / 60) min"
    }

    /// A command's last run in one line: "Worked in 48 s", "Running for 12 s", "Not run yet".
    static func line(_ last: PhoneRun?) -> String {
        guard let last else { return "Not run yet" }
        return line(state: last.state, exit: last.exit, ms: last.ms ?? 0)
    }

    static func line(_ r: CommandRun) -> String { line(state: r.state, exit: r.exit, ms: r.ms ?? 0) }

    private static func line(state: String?, exit: Int?, ms: Int64) -> String {
        let w = word(state, exit: exit)
        switch state {
        case running: return "\(w) for \(took(ms))"
        case done: return "\(w) in \(took(ms))"
        case failed, timeout: return "\(w) after \(took(ms))"
        default: return w.isEmpty ? "Not run yet" : w
        }
    }

    /// Asking for this run again is pointless: the PC doesn't keep it any more (it restarted), or doesn't let this
    /// iPhone read it. Anything else (out of reach, busy) may pass.
    static func gone(_ e: Error) -> Bool { [401, 403, 404].contains((e as? APIError)?.status) }

    /// What the iPhone says when a start was refused.
    static func explain(_ e: Error, pc: String) -> String {
        guard let a = e as? APIError else { return e.localizedDescription }
        switch a.status {
        case 404: return "That command isn’t on \(pc) any more, or not for phones."
        case 409: return "It’s already running on \(pc)."
        case 429: return "\(pc) is running too many commands. Try again in a moment."
        case 403: return "\(pc) didn’t allow it. Allow this iPhone to run commands on \(pc)."
        case 503: return "Orbithread is paused or off on \(pc)."
        default: return a.localizedDescription
        }
    }
}

extension AgentClient {
    func commands() async throws -> PhoneCommandList {
        try await send("GET", RunCommands.list)
    }

    /// Starts one; never retried (a second start would be a second run). The PC may ask its person first (up to a
    /// minute: the prompt transport waits).
    func startCommand(_ id: String) async throws -> CommandRun {
        guard RunCommands.validId(id) else { throw APIError(message: "Unknown command.", kind: .badAnswer) }
        return try await forPrompt.send("POST", RunCommands.runPath(id), body: [String: String](), retry: false)
    }

    func commandRun(_ runId: String) async throws -> CommandRun {
        try await send("GET", RunCommands.statePath(runId))
    }

    /// The PC answers only {"ok"}: how the run ended is asked with `commandRun`.
    func stopCommand(_ runId: String) async throws {
        let _: ActionResponse = try await send("POST", RunCommands.stopPath(runId), body: [String: String](), retry: false)
    }
}
