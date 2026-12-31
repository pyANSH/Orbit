// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import Foundation
import VideoToolbox

/// The iPhone's camera as H.264 in the 20.6 records (docs/PROTOCOL.md 29.2), streamed in one chunked POST to the PC's
/// camera viewer. Portrait 720×1280 (the capture connection turns the picture upright, so `rotation` is 0), 30 fps,
/// 2.5 Mbit/s, a key frame at least every 2 s. When the network falls behind, what waits is dropped and the next
/// frame is a key frame, so the PC always sees the present.
final class CameraStreamer: NSObject, AVCaptureVideoDataOutputSampleBufferDelegate, URLSessionTaskDelegate, @unchecked Sendable {
    /// Called once, on the main actor, when the stream ends by itself (nil: the PC ended it normally).
    var onEnd: (@MainActor (Error?) -> Void)?

    /// The capture session (the preview shows it).
    let capture = AVCaptureSession()
    private let queue = DispatchQueue(label: "dev.orbit.camera")
    /// Starts, stops and changes the capture session, in order (never the main thread: these block).
    private let captureQueue = DispatchQueue(label: "dev.orbit.camera.session", qos: .userInitiated)
    private let output = AVCaptureVideoDataOutput()
    private var input: AVCaptureDeviceInput?
    private var encoder: VTCompressionSession?
    private var facing: AVCaptureDevice.Position = .back
    private var torch = false
    private var needKey = true
    private var sendConfig = true
    private var started = Date()
    private var lastWrite = Date()
    private var backlog = RecordBacklog()
    private var session: URLSession?
    private var task: URLSessionUploadTask?
    private var bodyIn: InputStream?
    private var bodyOut: OutputStream?
    private var timer: DispatchSourceTimer?
    private var stopped = false
    private var pin: String?

    static let w = CameraLink.height, h = CameraLink.width // portrait

    /// Starts the camera, the encoder and the upload. Throws when the camera can't start.
    func start(_ req: URLRequest, pin: String?, front: Bool) throws {
        self.pin = pin
        facing = front ? .front : .back
        capture.beginConfiguration()
        capture.sessionPreset = .hd1280x720
        try useCamera(facing)
        output.alwaysDiscardsLateVideoFrames = true
        output.videoSettings = [kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange]
        output.setSampleBufferDelegate(self, queue: queue)
        guard capture.canAddOutput(output) else { throw APIError(message: "This iPhone’s camera isn’t available.", kind: .badAnswer) }
        capture.addOutput(output)
        upright()
        capture.commitConfiguration()

        var status = VTCompressionSessionCreate(allocator: nil, width: Int32(Self.w), height: Int32(Self.h), codecType: kCMVideoCodecType_H264,
                                                encoderSpecification: nil, imageBufferAttributes: nil, compressedDataAllocator: nil,
                                                outputCallback: nil, refcon: nil, compressionSessionOut: &encoder)
        guard status == noErr, let enc = encoder else { throw APIError(message: "This iPhone can’t encode video now.", kind: .badAnswer) }
        VTSessionSetProperty(enc, key: kVTCompressionPropertyKey_RealTime, value: kCFBooleanTrue)
        VTSessionSetProperty(enc, key: kVTCompressionPropertyKey_ProfileLevel, value: kVTProfileLevel_H264_Baseline_AutoLevel)
        VTSessionSetProperty(enc, key: kVTCompressionPropertyKey_AllowFrameReordering, value: kCFBooleanFalse)
        VTSessionSetProperty(enc, key: kVTCompressionPropertyKey_AverageBitRate, value: NSNumber(value: CameraLink.kbps * 1000))
        VTSessionSetProperty(enc, key: kVTCompressionPropertyKey_ExpectedFrameRate, value: NSNumber(value: CameraLink.fps))
        VTSessionSetProperty(enc, key: kVTCompressionPropertyKey_MaxKeyFrameIntervalDuration, value: NSNumber(value: 2))
        status = VTCompressionSessionPrepareToEncodeFrames(enc)

        var i: InputStream?
        var o: OutputStream?
        Stream.getBoundStreams(withBufferSize: 256 * 1024, inputStream: &i, outputStream: &o)
        bodyIn = i
        bodyOut = o
        o?.open()
        let cfg = URLSessionConfiguration.ephemeral
        cfg.timeoutIntervalForRequest = 30
        if pin != nil { cfg.tlsMinimumSupportedProtocolVersion = .TLSv13 }
        let sess = URLSession(configuration: cfg, delegate: self, delegateQueue: nil)
        session = sess
        var r = req
        r.timeoutInterval = 30
        let t = sess.uploadTask(withStreamedRequest: r)
        task = t
        t.resume()

        let tm = DispatchSource.makeTimerSource(queue: queue)
        tm.schedule(deadline: .now() + .milliseconds(10), repeating: .milliseconds(10))
        tm.setEventHandler { [weak self] in self?.pump() }
        timer = tm
        tm.resume()
        started = Date()
        captureQueue.async { [self] in
            guard !queue.sync(execute: { stopped }) else { return } // stopped before it began
            capture.startRunning()
        }
    }

