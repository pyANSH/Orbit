// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation

/// Input waiting to be posted: events in order, merged on take, and only the newest ack, which rides at the end of
/// every batch. It also knows what may still be pressed on the PC, so that a lost request can't leave a mouse button
/// or Ctrl down there. Thread-safe (gestures push on the main thread, the stream reader pushes acks on its own).
final class InputQueue: @unchecked Sendable {
    private let lock = NSLock()
    private var queue: [InputEvent] = []
    private var ack: InputEvent?
    private let max: Int
    /// The release of everything that may be pressed on the PC, in the order it was pressed.
    private var down: [InputEvent] = []

    init(max: Int = 200, pressed: [InputEvent] = []) {
        self.max = max
        down = pressed
        queue = pressed.reversed() // what an earlier session may have left pressed is let go first
    }

    /// True when something was queued.
    @discardableResult
    func push(_ events: [InputEvent]) -> Bool {
        lock.lock(); defer { lock.unlock() }
        for e in events {
            if e.t == ScreenEvents.ackType { ack = e } else { queue.append(e) }
        }
        return !events.isEmpty
    }

    /// The batch on its way.
    private var flying: [InputEvent] = []

    /// The next batch; empty when nothing waits.
    func take() -> [InputEvent] {
        lock.lock(); defer { lock.unlock() }
        let n = Swift.min(max, queue.count)
        let next = ScreenEvents.coalesce(Array(queue.prefix(n)))
        queue.removeFirst(n)
        var out: [InputEvent] = []
        var held = Set(down)
        for e in next {
            if let r = ScreenEvents.release(of: e) {
                held.insert(r)
                // Counted before it is sent: a request that fails may still have arrived.
                if !down.contains(r) { down.append(r) }
            } else if ScreenEvents.isRelease(e), held.remove(e) == nil {
                continue // its press was lost: a right button that only comes up would still open a menu
            }
            out.append(e)
        }
        if let a = ack { out.append(a); ack = nil }
        flying = out
        return out
    }

    /// The PC took the batch.
    func sent(_ batch: [InputEvent]) {
        lock.lock(); defer { lock.unlock() }
        flying = []
        for e in batch {
            if let r = ScreenEvents.release(of: e) {
                if !down.contains(r) { down.append(r) }
            } else {
                down.removeAll { $0 == e }
            }
        }
    }

    /// The batch didn't reach the PC, or nobody knows. It isn't sent again (a repeated click or word is not
    /// harmless), and neither is what was tapped and typed meanwhile, because the person couldn't see it work. Only
    /// what is safe to repeat goes out next: letting go of buttons and keys, the newest stream settings and the newest
    /// ack (the PC sends no more frames until its last one is acked). Returns what was lost.
    func failed(_ batch: [InputEvent]) -> [InputEvent] {
        lock.lock(); defer { lock.unlock() }
        flying = []
        let all = batch + queue
        var keep: [InputEvent] = []
        for r in down.reversed() where all.last(where: { $0 == r || ScreenEvents.release(of: $0) == r }) == r { keep.append(r) }
        for t in ScreenEvents.settings {
            if let e = all.last(where: { $0.t == t }) { keep.append(e) }
        }
        queue = keep
        if ack == nil { ack = batch.last { $0.t == ScreenEvents.ackType } }
        return all.filter { !ScreenEvents.isControl($0) && !keep.contains($0) }
    }

    /// Queues letting go of everything pressed on the PC or about to be (the viewer goes away). Last pressed first: Shift
    /// stays down until the button of a Shift+drag is up.
    func letGo() {
        lock.lock(); defer { lock.unlock() }
        queue.append(contentsOf: (down + queue.compactMap(ScreenEvents.release)).reversed()) // more than needed: take drops those
    }

    /// Picture in Picture keeps streaming. Discard pending gestures, but preserve acks and let go
    /// of every press that has already left the queue, even if its request is still in flight.
    func releaseForViewing() {
        lock.lock(); defer { lock.unlock() }
        queue = down.reversed() + queue.filter(ScreenEvents.isControl)
    }

    /// The releases of what may be pressed on the PC.
    var pressed: [InputEvent] {
        lock.lock(); defer { lock.unlock() }
        return down
    }

    /// Nothing to send, not even an ack.
    var isEmpty: Bool {
        lock.lock(); defer { lock.unlock() }
        return queue.isEmpty && ack == nil
    }

    var count: Int {
        lock.lock(); defer { lock.unlock() }
        return queue.count
    }

