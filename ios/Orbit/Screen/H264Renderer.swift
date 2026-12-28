// SPDX-License-Identifier: GPL-3.0-or-later
import AVFoundation
import CoreMedia

/// Shows H.264 screens and H.264 or HEVC cameras (PROTOCOL 20.6). Each access unit becomes a CoreMedia sample that an
/// AVSampleBufferDisplayLayer decodes with VideoToolbox (the hardware decoder) and shows at once: no frame is held
/// back for timing, so the delay stays what the network gives. Called on the stream reader's serial queue.
final class H264Renderer {
    enum Outcome {
        case shown
        /// Nothing in it to show (parameter sets or notes only).
        case empty
        /// Wait for the next key frame (ask the PC for one).
        case needKey
        /// The decoder keeps failing: use the MJPEG stream instead.
        case failed
    }

    let layer = AVSampleBufferDisplayLayer()
    private var format: CMVideoFormatDescription?
    private var codec = CameraCodec.avc
    private var vps: [UInt8] = []
    private var sps: [UInt8] = []
    private var pps: [UInt8] = []
    private var waitingForKey = true
    private var failures = 0

    init() {
        layer.videoGravity = .resizeAspect
    }

    func configure(_ next: CameraCodec) {
        if codec != next {
            reset()
            codec = next
        }
    }

    func frame(key: Bool, accessUnit au: [UInt8]) -> Outcome {
        if key, codec == .hevc, let ps = H264.hevcSets(au), ps.vps != vps || ps.sps != sps || ps.pps != pps {
            guard let f = Self.formatDescription(sps: ps.sps, pps: ps.pps, vps: ps.vps) else { return fail() }
            format = f
            vps = ps.vps
            sps = ps.sps
            pps = ps.pps
            layer.sampleBufferRenderer.flush()
        } else if key, codec == .avc, let ps = H264.parameterSets(au), ps.sps != sps || ps.pps != pps {
            guard let f = Self.formatDescription(sps: ps.sps, pps: ps.pps) else { return fail() }
            format = f
            sps = ps.sps
            pps = ps.pps
            layer.flush()
        }
        guard let format else { return .needKey }
        if waitingForKey && !key { return .needKey }
        let avcc = H264.avcc(au, codec: codec)
        guard H264.hasPicture(au, codec: codec), !avcc.isEmpty else { return .empty }
        guard let sample = Self.sample(avcc, format: format) else { return fail() }
        if layer.status == .failed {
            layer.flush()
            return fail()
        }
        layer.enqueue(sample)
        waitingForKey = false
        failures = 0
        return .shown
    }

    /// After a failure the next key frame starts over; three in a row and the video is given up.
    private func fail() -> Outcome {
        waitingForKey = true
        failures += 1
        return failures >= 3 ? .failed : .needKey
    }

    func reset() {
        layer.flush()
        format = nil
        vps = []
        sps = []
        pps = []
        waitingForKey = true
        failures = 0
    }

    static func formatDescription(sps: [UInt8], pps: [UInt8], vps: [UInt8]? = nil) -> CMVideoFormatDescription? {
        var out: CMFormatDescription?
        let status: OSStatus = sps.withUnsafeBufferPointer { (s: UnsafeBufferPointer<UInt8>) -> OSStatus in
            pps.withUnsafeBufferPointer { (p: UnsafeBufferPointer<UInt8>) -> OSStatus in
                guard let sp = s.baseAddress, let pp = p.baseAddress else { return -1 }
                if let vps {
                    return vps.withUnsafeBufferPointer { v in
                        guard let vp = v.baseAddress else { return -1 }
                        return CMVideoFormatDescriptionCreateFromHEVCParameterSets(
                            allocator: kCFAllocatorDefault, parameterSetCount: 3, parameterSetPointers: [vp, sp, pp],
                            parameterSetSizes: [v.count, s.count, p.count], nalUnitHeaderLength: 4,
                            extensions: nil, formatDescriptionOut: &out)
                    }
                }
                let pointers: [UnsafePointer<UInt8>] = [sp, pp]
                let sizes: [Int] = [s.count, p.count]
                return CMVideoFormatDescriptionCreateFromH264ParameterSets(
                    allocator: kCFAllocatorDefault, parameterSetCount: 2, parameterSetPointers: pointers,
                    parameterSetSizes: sizes, nalUnitHeaderLength: 4, formatDescriptionOut: &out)
            }
        }
        return status == noErr ? out : nil
    }

    /// One access unit (AVCC) as a sample to show at once.
    static func sample(_ avcc: [UInt8], format: CMVideoFormatDescription) -> CMSampleBuffer? {
        let n = avcc.count
        var block: CMBlockBuffer?
        guard CMBlockBufferCreateWithMemoryBlock(allocator: kCFAllocatorDefault, memoryBlock: nil, blockLength: n,
                                                 blockAllocator: kCFAllocatorDefault, customBlockSource: nil,
                                                 offsetToData: 0, dataLength: n, flags: 0, blockBufferOut: &block) == kCMBlockBufferNoErr,
              let block else { return nil }
        let copied: OSStatus = avcc.withUnsafeBytes { (raw: UnsafeRawBufferPointer) -> OSStatus in
            guard let base = raw.baseAddress else { return -1 }
            return CMBlockBufferReplaceDataBytes(with: base, blockBuffer: block, offsetIntoDestination: 0, dataLength: n)
        }
        guard copied == kCMBlockBufferNoErr else { return nil }
        var sample: CMSampleBuffer?
        let sizes: [Int] = [n]
        guard CMSampleBufferCreateReady(allocator: kCFAllocatorDefault, dataBuffer: block, formatDescription: format,
                                        sampleCount: 1, sampleTimingEntryCount: 0, sampleTimingArray: nil,
                                        sampleSizeEntryCount: 1, sampleSizeArray: sizes, sampleBufferOut: &sample) == noErr,
              let sample else { return nil }
        if let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: true), CFArrayGetCount(attachments) > 0 {
            let dict = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self)
            CFDictionarySetValue(dict, Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
                                 Unmanaged.passUnretained(kCFBooleanTrue).toOpaque())
        }
        return sample
    }
}
