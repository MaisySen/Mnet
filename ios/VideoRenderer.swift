import AVFoundation
import CoreMedia
import SwiftUI
import UIKit

// The other screen as video: the engine's H.264 access units, decoded in
// hardware by an AVSampleBufferDisplayLayer. Each viewing run has a renderer of
// its own (Viewer.swift), so a unit of an earlier session never reaches the
// next one's decoder.
//
// Threads: the engine's thread only splits a unit into copies of its NAL units
// and hands them to a serial queue of this renderer's own, where every sample
// is made and given to the layer; the engine never waits for the main thread.
// What waits on the queue is bounded in units and bytes, as on Android: past
// that, and when the layer has no room for a delta, decoding is behind, and it
// starts again at the next keyframe. The size is told on the main queue. The
// view that owns the layer is made and let go of on the main thread.
final class VideoRenderer: ObservableObject, @unchecked Sendable {
    // The picture's size in its own pixels, from the stream's SPS. nil until
    // the first keyframe is given to the layer.
    @Published private(set) var size: CGSize?
    let layer: AVSampleBufferDisplayLayer
    // The view whose own layer is the display layer. Main thread only.
    let surface: VideoSurface

    // A larger side than this is not a screen: such an SPS opens no decoder, as
    // on Android (VideoDecoder.LARGEST_SIDE).
    static let largestSide: Int32 = 4096
    // At most one request for a keyframe in this long, so a decoder that keeps
    // failing does not make the other side's encoder a stream of them.
    static let askGap: UInt64 = 500_000_000
    // While no keyframe has come, asked again after this many seconds: a request
    // can be lost on the way or come too early to be kept.
    static let askAgain: Double = 1
    // At most this many units wait on the queue, and at most this many bytes:
    // two seconds of video at 60 a second, as on Android (VideoDecoder).
    static let mostUnits = 120
    static let mostBytes = 16 << 20

    private let queue = DispatchQueue(label: "au.fintex.mnet.video", qos: .userInteractive)
    private let askKey: @Sendable (VideoRenderer) -> Void

    // The queue's only.
    private var format: CMVideoFormatDescription?
    private var sets: (sps: Data, pps: Data)?
    private var told: CGSize?
    // Deltas are dropped until a keyframe: what they follow from is gone, or never came.
    private var awaitKey = true
    private var stopped = false
    private var askedAt: UInt64 = 0 // uptime of the last request that left; 0 for none

    // What waits on the queue, under pending: counted on the engine's thread as
    // each unit is handed over, and on the queue as each one is taken, on every
    // path. A keyframe, or a queue over its bound, makes everything waiting
    // before it unnecessary: it starts a new generation, and units of an older
    // one are dropped as they come up, without counting.
    private let pending = NSLock()
    private var waitingUnits = 0
    private var waitingBytes = 0
    private var generation = 0
    // After an overflow, deltas are dropped on the engine's thread until a
    // keyframe, without a block on the queue for each.
    private var shedding = false

    // askKey is told, on this renderer's queue, that the other side should send
    // a keyframe. It must not block.
    @MainActor
    init(askKey: @escaping @Sendable (VideoRenderer) -> Void) {
        let surface = VideoSurface()
        surface.isUserInteractionEnabled = false // the page takes the taps and maps them
        surface.backgroundColor = .black
        surface.videoLayer.videoGravity = .resizeAspect
        self.surface = surface
        self.layer = surface.videoLayer
        self.askKey = askKey
    }

    deinit {
        // UIKit's view goes on the main thread, whichever thread lets go of this last.
        let surface = self.surface
        DispatchQueue.main.async { withExtendedLifetime(surface) {} }
    }

    // The engine's thread: one access unit, in order, from a keyframe. Its NAL
    // units are copied out of the engine's buffer before this returns.
    func enqueue(_ data: Data, key: Bool) {
        let units = H264Stream.units(data)
        guard !units.isEmpty else {
            // Bytes with no start code hold no unit: the picture they were is lost.
            if !data.isEmpty { queue.async { self.lose() } }
            return
        }
        let bytes = units.reduce(0) { $0 + $1.count }
        pending.lock()
        if key {
            generation += 1
            waitingUnits = 0
            waitingBytes = 0
            shedding = false
        } else if shedding {
            pending.unlock()
            return
        } else if waitingUnits >= Self.mostUnits || waitingBytes + bytes > Self.mostBytes {
            generation += 1
            waitingUnits = 0
            waitingBytes = 0
            shedding = true
            pending.unlock()
            queue.async { self.lose() }
            return
        }
        waitingUnits += 1
        waitingBytes += bytes
        let mine = generation
        pending.unlock()
        queue.async { self.take(units, key: key, bytes: bytes, generation: mine) }
    }