    /// Ends the camera, the encoder and the upload. The URL session holds this object until it is invalidated here, so
    /// every end comes through this, also when the PC or the network ended the upload.
    func stop() {
        let first: Bool = queue.sync {
            guard !stopped else { return false }
            stopped = true
            timer?.cancel()
            timer = nil
            if let e = encoder { VTCompressionSessionInvalidate(e) }
            encoder = nil
            return true
        }
        guard first else { return }
        captureQueue.async { [capture] in capture.stopRunning() }
        bodyOut?.close()
        task?.cancel()
        session?.invalidateAndCancel()
    }

    /// The other camera (front / back); the PC gets a new config and a key frame.
    func switchCamera() {
        captureQueue.async { [self] in
            let (now, over) = queue.sync { (facing, stopped) }
            guard !over else { return }
            let next: AVCaptureDevice.Position = now == .back ? .front : .back
            capture.beginConfiguration()
            let changed = (try? useCamera(next)) != nil
            if changed { queue.sync { facing = next; torch = false } }
            upright()
            capture.commitConfiguration()
            queue.sync {
                sendConfig = true
                needKey = true
            }
        }
    }

    func setTorch(_ on: Bool) {
        queue.async { [self] in
            guard let d = input?.device, d.hasTorch, (try? d.lockForConfiguration()) != nil else { return }
            d.torchMode = on ? .on : .off
            d.unlockForConfiguration()
            torch = on
            sendConfig = true
            needKey = true
        }
    }

    var isFront: Bool { queue.sync { facing == .front } }

    private func useCamera(_ p: AVCaptureDevice.Position) throws {
        guard let d = AVCaptureDevice.default(.builtInWideAngleCamera, for: .video, position: p) else {
            throw APIError(message: "This iPhone has no \(p == .front ? "front" : "back") camera.", kind: .badAnswer)
        }
        let i = try AVCaptureDeviceInput(device: d)
        if let old = input { capture.removeInput(old) }
        guard capture.canAddInput(i) else {
            if let old = input { capture.addInput(old) }
            throw APIError(message: "This iPhone’s camera isn’t available.", kind: .badAnswer)
        }
        capture.addInput(i)
        queue.sync { input = i }
    }

    /// The capture turns each picture upright for an iPhone held in portrait, and mirrors the front camera.
    private func upright() {
        guard let c = output.connection(with: .video) else { return }
        if c.isVideoRotationAngleSupported(90) { c.videoRotationAngle = 90 }
        if c.isVideoMirroringSupported { c.automaticallyAdjustsVideoMirroring = false; c.isVideoMirrored = facing == .front }
    }

    // MARK: capture → encoder (on `queue`)

    func captureOutput(_ output: AVCaptureOutput, didOutput sampleBuffer: CMSampleBuffer, from connection: AVCaptureConnection) {
        guard !stopped, let enc = encoder, let img = CMSampleBufferGetImageBuffer(sampleBuffer) else { return }
        let pts = CMSampleBufferGetPresentationTimeStamp(sampleBuffer)
        let props: CFDictionary? = needKey ? [kVTEncodeFrameOptionKey_ForceKeyFrame: kCFBooleanTrue] as CFDictionary : nil
        needKey = false
        let ms = UInt32(truncatingIfNeeded: Int64(Date().timeIntervalSince(started) * 1000))
        VTCompressionSessionEncodeFrame(enc, imageBuffer: img, presentationTimeStamp: pts, duration: .invalid, frameProperties: props,
                                        infoFlagsOut: nil) { [weak self] status, _, buf in
            guard status == noErr, let buf, let self else { return }
            self.queue.async { self.encoded(buf, captureMs: ms) }
        }
    }

