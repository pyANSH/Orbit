// SPDX-License-Identifier: GPL-3.0-or-later
import Foundation
import XCTest
#if canImport(OrbitCore)
@testable import OrbitCore
#else
@testable import Orbit
#endif

final class VideoStreamTests: XCTestCase {
    func testRecordsAcrossChunks() throws {
        let cfg = Array(#"{"codec":"avc1.640028","w":1920,"h":1080,"fps":60,"target":{"monitor":1,"window":"","title":"x"}}"#.utf8)
        let frame: [UInt8] = [0, 0, 0, 42] + [0, 0, 0, 1, 0x65, 9, 9]
        var all = VideoParser.encode(type: 1, payload: cfg)
        all += VideoParser.encode(type: 2, payload: frame, flags: 1)
        all += VideoParser.encode(type: 0, payload: [])
        all += VideoParser.encode(type: 4, payload: Array(#"{"fps":58,"held":true}"#.utf8))
        all += VideoParser.encode(type: 3, payload: Array(#"{"x":1.5,"y":0.2,"on":true,"shape":"text"}"#.utf8))
        all += VideoParser.encode(type: 9, payload: [1, 2, 3]) // unknown: skipped
        all += VideoParser.encode(type: 1, payload: Array(#"{"w":0,"h":0}"#.utf8)) // no size: skipped
        let p = VideoParser()
        var got: [VideoRecord] = []
        var i = 0
        while i < all.count { // 3-byte chunks: every header and payload is split somewhere
            got += try p.feed(Data(all[i..<min(i + 3, all.count)]))
            i += 3
        }
        XCTAssertEqual(got.count, 5)
        guard case .config(let c) = got[0] else { return XCTFail("\(got[0])") }
        XCTAssertEqual(c.w, 1920)
        XCTAssertEqual(c.target?.monitor, 1)
        XCTAssertEqual(got[1], .frame(key: true, captureMs: 42, data: [0, 0, 0, 1, 0x65, 9, 9]))
        XCTAssertEqual(got[2], .keepAlive)
        guard case .info(let info) = got[3], case .cursor(let cur) = got[4] else { return XCTFail() }
        XCTAssertEqual(info.held, true)
        XCTAssertEqual(cur.point?.0, 1)
        XCTAssertNil(VideoCursor(x: 0.5, y: 0.5, on: false).point)
    }

    func testBadMagicAndHugeRecords() {
        XCTAssertThrowsError(try VideoParser().feed(Data("HTTP/1.1 200".utf8)))
        XCTAssertThrowsError(try VideoParser(maxRecord: 10).feed(Data(VideoParser.encode(type: 2, payload: [UInt8](repeating: 0, count: 11)))))
    }

    func testH264() {
        let sps: [UInt8] = [0x67, 0x64, 0, 0x28], pps: [UInt8] = [0x68, 0xEE, 0x3C, 0x80]
        var au: [UInt8] = [0, 0, 0, 1, 0x09, 0x10, 0, 0, 0, 1]
        au += sps
        au += [0, 0, 1]
        au += pps
        au += [0, 0, 0, 1, 0x65, 1, 2, 3, 0, 0, 1, 0x06, 5]
        let ps = H264.parameterSets(au)
        XCTAssertEqual(ps?.sps, sps)
        XCTAssertEqual(ps?.pps, pps)
        XCTAssertEqual(H264.avcc(au), [0, 0, 0, 4, 0x65, 1, 2, 3, 0, 0, 0, 2, 0x06, 5])
        XCTAssertNil(H264.parameterSets([0, 0, 0, 1, 0x41, 1]))
        XCTAssertEqual(H264.avcc([0, 0, 1, 0x41, 7]), [0, 0, 0, 2, 0x41, 7])
    }

    func testMjpegParts() throws {
        let a: [UInt8] = [0xFF, 0xD8, 1, 2, 0xFF, 0xD9], b: [UInt8] = [0xFF, 0xD8, 13, 10, 13, 10, 0xFF, 0xD9]
        func part(_ j: [UInt8]) -> [UInt8] { Array("--frame\r\nContent-Type: image/jpeg\r\nContent-Length: \(j.count)\r\n\r\n".utf8) + j + [13, 10] }
        let all = part(a) + part(b)
        let p = MjpegParser()
        var got: [Data] = []
        for byte in all { got += try p.feed(Data([byte])) }
        XCTAssertEqual(got, [Data(a), Data(b)])
        XCTAssertThrowsError(try MjpegParser().feed(Data("--frame\r\nContent-Type: image/jpeg\r\n\r\nxx".utf8)))
        XCTAssertThrowsError(try MjpegParser().feed(Data("<html>\r\n\r\n".utf8)))
    }
}