    // Any thread: what waits is dropped and decoding starts again at the next
    // keyframe, which the other side is asked for if video was showing. Used on
    // coming back to the app, when the system may have taken the decoder away.
    // The last picture stays until then.
    func flush() {
        queue.async {
            guard !self.stopped else { return }
            if self.awaitKey {
                self.layer.flush()
            } else {
                self.lose()
            }
        }
    }

    // Any thread: this run is over. Nothing more is decoded or asked for; the
    // last picture stays while the page still shows it.
    func stop() {
        queue.async {
            self.stopped = true
            self.layer.flush()
        }
    }

    // Any thread: a request that never left does not count against the next one.
    func askFailed() {
        queue.async { self.askedAt = 0 }
    }

    // The queue: a unit handed over, unless a newer keyframe or an overflow
    // made it unnecessary. Its count is given back first, whatever comes next.
    private func take(_ units: [Data], key: Bool, bytes: Int, generation mine: Int) {
        pending.lock()
        let current = mine == generation
        if current {
            waitingUnits -= 1
            waitingBytes -= bytes
        }
        pending.unlock()
        guard current else { return }
        decode(units, key: key)
    }

    // The queue: one access unit into a sample for the layer.
    private func decode(_ units: [Data], key: Bool) {
        guard !stopped else { return }
        // After an error, or once the system took its decoder away, the layer
        // draws nothing more until it is flushed, and then starts at a keyframe.
        if layer.status == .failed || layer.requiresFlushToResumeDecoding {
            if key {
                layer.flush()
            } else {
                lose()
                return
            }
        }
        if !key && awaitKey { return }
        // A delta the layer has no room for: decoding is behind, and the units
        // after it cannot be decoded without it.
        if !key && !layer.isReadyForMoreMediaData {
            lose()
            return
        }
        var changed = false
        if key, let next = H264Stream.parameterSets(units), format == nil || sets?.sps != next.sps || sets?.pps != next.pps {
            guard let made = Self.describe(next) else {
                format = nil
                sets = nil
                lose()
                return
            }
            format = made
            sets = next
            changed = true
        }
        // A keyframe without its parameter sets, and none before it: nothing to decode with.
        guard let format else {
            lose()
            return
        }
        let avcc = H264Stream.avcc(units)
        guard !avcc.isEmpty else {
            // Only parameter sets or a delimiter: no picture. New sets leave
            // nothing that the units after them can be decoded against, and a
            // keyframe still awaited is asked for.
            if changed || awaitKey { lose() }
            return
        }
        guard let sample = Self.sample(avcc, format) else {
            lose()
            return
        }
        // A keyframe makes what the layer still holds unnecessary, and must find room.
        if key && !layer.isReadyForMoreMediaData { layer.flush() }
        layer.enqueue(sample)
        guard key else { return }
        // Only now, with a picture to decode from, does video go on, at this size.
        awaitKey = false
        let dimensions = CMVideoFormatDescriptionGetDimensions(format)
        let shown = CGSize(width: CGFloat(dimensions.width), height: CGFloat(dimensions.height))
        if shown != told {
            told = shown
            DispatchQueue.main.async { self.size = shown }
        }
    }

    // The queue: the picture is lost. What waits is dropped, nothing more is
    // drawn until the next keyframe, and the other side is asked for one.
    private func lose() {
        layer.flush()
        awaitKey = true
        ask()
    }

    // The queue: at most once per askGap, and again after askAgain for as long
    // as no keyframe has come.
    private func ask() {
        guard !stopped, awaitKey else { return }
        let now = DispatchTime.now().uptimeNanoseconds
        if askedAt != 0 && now < askedAt + Self.askGap { return }
        askedAt = now
        askKey(self)
        queue.asyncAfter(deadline: .now() + Self.askAgain) { [weak self] in self?.ask() }
    }

