// Fails for a picture of an iPhone page that had not been drawn yet: below the
// status bar, almost every pixel the same colour. Used by the pictures job of
// .github/workflows/ios.yml, built once with
//   xcrun swiftc -O scripts/check-iphone-pictures.swift -o build/check-pictures
// and run with the pictures to check. Exit 1: a blank picture; 2: unreadable.
import CoreGraphics
import Foundation
import ImageIO

// Share of pixels that must differ from the page's main colour. The emptiest
// real page, the cover with the Mnet mark and its name, has well over this.
let least = 0.004
var blank: [String] = []

for path in CommandLine.arguments.dropFirst() {
    guard let source = CGImageSourceCreateWithURL(URL(fileURLWithPath: path) as CFURL, nil),
          let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else {
        FileHandle.standardError.write(Data("cannot read \(path)\n".utf8))
        exit(2)
    }
    // Small enough to be quick, large enough to keep a line of text.
    let width = 150, height = 325
    var pixels = [UInt8](repeating: 0, count: width * height * 4)
    let drawn = pixels.withUnsafeMutableBytes { buffer -> Bool in
        guard let context = CGContext(data: buffer.baseAddress, width: width, height: height, bitsPerComponent: 8,
                                      bytesPerRow: width * 4, space: CGColorSpaceCreateDeviceRGB(),
                                      bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return false }
        context.interpolationQuality = .medium
        context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
        return true
    }
    guard drawn else {
        FileHandle.standardError.write(Data("cannot draw \(path)\n".utf8))
        exit(2)
    }
    // The first rows in memory are the top of the picture: leave out the
    // status bar, which is there even before the app draws anything.
    var colours: [UInt32] = []
    colours.reserveCapacity(width * height)
    var counts: [UInt32: Int] = [:]
    for y in (height * 8 / 100)..<height {
        for x in 0..<width {
            let i = (y * width + x) * 4
            let colour = UInt32(pixels[i]) << 16 | UInt32(pixels[i + 1]) << 8 | UInt32(pixels[i + 2])
            colours.append(colour)
            counts[colour, default: 0] += 1
        }
    }
    let main = counts.max { $0.value < $1.value }?.key ?? 0
    func far(_ a: UInt32, _ b: UInt32) -> Bool {
        // In small steps: the Swift of an older Xcode gives up on this in one line.
        let shifts: [UInt32] = [16, 8, 0]
        for shift in shifts {
            let one = Int((a >> shift) & 255)
            let other = Int((b >> shift) & 255)
            if abs(one - other) > 24 { return true }
        }
        return false
    }
    let share = Double(colours.filter { far($0, main) }.count) / Double(max(colours.count, 1))
    let name = URL(fileURLWithPath: path).lastPathComponent
    FileHandle.standardOutput.write(Data(String(format: "%@: %.1f%% drawn\n", name, share * 100).utf8))
    if share < least { blank.append(name) }
}

if !blank.isEmpty {
    FileHandle.standardError.write(Data("blank: \(blank.joined(separator: " "))\n".utf8))
    exit(1)
}