    /// Drops everything. Returns what the person did that the PC didn't confirm.
    @discardableResult
    func clear() -> [InputEvent] {
        lock.lock(); defer { lock.unlock() }
        let gone = (flying + queue).filter { !ScreenEvents.isControl($0) && !ScreenEvents.isRelease($0) }
        flying = []
        queue.removeAll()
        ack = nil
        return gone
    }
}

/// Posts input and frame acks to `POST /api/screen/input?session=` one request at a time; what arrives meanwhile is
/// merged into the next (PROTOCOL 20.6). After a batch with input it waits 16 ms, so a dragging finger can't send
/// more than ~60 requests a second; acks alone never wait.
final class InputSender: @unchecked Sendable {
    enum Outcome {
        case sent([InputEvent])
        /// These events are gone (InputQueue.failed).
        case lost([InputEvent], Error)
        /// 401 / 403: the session ended, and these events with it.
        case expired([InputEvent])
    }

    /// The monitor input coordinates refer to, read by the sending task.
    private final class Monitor: @unchecked Sendable {
        private let lock = NSLock()
        private var value: Int
        init(_ v: Int) { value = v }
        func get() -> Int { lock.lock(); defer { lock.unlock() }; return value }
        func set(_ v: Int) { lock.lock(); value = v; lock.unlock() }
    }

    /// Seconds before a failed request is followed by the next: doubled each time, up to `longest`.
    private static let shortest = 0.3
    private static let longest = 3.0
    /// Releases are tried this often before they wait for the next touch; 2 when the viewer is closing.
    private static let tries = 10

    private let queue: InputQueue
    private let wake: AsyncStream<Void>.Continuation
    private let task: Task<Void, Never>
    private let current: Monitor
    private let closing = Monitor(0)

    /// pressed: what an earlier sender may have left pressed (`InputQueue.pressed`), let go first.
    init(monitor: Int, pressed: [InputEvent] = [], pause: Double = InputSender.shortest,
         post: @escaping @Sendable (ScreenInput) async throws -> Void, report: @escaping @Sendable (Outcome) -> Void) {
        let (stream, wake) = AsyncStream.makeStream(of: Void.self, bufferingPolicy: .bufferingNewest(1))
        let q = InputQueue(pressed: pressed)
        let current = Monitor(monitor)
        queue = q
        self.wake = wake
        self.current = current
        let closing = closing
        task = Task.detached {
            var failures = 0
            for await _ in stream {
                while !Task.isCancelled {
                    let batch = q.take()
                    if batch.isEmpty { break }
                    do {
                        try await post(ScreenInput(monitor: current.get(), events: batch))
                        q.sent(batch)
                        failures = 0
                        report(.sent(batch))
                    } catch let e as APIError where e.status == 401 || (e.status == 403 && !InputSender.isOff(e)) {
                        let lost = q.failed(batch)
                        q.clear()
                        report(.expired(lost))
                        break
                    } catch {
                        failures += 1
                        report(.lost(q.failed(batch), error))
                        if q.isEmpty { break }
                        if failures % (closing.get() == 1 ? 2 : InputSender.tries) == 0 { break }
                        try? await Task.sleep(nanoseconds: UInt64(min(pause * pow(2, Double(failures - 1)), InputSender.longest) * 1e9))
                        continue
                    }
                    if batch.contains(where: { !ScreenEvents.isControl($0) }) { try? await Task.sleep(nanoseconds: 16_000_000) }
                }
            }
        }
        if !pressed.isEmpty { wake.yield() }
    }

    /// 403 because the PC's Remote control feature is off, not because the session ended.
    static func isOff(_ e: APIError) -> Bool { e.status == 403 && e.message.lowercased().hasPrefix("module off") }

    var monitor: Int {
        get { current.get() }
        set { current.set(newValue) }
    }

    var pressed: [InputEvent] { queue.pressed }

    /// Events not sent yet: a held key stops repeating while the network can't keep up.
    var waiting: Int { queue.count }

    func send(_ events: [InputEvent]) {
        if queue.push(events) { wake.yield() }
    }

    func releaseForViewing() {
        queue.releaseForViewing()
        wake.yield()
    }

    /// Sends what waits, lets go of everything pressed on the PC and ends. At most `within` seconds: a PC that can't
    /// be reached doesn't hold up the viewer.
    func finish(within: Double = 1.5) async {
        closing.set(1)
        queue.letGo()
        wake.yield()
        wake.finish()
        let late = Task { [task] in
            try? await Task.sleep(nanoseconds: UInt64(within * 1e9))
            task.cancel()
        }
        await task.value
        late.cancel()
    }

    /// Ends at once: the session is gone, or goes on another way. Returns what the PC didn't confirm.
    @discardableResult
    func close() -> [InputEvent] {
        wake.finish()
        task.cancel()
        return queue.clear()
    }
}
