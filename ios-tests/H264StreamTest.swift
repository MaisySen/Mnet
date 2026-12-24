import Foundation

// Screen video as the engine hands it over (Annex-B access units) and as the
// display layer takes it (each unit after its length). No decoder, no screen.
@main
struct H264StreamTest {
    static func check(_ ok: Bool, _ what: String) {
        if !ok { fatalError("FAIL " + what) }
    }

    static let four: [UInt8] = [0, 0, 0, 1]
    static let three: [UInt8] = [0, 0, 1]
    static let sps: [UInt8] = [0x67, 0x42, 0xC0, 0x1F, 0xDA, 0x01]
    static let pps: [UInt8] = [0x68, 0xCE, 0x3C, 0x80]
    static let idr: [UInt8] = [0x65, 0x88, 0x84, 0x00, 0x33] // a zero inside is not a start code
    static let slice: [UInt8] = [0x41, 0x9A, 0x02]
    static let delimiter: [UInt8] = [0x09, 0xF0]

    static func main() {
        splits()
        parameterSets()
        lengths()
        print("PASS iPhone H.264 units, parameter sets and AVCC lengths")
    }

    static func units(_ bytes: [UInt8]) -> [[UInt8]] {
        H264Stream.units(Data(bytes)).map { [UInt8]($0) }
    }

    static func splits() {
        check(units(four + sps + four + pps + four + idr) == [sps, pps, idr], "4-byte start codes")
        check(units(three + sps + three + pps + three + idr) == [sps, pps, idr], "3-byte start codes")
        check(units(four + sps + three + pps + four + idr) == [sps, pps, idr], "both kinds in one unit")
        // The zero before a 3-byte code belongs to the 4-byte code, not to the unit before it.
        check(units(three + sps + [0] + three + idr) == [sps, idr], "a zero before a start code")
        check(units(three + idr + [0, 0]) == [idr], "padding at the end")
        check(units(three + idr + three) == [idr], "a start code at the end")
        check(units(three + three + idr) == [idr], "nothing between two start codes")
        check(units([0x12, 0x34] + three + idr) == [idr], "bytes before the first start code")
        check(units([]) == [] && units(idr) == [] && units([0, 0]) == [], "no start code")
        // A slice of a larger buffer starts at its own first byte.
        let whole = Data([0xFF, 0xFF] + four + idr)
        check(H264Stream.units(whole.dropFirst(2)).map { [UInt8]($0) } == [idr], "a slice of a buffer")
        let big: [UInt8] = [0x65] + [UInt8](repeating: 0x5A, count: 70_000)
        check(units(four + big) == [big], "a large unit")
    }

    static func parameterSets() {
        let sets = H264Stream.parameterSets([Data(sps), Data(pps), Data(idr)])
        check(sets.map { [UInt8]($0.sps) } == sps && sets.map { [UInt8]($0.pps) } == pps, "both found")
        let reversed = H264Stream.parameterSets([Data(pps), Data(sps)])
        check(reversed.map { [UInt8]($0.sps) } == sps && reversed.map { [UInt8]($0.pps) } == pps, "in either order")
        check(H264Stream.parameterSets([Data(sps), Data(idr)]) == nil, "no PPS")
        check(H264Stream.parameterSets([Data(pps), Data(idr)]) == nil, "no SPS")
        check(H264Stream.parameterSets([]) == nil && H264Stream.parameterSets([Data()]) == nil, "nothing")
        let other: [UInt8] = [0x67, 0x64, 0x00, 0x28]
        let first = H264Stream.parameterSets([Data(sps), Data(other), Data(pps)])
        check(first.map { [UInt8]($0.sps) } == sps, "the first SPS")
        // The type is the low five bits: nal_ref_idc does not change it.
        let low: [UInt8] = [0x27, 0x42], lowPPS: [UInt8] = [0x28, 0xCE]
        check(H264Stream.parameterSets([Data(low), Data(lowPPS)]).map { [UInt8]($0.sps) } == low, "any nal_ref_idc")
    }

    static func lengths() {
        let avcc = [UInt8](H264Stream.avcc([Data(sps), Data(pps), Data(idr)]))
        check(avcc == [0, 0, 0, 5] + idr, "parameter sets left out, the picture after its length")
        let two = [UInt8](H264Stream.avcc([Data(delimiter), Data(idr), Data(slice)]))
        let both: [UInt8] = [0, 0, 0, 5] + idr + [0, 0, 0, 3] + slice
        check(two == both, "the delimiter left out, each unit after its length")
        check(H264Stream.avcc([]).isEmpty && H264Stream.avcc([Data(sps), Data(pps)]).isEmpty, "nothing to draw")
        check(H264Stream.avcc([Data()]).isEmpty, "an empty unit")
        let long: [UInt8] = [0x41] + [UInt8](repeating: 0x11, count: 300)
        let prefixed: [UInt8] = [0, 0, 0x01, 0x2D] + long
        check([UInt8](H264Stream.avcc([Data(long)])) == prefixed, "a length over 255, big-endian")
        // Annex-B in, AVCC out: what a keyframe becomes.
        let key = H264Stream.avcc(H264Stream.units(Data(four + delimiter + four + sps + four + pps + three + idr)))
        check([UInt8](key) == [0, 0, 0, 5] + idr, "a whole keyframe")
    }
}