    private func encoded(_ buf: CMSampleBuffer, captureMs: UInt32) {
        guard !stopped, let block = CMSampleBufferGetDataBuffer(buf), let fmt = CMSampleBufferGetFormatDescription(buf) else { return }
        let atts = CMSampleBufferGetSampleAttachmentsArray(buf, createIfNecessary: false) as? [[CFString: Any]]
        let key = !((atts?.first?[kCMSampleAttachmentKey_NotSync] as? Bool) ?? false)
        let len = CMBlockBufferGetDataLength(block)
        guard len > 0 else { return }
        var avcc = Data(count: len)
        let copied = avcc.withUnsafeMutableBytes { raw -> OSStatus in
            guard let base = raw.baseAddress else { return -1 }
            return CMBlockBufferCopyDataBytes(block, atOffset: 0, dataLength: len, destination: base)
        }
        guard copied == noErr else { return }
        var sets: [Data] = []
        var nalLen: Int32 = 4
        if key {
            var count = 0
            CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, parameterSetIndex: 0, parameterSetPointerOut: nil,
                                                               parameterSetSizeOut: nil, parameterSetCountOut: &count, nalUnitHeaderLengthOut: &nalLen)
            for i in 0..<count {
                var p: UnsafePointer<UInt8>?
                var n = 0
                if CMVideoFormatDescriptionGetH264ParameterSetAtIndex(fmt, parameterSetIndex: i, parameterSetPointerOut: &p,
                                                                      parameterSetSizeOut: &n, parameterSetCountOut: nil,
                                                                      nalUnitHeaderLengthOut: nil) == noErr, let p {
                    sets.append(Data(bytes: p, count: n))
                }
            }
        }
        guard let au = CameraLink.annexB(avcc, lengthSize: Int(nalLen), parameterSets: sets) else { return }
        if key && sendConfig, let sps = sets.first {
            sendConfig = false
            let hasTorch = input?.device.hasTorch ?? false
            add(CameraLink.config(CameraConfig(codec: CameraLink.codec(sps: sps), w: Self.w, h: Self.h, fps: CameraLink.fps,
                                               kbps: CameraLink.kbps, encoder: "VideoToolbox", hw: true,
                                               facing: facing == .front ? "front" : "back", torch: torch, rotation: 0,
                                               torchAvailable: hasTorch)))
        }
        if !key && sendConfig { return } // the config and a key frame come first
        add(CameraLink.frame(key: key, captureMs: captureMs, au))
    }

    /// Queues a record; over the limit everything waiting goes and the next frame is a key frame (with its config).
    private func add(_ d: Data) {
        if !backlog.add(d) {
            needKey = true
            sendConfig = true
        }
    }

    /// Writes what the stream takes now; a keep-alive after 2 s without frames.
    private func pump() {
        guard !stopped, let o = bodyOut, o.streamStatus == .open else { return }
        if backlog.isEmpty, Date().timeIntervalSince(lastWrite) > 2 { add(CameraLink.keepAlive) }
        while let first = backlog.first, o.hasSpaceAvailable {
            let n = first.withUnsafeBytes { raw -> Int in
                guard let p = raw.baseAddress?.assumingMemoryBound(to: UInt8.self) else { return 0 }
                return o.write(p, maxLength: first.count)
            }
            if n <= 0 { return } // the upload ended (didCompleteWithError says why) or is full
            lastWrite = Date()
            backlog.wrote(n)
        }
    }

    // MARK: URLSessionTaskDelegate

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        PinCheck.answer(challenge, pin: pin, completionHandler: completionHandler)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, needNewBodyStream completionHandler: @escaping (InputStream?) -> Void) {
        completionHandler(bodyIn)
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard !queue.sync(execute: { stopped }) else { return }
        let status = (task.response as? HTTPURLResponse)?.statusCode ?? 200
        let e: Error? = error ?? ((200..<300).contains(status) ? nil : APIError(message: "The PC ended the camera (\(status)).", kind: .http(status)))
        Task { @MainActor in self.onEnd?(e) }
    }
}
