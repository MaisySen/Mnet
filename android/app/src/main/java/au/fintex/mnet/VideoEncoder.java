package au.fintex.mnet;

import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.os.Build;
import android.os.Bundle;
import android.view.Surface;

import java.nio.ByteBuffer;
import java.util.ArrayDeque;
import java.util.Iterator;

/**
 * The hardware H.264 encoder for one shared screen, fed straight from the
 * virtual display through its input surface. The engine takes what it makes
 * as units: [kind][flags][data], kind 1 an Annex-B access unit (flags bit 0
 * a keyframe, with the parameter sets in front), kind 2 a still JPEG for the
 * viewer to show until the next keyframe.
 *
 * Threads: one output thread of its own drains the codec (dequeueOutputBuffer
 * with a short timeout) and is the only one that touches output buffers. Any
 * thread may ask for a unit, a bitrate or a keyframe. stop() ends the output
 * thread before it releases the codec, and nothing calls the codec after that.
 */
final class VideoEncoder {
    static final String MIME = MediaFormat.MIMETYPE_VIDEO_AVC;
    static final int VIDEO = 1, STILL = 2;
    /** Bit 0 of a unit's flags: decoding can start here. */
    static final int KEY = 1;
    /** At most this many units wait for the engine: two seconds of video at 60 a second. */
    static final int MOST_UNITS = 120;
    /** What next() gives once the codec has failed: too short for a unit, so the engine ends the screen as a failed capture does. */
    static final byte[] FAILED = {0};

    static final int FRAME_RATE = 60;
    /** The rate for a size the encoder cannot run at 60 a second: what it is asked for, and the least a size must take. */
    static final int SLOWER_RATE = 30;
    static final int KEY_INTERVAL_SECONDS = 10;
    /** A still screen is encoded again after this long, so it sharpens and a keyframe asked for comes. */
    static final long REPEAT_AFTER_US = 100_000;
    private static final long DRAIN_TIMEOUT_US = 10_000;
    private static final long STOP_WAIT_MS = 500;
    /** While deltas wait for a keyframe, it is asked for again this often, for a codec that missed the request. */
    private static final long ASK_AGAIN_NS = 1_000_000_000L;

    /** The MediaCodec calls this class makes; tests give it a fake. */
    interface Codec {
        /** Whether the encoder takes this size at this many pictures a second. */
        boolean supports(int width, int height, int fps);
        void configure(MediaFormat format);
        Surface createInputSurface();
        void start();
        int dequeueOutputBuffer(MediaCodec.BufferInfo info, long timeoutUs);
        ByteBuffer getOutputBuffer(int index);
        MediaFormat getOutputFormat();
        void releaseOutputBuffer(int index);
        void setParameters(Bundle params);
        void stop();
        void release();
    }

    /** The phone's own AVC encoder, or null when it has none (some emulators). */
    static VideoEncoder avc() {
        MediaCodec codec;
        try {
            codec = MediaCodec.createEncoderByType(MIME);
        } catch (Exception none) {
            return null;
        }
        MediaCodecInfo.VideoCapabilities sizes = null;
        try {
            sizes = codec.getCodecInfo().getCapabilitiesForType(MIME).getVideoCapabilities();
        } catch (RuntimeException unknown) {
        }
        return new VideoEncoder(new Hardware(codec, sizes));
    }

    private static final class Hardware implements Codec {
        private final MediaCodec codec;
        private final MediaCodecInfo.VideoCapabilities sizes;

        Hardware(MediaCodec codec, MediaCodecInfo.VideoCapabilities sizes) {
            this.codec = codec;
            this.sizes = sizes;
        }

