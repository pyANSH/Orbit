// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import UIKit

/// What a stream's reader hands to the main thread.
enum StreamEvent {
    case shown
    case image(CGImage)
    case needKey
    case videoFailed
    case broken
    case config(VideoConfig)
    case cursor(VideoCursor)
    case info(VideoInfo)
}

/// Turns stream bytes into pictures on the reader's queue: H.264 records into the video layer (acking each frame on
/// arrival), or MJPEG parts into decoded images.
final class StreamPipe: @unchecked Sendable {
    private let video: VideoParser?
    private let mjpeg: MjpegParser?
    private let renderer: H264Renderer?
    private let sender: InputSender?
    private let post: (StreamEvent) -> Void
    /// The stream's first picture was told, or the first one after its last config (another window or size).
    private var shownOnce = false
    private var lastPicture = ContinuousClock.now
    /// Remote control: the keep-alive stream's pictures are read and thrown away, never decoded.
    private let discard: Bool

    init(renderer: H264Renderer?, sender: InputSender?, discard: Bool = false, post: @escaping (StreamEvent) -> Void) {
        self.renderer = renderer
        self.sender = sender
        self.discard = discard
        self.post = post
        video = renderer == nil ? nil : VideoParser()
        mjpeg = renderer == nil ? MjpegParser() : nil
    }

    /// false: the stream is broken (not what Orbit sends); stop reading it.
    func feed(_ data: Data) -> Bool {
        do {
            if let video, let renderer {
                for r in try video.feed(data) {
                    switch r {
                    case .frame(let key, let ms, let au):
                        sender?.send([ScreenEvents.ack(ms)]) // on arrival, before decoding: the PC paces itself by it
                        if sender == nil, renderer.layer.sampleBufferRenderer.status == .failed {
                            post(.videoFailed)
                            return false
                        }
                        switch renderer.frame(key: key, accessUnit: au) {
                        case .shown:
                            if sender == nil { lastPicture = .now }
                            if !shownOnce { shownOnce = true; post(.shown) }
                        case .empty: break
                        case .needKey: post(.needKey)
                        case .failed: post(.videoFailed); return false
                        }
                    case .config(let c):
                        // Cameras have no input channel and can change codec at a key frame.
                        if sender == nil {
                            guard let codec = CameraCodec(c.codec) else { post(.videoFailed); return false }
                            renderer.configure(codec)
                        }
                        shownOnce = false
                        post(.config(c))
                    case .cursor(let c): post(.cursor(c))
                    case .info(let i): post(.info(i))
                    case .keepAlive: break
                    }
                }
                // A disconnected camera can keep sending keep-alives through the PC indefinitely.
                if sender == nil, lastPicture.duration(to: .now) > .seconds(12) {
                    post(.broken)
                    return false
                }
            } else if let mjpeg, discard {
                // Its first picture says the stream runs, though nobody sees it (ScreenModel: one renewal per stream).
                if !(try mjpeg.feed(data)).isEmpty, !shownOnce { shownOnce = true; post(.shown) }
            } else if let mjpeg {
                // Only the newest part of a chunk is worth decoding.
                if let last = try mjpeg.feed(data).last, let img = UIImage(data: last)?.preparingForDisplay()?.cgImage {
                    post(.image(img))
                }
            }
            return true
        } catch {
            post(.broken)
            return false
        }
    }
}
