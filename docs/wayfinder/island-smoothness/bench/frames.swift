// SPDX-License-Identifier: GPL-3.0-or-later
// Frame recorder for the island bench (SPEC.md section 9): logs every frame each display shows, with the rects
// that changed in it, so analyze.py can count the open and close frames, the swell's first frame, the ⏯ icon's
// frame and the progress bar's frames.
//
// Usage: swiftc -O frames.swift -o frames && ./frames FRAMES_FILE     (SIGINT or SIGTERM stops it)
// Needs Screen Recording permission for the terminal that runs it. The island's window is only capturable in a
// traced run (ORBIT_ISLAND_TRACE makes it read-only shared instead of NSWindowSharingNone).
//
// Lines: "<unix ns> display <id> L T R B <hz>" once per display, then "<unix ns> frame <id> L T R B [L T R B ...]"
// for each new frame (the time the frame was displayed; the rects in top-down global points, like the trace).
import CoreGraphics
import CoreMedia
import Foundation
import ScreenCaptureKit

guard CommandLine.arguments.count == 2 else {
    FileHandle.standardError.write("usage: frames FRAMES_FILE\n".data(using: .utf8)!)
    exit(2)
}

// Log appends lines to the frames file from one queue.
final class Log {
    let out: FileHandle
    let queue = DispatchQueue(label: "frames.write")

    init?(_ path: String) {
        if !FileManager.default.fileExists(atPath: path) {
            FileManager.default.createFile(atPath: path, contents: nil)
        }
        guard let f = FileHandle(forWritingAtPath: path) else { return nil }
        f.seekToEndOfFile()
        out = f
    }

    func emit(_ line: String) {
        queue.async { self.out.write((line + "\n").data(using: .utf8)!) }
    }

    func flush() {
        queue.sync { self.out.synchronizeFile() }
    }
}

// Clock turns frame times (mach absolute time) into the trace's Unix nanoseconds.
enum Clock {
    static let base: mach_timebase_info_data_t = {
        var tb = mach_timebase_info_data_t()
        mach_timebase_info(&tb)
        return tb
    }()
    static let offset = now() - ns(mach_absolute_time())

    static func ns(_ mach: UInt64) -> Int64 { Int64(mach / UInt64(base.denom) * UInt64(base.numer)) }
    static func now() -> Int64 { Int64(clock_gettime_nsec_np(CLOCK_REALTIME)) }
}

final class Recorder: NSObject, SCStreamOutput, SCStreamDelegate {
    let log: Log
    let id: CGDirectDisplayID
    let bounds: CGRect
    let scale: CGFloat // points per captured pixel

    init(log: Log, id: CGDirectDisplayID, bounds: CGRect, scale: CGFloat) {
        self.log = log
        self.id = id
        self.bounds = bounds
        self.scale = scale
    }

    func stream(_ stream: SCStream, didOutputSampleBuffer sb: CMSampleBuffer, of type: SCStreamOutputType) {
        guard type == .screen,
              let all = CMSampleBufferGetSampleAttachmentsArray(sb, createIfNecessary: false) as? [[SCStreamFrameInfo: Any]],
              let info = all.first,
              let raw = info[.status] as? Int, SCFrameStatus(rawValue: raw) == .complete
        else { return } // idle frames: nothing changed
        var at: Int64
        if let shown = info[.displayTime] as? UInt64 {
            at = Clock.ns(shown) + Clock.offset
        } else {
            at = Int64(CMTimeGetSeconds(CMSampleBufferGetPresentationTimeStamp(sb)) * 1e9) + Clock.offset
        }
        var line = "\(at) frame \(id)"
        for d in info[.dirtyRects] as? [NSDictionary] ?? [] {
            guard let r = CGRect(dictionaryRepresentation: d as CFDictionary) else { continue }
            let l = Int((bounds.minX + r.minX * scale).rounded(.down))
            let t = Int((bounds.minY + r.minY * scale).rounded(.down))
            let rr = Int((bounds.minX + r.maxX * scale).rounded(.up))
            let b = Int((bounds.minY + r.maxY * scale).rounded(.up))
            line += " \(l) \(t) \(rr) \(b)"
        }
        log.emit(line)
    }

    func stream(_ stream: SCStream, didStopWithError error: Error) {
        FileHandle.standardError.write("display \(id) stopped: \(error)\n".data(using: .utf8)!)
        log.flush()
        exit(1)
    }
}

let path = CommandLine.arguments[1]
guard let log = Log(path) else {
    FileHandle.standardError.write("can't open \(path)\n".data(using: .utf8)!)
    exit(1)
}
var streams: [SCStream] = []
var recorders: [Recorder] = []
let samples = DispatchQueue(label: "frames.samples")

let content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
for d in content.displays {
    let b = CGDisplayBounds(d.displayID)
    let hz = CGDisplayCopyDisplayMode(d.displayID)?.refreshRate ?? 0
    log.emit("\(Clock.now()) display \(d.displayID) \(Int(b.minX)) \(Int(b.minY)) \(Int(b.maxX)) \(Int(b.maxY)) \(Int(hz.rounded()))")
    let cfg = SCStreamConfiguration()
    cfg.width = Int(b.width) // one pixel a point: cheaper, and the rects need no more
    cfg.height = Int(b.height)
    cfg.minimumFrameInterval = CMTime(value: 1, timescale: 240) // every frame the display shows, up to 240 Hz
    cfg.queueDepth = 8
    cfg.showsCursor = false // the pointer moving isn't the island
    cfg.pixelFormat = kCVPixelFormatType_32BGRA
    let r = Recorder(log: log, id: d.displayID, bounds: b, scale: b.width / CGFloat(cfg.width))
    let s = SCStream(filter: SCContentFilter(display: d, excludingWindows: []), configuration: cfg, delegate: r)
    try s.addStreamOutput(r, type: .screen, sampleHandlerQueue: samples)
    try await withCheckedThrowingContinuation { (done: CheckedContinuation<Void, Error>) in
        s.startCapture { err in
            if let err { done.resume(throwing: err) } else { done.resume() }
        }
    }
    streams.append(s)
    recorders.append(r)
}
FileHandle.standardError.write("recording \(streams.count) display(s) to \(path)\n".data(using: .utf8)!)

var stops: [DispatchSourceSignal] = []
for sig in [SIGINT, SIGTERM] {
    signal(sig, SIG_IGN)
    let src = DispatchSource.makeSignalSource(signal: sig, queue: .global())
    src.setEventHandler {
        for s in streams {
            s.stopCapture { _ in }
        }
        log.flush()
        exit(0)
    }
    src.resume()
    stops.append(src)
}
while true {
    try await Task.sleep(nanoseconds: 3_600_000_000_000)
}