        @Override public boolean supports(int width, int height, int fps) { return sizes != null && sizes.areSizeAndRateSupported(width, height, fps); }
        @Override public void configure(MediaFormat format) { codec.configure(format, null, null, MediaCodec.CONFIGURE_FLAG_ENCODE); }
        @Override public Surface createInputSurface() { return codec.createInputSurface(); }
        @Override public void start() { codec.start(); }
        @Override public int dequeueOutputBuffer(MediaCodec.BufferInfo info, long timeoutUs) { return codec.dequeueOutputBuffer(info, timeoutUs); }
        @Override public ByteBuffer getOutputBuffer(int index) { return codec.getOutputBuffer(index); }
        @Override public MediaFormat getOutputFormat() { return codec.getOutputFormat(); }
        @Override public void releaseOutputBuffer(int index) { codec.releaseOutputBuffer(index, false); }
        @Override public void setParameters(Bundle params) { codec.setParameters(params); }
        @Override public void stop() { codec.stop(); }
        @Override public void release() { codec.release(); }
    }

    /**
     * The largest size with the screen's shape within the limits, never
     * larger than the screen itself. Each side is rounded down to a multiple
     * of 16 on its own (encoders work in 16-pixel blocks), and is at least 16.
     */
    static int[] fit(int w, int h, int maxW, int maxH) {
        if (w <= 0 || h <= 0) throw new IllegalArgumentException("Screen size unavailable");
        long num = 1, den = 1;
        // The tighter limit sets the scale; exact in integers, so a limit is never missed by rounding.
        if ((long) maxW * h <= (long) maxH * w) {
            if (maxW < w) { num = Math.max(0, maxW); den = w; }
        } else if (maxH < h) {
            num = Math.max(0, maxH); den = h;
        }
        int fw = (int) (w * num / den), fh = (int) (h * num / den);
        return new int[]{Math.max(16, fw / 16 * 16), Math.max(16, fh / 16 * 16)};
    }

    /**
     * The video size for a screen: the largest this encoder takes at 30
     * pictures a second at least, up to the size pictures are shared at
     * (CaptureEncoder.size). It steps down a sixteenth at a time while
     * VideoCapabilities.areSizeAndRateSupported says no, which covers the
     * encoder's largest sides, its block limits and its speed. Null when it
     * takes no size at all.
     */
    int[] size(int screenW, int screenH) {
        int[] largest = CaptureEncoder.size(screenW, screenH);
        int maxW = largest[0], maxH = largest[1];
        int[] last = null;
        for (int step = 0; step < 64; step++) {
            int[] s = fit(screenW, screenH, maxW, maxH);
            if (last != null && s[0] == last[0] && s[1] == last[1]) return null;
            try {
                if (codec.supports(s[0], s[1], SLOWER_RATE)) return s;
            } catch (RuntimeException unknown) {
                return null;
            }
            last = s;
            maxW = s[0] - Math.max(16, s[0] / 16);
            maxH = s[1] - Math.max(16, s[1] / 16);
        }
        return null;
    }

    /**
     * What the encoder is set up with. KEY_PRIORITY needs Android 6,
     * KEY_MAX_B_FRAMES Android 10 and KEY_LATENCY Android 11. No B-frames:
     * units go in decode order with no presentation times, and a B-frame
     * would hold a picture back until the one after it.
     */
    static MediaFormat format(int w, int h, int bitrate, int sdk) {
        return format(w, h, bitrate, FRAME_RATE, sdk);
    }

    /** The same at fps pictures a second, the rate the encoder is told to expect. */
    static MediaFormat format(int w, int h, int bitrate, int fps, int sdk) {
        MediaFormat f = MediaFormat.createVideoFormat(MIME, w, h);
        f.setInteger(MediaFormat.KEY_COLOR_FORMAT, MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface);
        f.setInteger(MediaFormat.KEY_BIT_RATE, bitrate);
        f.setInteger(MediaFormat.KEY_FRAME_RATE, fps);
        f.setInteger(MediaFormat.KEY_I_FRAME_INTERVAL, KEY_INTERVAL_SECONDS);
        f.setLong(MediaFormat.KEY_REPEAT_PREVIOUS_FRAME_AFTER, REPEAT_AFTER_US);
        if (sdk >= 23) f.setInteger(MediaFormat.KEY_PRIORITY, 0); // realtime
        if (sdk >= 29) f.setInteger(MediaFormat.KEY_MAX_B_FRAMES, 0);
        if (sdk >= 30) f.setInteger(MediaFormat.KEY_LATENCY, 1);
        f.setInteger(MediaFormat.KEY_BITRATE_MODE, MediaCodecInfo.EncoderCapabilities.BITRATE_MODE_VBR);
        return f;
    }

