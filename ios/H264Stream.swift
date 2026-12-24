import Foundation

// Screen video as the engine hands it over: H.264 access units in Annex-B form,
// each NAL unit after a 00 00 01 or 00 00 00 01 start code, a keyframe with its
// parameter sets (SPS, PPS) in front. The display layer takes AVCC instead:
// each unit after its length in four bytes, the parameter sets apart, in the
// format description (VideoRenderer.swift). Foundation only, so it is tested
// without a screen (ios-tests/H264StreamTest.swift).
enum H264Stream {
    // NAL unit types, the low five bits of a unit's first byte.
    static let spsType: UInt8 = 7
    static let ppsType: UInt8 = 8
    static let delimiterType: UInt8 = 9

    // The NAL units of one access unit, without their start codes. Each is a
    // copy: the engine's buffer is lent only for the call that brings it.
    static func units(_ annexB: Data) -> [Data] {
        let bytes = [UInt8](annexB)
        var out: [Data] = []
        var start = nextStartCode(bytes, from: 0)
        while start < bytes.count {
            let from = start + 3
            let next = nextStartCode(bytes, from: from)
            // A unit never ends in a zero byte: a zero before a start code is
            // the first byte of a 4-byte one, or padding.
            var to = next
            while to > from && bytes[to - 1] == 0 { to -= 1 }
            if to > from { out.append(Data(bytes[from..<to])) }
            start = next
        }
        return out
    }

    // The first SPS and the first PPS, or nil without both.
    static func parameterSets(_ units: [Data]) -> (sps: Data, pps: Data)? {
        var sps: Data?
        var pps: Data?
        for unit in units {
            guard let head = unit.first else { continue }
            let type = head & 0x1F
            if type == spsType && sps == nil { sps = unit }
            if type == ppsType && pps == nil { pps = unit }
        }
        guard let sps, let pps else { return nil }
        return (sps: sps, pps: pps)
    }

    // The units as the display layer takes them: each after its length in four
    // bytes, big-endian. Parameter sets and access unit delimiters are left
    // out; the format description carries the sets.
    static func avcc(_ units: [Data]) -> Data {
        var out = Data()
        for unit in units {
            guard let head = unit.first else { continue }
            let type = head & 0x1F
            if type == spsType || type == ppsType || type == delimiterType { continue }
            let length = UInt32(unit.count)
            out.append(contentsOf: [UInt8(length >> 24 & 0xFF), UInt8(length >> 16 & 0xFF), UInt8(length >> 8 & 0xFF), UInt8(length & 0xFF)])
            out.append(unit)
        }
        return out
    }

    // Where the next 00 00 01 starts, or the length when there is none.
    private static func nextStartCode(_ bytes: [UInt8], from: Int) -> Int {
        var i = from
        while i + 2 < bytes.count {
            if bytes[i] == 0 && bytes[i + 1] == 0 && bytes[i + 2] == 1 { return i }
            i += 1
        }
        return bytes.count
    }
}