    // A format description from the parameter sets, with 4-byte lengths before
    // each unit. nil for sets the system cannot read or a size no screen has.
    private static func describe(_ sets: (sps: Data, pps: Data)) -> CMVideoFormatDescription? {
        let sps = [UInt8](sets.sps)
        let pps = [UInt8](sets.pps)
        var made: CMFormatDescription?
        // The pointers are good only inside these closures, so the call is made there.
        let status = sps.withUnsafeBufferPointer { spsBytes -> OSStatus in
            pps.withUnsafeBufferPointer { ppsBytes -> OSStatus in
                guard let spsBase = spsBytes.baseAddress, let ppsBase = ppsBytes.baseAddress else {
                    return kCMFormatDescriptionError_InvalidParameter
                }
                let pointers: [UnsafePointer<UInt8>] = [spsBase, ppsBase]
                let sizes: [Int] = [spsBytes.count, ppsBytes.count]
                return CMVideoFormatDescriptionCreateFromH264ParameterSets(
                    allocator: kCFAllocatorDefault,
                    parameterSetCount: 2,
                    parameterSetPointers: pointers,
                    parameterSetSizes: sizes,
                    nalUnitHeaderLength: 4,
                    formatDescriptionOut: &made)
            }
        }
        guard status == noErr, let made else { return nil }
        let dimensions = CMVideoFormatDescriptionGetDimensions(made)
        guard dimensions.width > 0, dimensions.height > 0,
              dimensions.width <= largestSide, dimensions.height <= largestSide else { return nil }
        return made
    }

    // One sample of AVCC units, with no clock: it shows as soon as it is
    // decoded. The block buffer owns a copy of the bytes for as long as the
    // layer keeps the sample.
    private static func sample(_ avcc: Data, _ format: CMVideoFormatDescription) -> CMSampleBuffer? {
        let count = avcc.count
        var made: CMBlockBuffer?
        guard CMBlockBufferCreateWithMemoryBlock(
                allocator: kCFAllocatorDefault,
                memoryBlock: nil,
                blockLength: count,
                blockAllocator: kCFAllocatorDefault,
                customBlockSource: nil,
                offsetToData: 0,
                dataLength: count,
                flags: 0,
                blockBufferOut: &made) == kCMBlockBufferNoErr,
              let block = made,
              CMBlockBufferAssureBlockMemory(block) == kCMBlockBufferNoErr else { return nil }
        let copied = avcc.withUnsafeBytes { (bytes: UnsafeRawBufferPointer) -> OSStatus in
            guard let base = bytes.baseAddress else { return kCMBlockBufferBadPointerParameterErr }
            return CMBlockBufferReplaceDataBytes(with: base, blockBuffer: block, offsetIntoDestination: 0, dataLength: count)
        }
        guard copied == kCMBlockBufferNoErr else { return nil }
        var sample: CMSampleBuffer?
        let sizes: [Int] = [count]
        guard CMSampleBufferCreateReady(
                allocator: kCFAllocatorDefault,
                dataBuffer: block,
                formatDescription: format,
                sampleCount: 1,
                sampleTimingEntryCount: 0,
                sampleTimingArray: nil,
                sampleSizeEntryCount: 1,
                sampleSizeArray: sizes,
                sampleBufferOut: &sample) == noErr,
              let ready = sample else { return nil }
        if let attachments = CMSampleBufferGetSampleAttachmentsArray(ready, createIfNecessary: true),
           CFArrayGetCount(attachments) > 0 {
            let first = unsafeBitCast(CFArrayGetValueAtIndex(attachments, 0), to: CFMutableDictionary.self)
            CFDictionarySetValue(first,
                                 Unmanaged.passUnretained(kCMSampleAttachmentKey_DisplayImmediately).toOpaque(),
                                 Unmanaged.passUnretained(kCFBooleanTrue).toOpaque())
        }
        return ready
    }
}

// The view the video is drawn in: its own layer is the display layer, so
// UIKit sizes it with the view and never animates it.
final class VideoSurface: UIView {
    override class var layerClass: AnyClass { AVSampleBufferDisplayLayer.self }

    // layerClass makes the view's layer one.
    var videoLayer: AVSampleBufferDisplayLayer { layer as! AVSampleBufferDisplayLayer }
}

// The video on the page, in the frame the screen's picture would have. It holds
// the renderer's own view, so the renderer of the next run takes its place
// without a new page view. Touches go through to the page, which maps them.
struct VideoLayerView: UIViewRepresentable {
    let renderer: VideoRenderer

    func makeUIView(context: Context) -> VideoHolder {
        let holder = VideoHolder()
        holder.isUserInteractionEnabled = false
        holder.backgroundColor = .black
        holder.show(renderer.surface)
        return holder
    }

    func updateUIView(_ holder: VideoHolder, context: Context) {
        holder.show(renderer.surface)
    }
}

// The page's view for the video. The surface it shows fills it; one that a
// newer holder has taken is left alone.
final class VideoHolder: UIView {
    private weak var shown: UIView?

    func show(_ surface: UIView) {
        if shown === surface && surface.superview === self { return }
        if let old = shown, old !== surface, old.superview === self { old.removeFromSuperview() }
        surface.frame = bounds
        addSubview(surface)
        shown = surface
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        if let shown, shown.superview === self { shown.frame = bounds }
    }
}