    /** One unit for the engine. A keyframe carries the parameter sets in front of its own data. The buffer is not moved. */
    static byte[] unit(int kind, boolean key, byte[] config, ByteBuffer data) {
        ByteBuffer d = data.duplicate();
        byte[] head = key && config != null ? config : new byte[0];
        byte[] out = new byte[2 + head.length + d.remaining()];
        out[0] = (byte) kind;
        out[1] = (byte) (key ? KEY : 0);
        System.arraycopy(head, 0, out, 2, head.length);
        d.get(out, 2 + head.length, d.remaining());
        return out;
    }

    /**
     * Where a point of the video lands on the screen, or null when it is on
     * a bar. Android's mirroring draws the screen into the video keeping its
     * shape, centred (LogicalDisplay.configureDisplayLocked, in whole
     * pixels), so a video whose sides were rounded to 16 has thin bars that
     * plain scaling would get wrong by up to their width.
     */
    static float[] onScreen(double x, double y, int w, int h, int screenW, int screenH) {
        return onScreen(x, y, w, h, screenW, screenH, false);
    }

    /**
     * Like onScreen, but a point on a bar is taken to the nearest edge of the
     * screen: a finger dragged from the edge of the picture starts at the edge
     * of the screen. Null only for sizes that are not sizes.
     */
    static float[] nearestOnScreen(double x, double y, int w, int h, int screenW, int screenH) {
        return onScreen(x, y, w, h, screenW, screenH, true);
    }

    private static float[] onScreen(double x, double y, int w, int h, int screenW, int screenH, boolean nearest) {
        if (w <= 0 || h <= 0 || screenW <= 0 || screenH <= 0) return null;
        int shownW, shownH;
        if ((long) w * screenH < (long) h * screenW) {
            shownW = w;
            shownH = (int) ((long) screenH * w / screenW);
        } else {
            shownW = (int) ((long) screenW * h / screenH);
            shownH = h;
        }
        if (shownW <= 0 || shownH <= 0) return null;
        int left = (w - shownW) / 2, top = (h - shownH) / 2;
        double sx = (x - left) * screenW / shownW, sy = (y - top) * screenH / shownH;
        if (nearest && !Double.isNaN(sx) && !Double.isNaN(sy)) {
            sx = Math.max(0, Math.min(screenW - 1, sx));
            sy = Math.max(0, Math.min(screenH - 1, sy));
        }
        if (!(sx >= 0 && sy >= 0 && sx < screenW && sy < screenH)) return null;
        return new float[]{(float) sx, (float) sy};
    }

    private final Codec codec;
    // The queue and every state below; the output thread waits for nothing while it holds it.
    private final Object lock = new Object();
    private final ArrayDeque<byte[]> units = new ArrayDeque<>();
    private byte[] config;
    // The screen is off: the still shows, and video waits for the screen to come on.
    private boolean dark;
    // Deltas are dropped until a keyframe: what they follow from was dropped.
    private boolean awaitKey;
    private long askedAt;
    private boolean failed;
    private boolean running;
    private boolean released;
    private Thread output;
    private Surface surface;

    VideoEncoder(Codec codec) { this.codec = codec; }

    /**
     * The rate to run this size at: 60 a second when the encoder takes that,
     * else 30, which size() made sure it takes.
     */
    int frameRate(int w, int h) {
        try {
            return codec.supports(w, h, FRAME_RATE) ? FRAME_RATE : SLOWER_RATE;
        } catch (RuntimeException unknown) {
            return SLOWER_RATE;
        }
    }

    /**
     * Configures and starts the codec at this size and bitrate, at the rate
     * frameRate gives, and its output thread. False, with the codec released,
     * when it cannot. A fresh codec's first unit is a keyframe, which the
     * engine relies on.
     */
    boolean start(int w, int h, int bitrate) {
        synchronized (lock) {
            if (released || running) return false;
        }
        Surface input = null;
        try {
            codec.configure(format(w, h, bitrate, frameRate(w, h), Build.VERSION.SDK_INT));
            input = codec.createInputSurface();
            codec.start();
            synchronized (lock) {
                // Stopped meanwhile: stop() released the codec, the surface goes below.
                if (released) return false;
                surface = input;
                input = null;
                running = true;
                output = new Thread(this::drain, "video-encoder");
                output.start();
            }
            return true;
        } catch (RuntimeException unusable) {
            stop();
            return false;
        } finally {
            // A surface this start made and did not hand over.
            if (input != null) input.release();
        }
    }

    /** The codec's input surface, for the virtual display to draw into. */
    Surface surface() {
        synchronized (lock) {
            return surface;
        }
    }

    /**
     * The next unit, waiting for one no longer than waitMs: the engine waits
     * for this call before it stops the encoder. Null when none came.
     */
    byte[] next(long waitMs) {
        long end = System.nanoTime() + Math.max(0, Math.min(waitMs, 60_000)) * 1_000_000L;
        synchronized (lock) {
            while (units.isEmpty() && running && !failed) {
                long left = end - System.nanoTime();
                if (left <= 0) break;
                try {
                    lock.wait(Math.max(1, (left + 999_999) / 1_000_000));
                } catch (InterruptedException stopped) {
                    Thread.currentThread().interrupt();
                    break;
                }
            }
            if (!units.isEmpty()) return units.pollFirst();
            return failed && running ? FAILED : null;
        }
    }

    void setBitrate(int bps) {
        Bundle b = new Bundle();
        b.putInt(MediaCodec.PARAMETER_KEY_VIDEO_BITRATE, Math.max(1, bps));
        parameters(b);
    }

    /** The engine's request. While the screen is off the keyframe made is not sent: the still stays. */
    void requestKeyFrame() {
        Bundle b = new Bundle();
        b.putInt(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME, 0);
        parameters(b);
    }

    /**
     * The screen went off: the viewer is shown this picture, and no video
     * goes until the screen comes on. What a dark screen encodes is black,
     * keyframes too. The still is a whole picture and video after it starts
     * at a keyframe, so nothing still waiting before it is needed: a viewer
     * away meanwhile comes back to the notice, not to old video first.
     */
    void queueStill(byte[] jpeg) {
        if (jpeg == null || jpeg.length == 0) return;
        synchronized (lock) {
            if (!running) return;
            dark = true;
            units.clear();
            units.addLast(unit(STILL, false, null, ByteBuffer.wrap(jpeg)));
            lock.notifyAll();
        }
    }

    /** The screen came on: video goes on from a keyframe, asked for now. */
    void screenOn() {
        synchronized (lock) {
            if (!running || !dark) return;
            dark = false;
            awaitKey = true;
            askedAt = System.nanoTime();
        }
        requestKeyFrame();
    }

    boolean dark() {
        synchronized (lock) {
            return dark;
        }
    }

    /** Whether stop() has been called: nothing more comes from this encoder. */
    boolean stopped() {
        synchronized (lock) {
            return released;
        }
    }

    /** Ends the output thread, then releases the codec and its surface. Safe from any thread, at any time, more than once. */
    void stop() {
        Thread drainer;
        synchronized (lock) {
            if (released) return;
            released = true;
            running = false;
            drainer = output;
            output = null;
            units.clear();
            lock.notifyAll();
        }
        if (drainer != null && drainer != Thread.currentThread()) {
            try {
                drainer.join(STOP_WAIT_MS);
            } catch (InterruptedException stopped) {
                Thread.currentThread().interrupt();
            }
        }
        try { codec.stop(); } catch (RuntimeException notStarted) { }
        try { codec.release(); } catch (RuntimeException gone) { }
        Surface input;
        synchronized (lock) {
            input = surface;
            surface = null;
        }
        if (input != null) input.release();
    }

    // Codec parameters go only to a running codec: never during or after stop().
    private void parameters(Bundle b) {
        synchronized (lock) {
            if (!running || failed) return;
            try {
                codec.setParameters(b);
            } catch (RuntimeException failing) {
                // The output thread hears of a failed codec too.
            }
        }
    }

    private void drain() {
        MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
        while (true) {
            synchronized (lock) {
                if (!running) return;
            }
            try {
                int index = codec.dequeueOutputBuffer(info, DRAIN_TIMEOUT_US);
                if (index == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) {
                    configFromFormat();
                } else if (index >= 0) {
                    take(index, info);
                }
            } catch (RuntimeException failure) {
                synchronized (lock) {
                    if (running) failed = true;
                    lock.notifyAll();
                }
                return;
            }
        }
    }

    // One output buffer: copied, given back to the codec, then queued.
    private void take(int index, MediaCodec.BufferInfo info) {
        byte[] made = null;
        boolean isConfig = false, key = false;
        try {
            ByteBuffer buffer = codec.getOutputBuffer(index);
            if (buffer != null && info.size > 0) {
                ByteBuffer data = buffer.duplicate();
                data.clear();
                data.limit(info.offset + info.size);
                data.position(info.offset);
                key = (info.flags & MediaCodec.BUFFER_FLAG_KEY_FRAME) != 0;
                // Parameter sets alone are kept for the keyframes; a buffer that also holds a keyframe goes as one.
                isConfig = (info.flags & MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0 && !key;
                made = new byte[data.remaining()];
                data.get(made);
            }
        } finally {
            codec.releaseOutputBuffer(index);
        }
        if (made == null) return;
        if (isConfig) {
            synchronized (lock) {
                config = made;
            }
            return;
        }
        boolean selfContained = (info.flags & MediaCodec.BUFFER_FLAG_CODEC_CONFIG) != 0;
        add(key, made, selfContained);
    }

    // Some encoders put the parameter sets only in the output format.
    private void configFromFormat() {
        MediaFormat format = codec.getOutputFormat();
        ByteBuffer sps = format == null ? null : format.getByteBuffer("csd-0");
        ByteBuffer pps = format == null ? null : format.getByteBuffer("csd-1");
        if (sps == null) return;
        ByteBuffer a = sps.duplicate(), b = pps == null ? ByteBuffer.allocate(0) : pps.duplicate();
        byte[] both = new byte[a.remaining() + b.remaining()];
        int first = a.remaining();
        a.get(both, 0, first);
        b.get(both, first, both.length - first);
        synchronized (lock) {
            if (config == null) config = both;
        }
    }

    private void add(boolean key, byte[] data, boolean selfContained) {
        boolean ask = false;
        synchronized (lock) {
            if (!running || dark) return;
            long now = System.nanoTime();
            if (!key && awaitKey) {
                if (now - askedAt >= ASK_AGAIN_NS) {
                    askedAt = now;
                    ask = true;
                }
            } else if (key) {
                // Decoding starts again here: no video still waiting before
                // it is needed, keyframes included, so a viewer away for a
                // while comes back to this picture, not to a slideshow of old
                // ones. Only the newest still stays, in front.
                awaitKey = false;
                keepNewestStill();
                units.addLast(unit(VIDEO, true, selfContained ? null : config, ByteBuffer.wrap(data)));
                lock.notifyAll();
            } else if (units.size() >= MOST_UNITS) {
                // Nobody has taken units for two seconds. Deltas are worth
                // nothing without what they follow from: they all go, and
                // video goes on from a keyframe, asked for now.
                dropDeltas();
                awaitKey = true;
                askedAt = now;
                ask = true;
            } else {
                units.addLast(unit(VIDEO, false, null, ByteBuffer.wrap(data)));
                lock.notifyAll();
            }
        }
        if (ask) requestKeyFrame();
    }

    // Before a keyframe: everything waiting goes but the newest still. With
    // lock held. So the queue holds at most one still, then at most one
    // keyframe, then the deltas that follow it.
    private void keepNewestStill() {
        byte[] still = null;
        for (byte[] u : units) if (u[0] == STILL) still = u;
        units.clear();
        if (still != null) units.addLast(still);
    }

    // A full queue: the deltas go; the still and the keyframe in front of them stay. With lock held.
    private void dropDeltas() {
        for (Iterator<byte[]> it = units.iterator(); it.hasNext(); ) {
            byte[] u = it.next();
            if (u[0] == VIDEO && (u[1] & KEY) == 0) it.remove();
        }
    }
}
