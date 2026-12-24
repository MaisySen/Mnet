package au.fintex.mnet;

import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaCodecList;
import android.media.MediaFormat;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.Process;
import android.view.Surface;

import java.nio.ByteBuffer;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;

/**
 * The H.264 decoder for one viewed screen, drawing straight into the
 * viewer's surface. The engine hands it Annex-B access units in order, from a
 * keyframe; a keyframe carries its parameter sets (SPS, PPS) in front.
 *
 * Threads: the engine's thread only copies units into a bounded queue. A
 * thread of this decoder's own runs the codec in its asynchronous mode: every
 * codec call and every codec event happens there, so a codec is never used
 * from two threads, and an event from a codec already given up is ignored.
 * Each session gets a decoder of its own; release() ends it.
 */
final class VideoDecoder {
    static final String MIME = MediaFormat.MIMETYPE_VIDEO_AVC;
    /** At most this many units wait to be decoded: two seconds of video at 60 a second. */
    static final int MOST_UNITS = 120;
    /** And at most this many bytes, whatever the count: sixteen of the largest units the engine carries. */
    static final int MOST_BYTES = 16 << 20;
    /**
     * An input buffer is never made larger than this. The engine carries no
     * unit over 1 MiB (internal/session/frame.go maxPayload), and an SPS is
     * the sender's word for the size, not a reason to set aside hundreds of
     * megabytes.
     */
    static final int MOST_INPUT = 2 << 20;
    /** A larger side than this is not a screen: such an SPS opens no decoder. */
    static final int LARGEST_SIDE = 4096;
    /** How long a surface going away waits for the codec to stop drawing into it. */
    static final long DETACH_WAIT_MS = 300;
    private static final int NAL_SLICE = 1, NAL_IDR = 5, NAL_SPS = 7, NAL_PPS = 8;
    /** Configure needs a size before the decoder has read one; only for an SPS this class cannot read. */
    private static final int[] SOME_SIZE = {1280, 720};

    /** Told on the decoder's thread when the decoded picture changes size. */
    interface Listener {
        void onSize(int w, int h);
    }

    /** MediaCodec.Callback's four events, for one codec. */
    interface Events {
        void onInputBufferAvailable(int index);
        void onOutputBufferAvailable(int index, MediaCodec.BufferInfo info);
        void onOutputFormatChanged(MediaFormat format);
        void onError(Exception e);
    }

    /** The MediaCodec calls this class makes, on one codec; tests give a fake. */
    interface Codec {
        void setCallback(Events events, Handler handler);
        void configure(MediaFormat format, Surface surface);
        /** Whether this decoder has FEATURE_LowLatency (Android 11). */
        boolean lowLatency();
        void start();
        ByteBuffer getInputBuffer(int index);
        void queueInputBuffer(int index, int size, long timeUs, int flags);
        void releaseOutputBuffer(int index, boolean render);
        MediaFormat getOutputFormat();
        void stop();
        void release();
    }

    /** Makes a new codec each time the decoder is (re)built. */
    interface Codecs {
        Codec create() throws Exception;
    }

    /**
     * The phone's own AVC decoder: the one MediaCodec picks for the type,
     * which on a phone is its hardware decoder, listed first.
     */
    static final Codecs HARDWARE = () -> new Hardware(MediaCodec.createDecoderByType(MIME));

    private static final class Hardware implements Codec {
        private final MediaCodec codec;

        Hardware(MediaCodec codec) { this.codec = codec; }

        @Override public void setCallback(Events events, Handler handler) {
            codec.setCallback(new MediaCodec.Callback() {
                @Override public void onInputBufferAvailable(MediaCodec c, int index) { events.onInputBufferAvailable(index); }
                @Override public void onOutputBufferAvailable(MediaCodec c, int index, MediaCodec.BufferInfo info) { events.onOutputBufferAvailable(index, info); }
                @Override public void onError(MediaCodec c, MediaCodec.CodecException e) { events.onError(e); }
                @Override public void onOutputFormatChanged(MediaCodec c, MediaFormat format) { events.onOutputFormatChanged(format); }
            }, handler);
        }
        @Override public void configure(MediaFormat format, Surface surface) { codec.configure(format, surface, null, 0); }
        @Override public boolean lowLatency() {
            if (Build.VERSION.SDK_INT < 30) return false;
            try {
                return codec.getCodecInfo().getCapabilitiesForType(MIME).isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_LowLatency);
            } catch (RuntimeException unknown) {
                return false;
            }
        }
        @Override public void start() { codec.start(); }
        @Override public ByteBuffer getInputBuffer(int index) { return codec.getInputBuffer(index); }
        @Override public void queueInputBuffer(int index, int size, long timeUs, int flags) { codec.queueInputBuffer(index, 0, size, timeUs, flags); }
        @Override public void releaseOutputBuffer(int index, boolean render) { codec.releaseOutputBuffer(index, render); }
        @Override public MediaFormat getOutputFormat() { return codec.getOutputFormat(); }
        @Override public void stop() { codec.stop(); }
        @Override public void release() { codec.release(); }
    }

    /**
     * "h264" when this phone has an AVC decoder of any kind, else "": what the
     * viewer tells a host it can decode. A software one counts too: telling
     * them apart needs Android 10, and a stream this phone cannot show after
     * all falls back to pictures (ViewerActivity.VIDEO_FAILURES).
     */
    static String codecs() {
        try {
            for (MediaCodecInfo info : new MediaCodecList(MediaCodecList.REGULAR_CODECS).getCodecInfos()) {
                if (info.isEncoder()) continue;
                for (String type : info.getSupportedTypes()) {
                    if (MIME.equalsIgnoreCase(type)) return "h264";
                }
            }
        } catch (RuntimeException unknown) {
        }
        return "";
    }

    /** The NAL units of an Annex-B stream, split on 3- and 4-byte start codes, without them. */
    static List<byte[]> nals(byte[] annexB) {
        List<byte[]> out = new ArrayList<>();
        if (annexB == null) return out;
        for (int s = nextStartCode(annexB, 0); s < annexB.length; ) {
            int from = s + 3, next = nextStartCode(annexB, from), to = end(annexB, from, next);
            if (to > from) out.add(Arrays.copyOfRange(annexB, from, to));
            s = next;
        }
        return out;
    }

    // Where the next 00 00 01 starts, or the length.
    private static int nextStartCode(byte[] a, int from) {
        for (int i = from; i + 2 < a.length; i++) {
            if (a[i] == 0 && a[i + 1] == 0 && a[i + 2] == 1) return i;
        }
        return a.length;
    }

    // A unit never ends in a zero byte: zeros before a start code are its fourth byte or padding.
    private static int end(byte[] a, int from, int to) {
        while (to > from && a[to - 1] == 0) to--;
        return to;
    }

    /**
     * {sps, pps}, the first of each in the unit, or null without both. They
     * come before the picture's slices, so the slices are not read or copied.
     */
    static byte[][] parameterSets(byte[] annexB) {
        if (annexB == null) return null;
        byte[] sps = null, pps = null;
        for (int s = nextStartCode(annexB, 0); s < annexB.length && (sps == null || pps == null); ) {
            int from = s + 3, next = nextStartCode(annexB, from), to = end(annexB, from, next);
            if (to > from) {
                int type = annexB[from] & 0x1F;
                if (type == NAL_SLICE || type == NAL_IDR) break;
                if (type == NAL_SPS && sps == null) sps = Arrays.copyOfRange(annexB, from, to);
                else if (type == NAL_PPS && pps == null) pps = Arrays.copyOfRange(annexB, from, to);
            }
            s = next;
        }
        return sps != null && pps != null ? new byte[][]{sps, pps} : null;
    }

    /**
     * The picture size an SPS describes, after its cropping, or null when it
     * cannot be read (H.264 7.3.2.1.1). Only a hint for configure: the size
     * shown comes from the decoder's output format.
     */
    static int[] spsSize(byte[] sps) {
        try {
            Bits b = new Bits(sps);
            b.skip(8); // NAL header
            int profile = b.u(8);
            b.skip(16); // constraint flags, level
            b.ue(); // seq_parameter_set_id
            int chroma = 1;
            if (profile == 100 || profile == 110 || profile == 122 || profile == 244 || profile == 44 || profile == 83
                    || profile == 86 || profile == 118 || profile == 128 || profile == 138 || profile == 139 || profile == 134 || profile == 135) {
                chroma = b.ue();
                if (chroma == 3) b.skip(1); // separate_colour_plane_flag
                b.ue(); // bit_depth_luma_minus8
                b.ue(); // bit_depth_chroma_minus8
                b.skip(1); // qpprime_y_zero_transform_bypass_flag
                if (b.u(1) == 1) {
                    for (int i = 0; i < (chroma != 3 ? 8 : 12); i++) {
                        if (b.u(1) == 1) skipScalingList(b, i < 6 ? 16 : 64);
                    }
                }
            }
            b.ue(); // log2_max_frame_num_minus4
            int poc = b.ue();
            if (poc == 0) {
                b.ue(); // log2_max_pic_order_cnt_lsb_minus4
            } else if (poc == 1) {
                b.skip(1);
                b.se();
                b.se();
                for (int n = b.ue(), i = 0; i < n; i++) b.se();
            }
            b.ue(); // max_num_ref_frames
            b.skip(1); // gaps_in_frame_num_value_allowed_flag
            int widthMbs = b.ue() + 1, heightUnits = b.ue() + 1;
            int frames = b.u(1); // frame_mbs_only_flag
            if (frames == 0) b.skip(1); // mb_adaptive_frame_field_flag
            b.skip(1); // direct_8x8_inference_flag
            int w = widthMbs * 16, h = (2 - frames) * heightUnits * 16;
            if (b.u(1) == 1) {
                int left = b.ue(), right = b.ue(), top = b.ue(), bottom = b.ue();
                // Crop units: 4:2:0 counts in 2x2, 4:2:2 in 2x1, 4:4:4 and monochrome in single samples; fields double the rows.
                int unitX = chroma == 1 || chroma == 2 ? 2 : 1, unitY = (chroma == 1 ? 2 : 1) * (2 - frames);
                w -= (left + right) * unitX;
                h -= (top + bottom) * unitY;
            }
            return w > 0 && h > 0 && w <= 16384 && h <= 16384 ? new int[]{w, h} : null;
        } catch (RuntimeException unreadable) {
            return null;
        }
    }

    private static void skipScalingList(Bits b, int size) {
        int last = 8, next = 8;
        for (int j = 0; j < size; j++) {
            if (next != 0) next = (last + b.se() + 256) % 256;
            if (next != 0) last = next;
        }
    }

    /** Reads the bits of a NAL unit, without its emulation prevention bytes. */
    private static final class Bits {
        private final byte[] data;
        private final int length;
        private int bit;

        Bits(byte[] nal) {
            byte[] out = new byte[nal.length];
            int n = 0, zeros = 0;
            for (byte v : nal) {
                if (zeros >= 2 && v == 3) {
                    zeros = 0;
                    continue;
                }
                zeros = v == 0 ? zeros + 1 : 0;
                out[n++] = v;
            }
            data = out;
            length = n * 8;
        }

        int u(int n) {
            if (bit + n > length) throw new IndexOutOfBoundsException("past the end");
            int v = 0;
            for (int i = 0; i < n; i++, bit++) v = v << 1 | ((data[bit >> 3] >> (7 - (bit & 7))) & 1);
            return v;
        }

        void skip(int n) { u(n); }

        int ue() {
            int zeros = 0;
            while (u(1) == 0) {
                if (++zeros > 30) throw new IllegalArgumentException("not a code");
            }
            return (1 << zeros) - 1 + u(zeros);
        }

        int se() {
            int k = ue();
            return (k & 1) == 1 ? (k + 1) / 2 : -(k / 2);
        }
    }

    /**
     * What the decoder is set up with: the parameter sets, each with a 4-byte
     * start code, as csd-0 and csd-1. KEY_PRIORITY needs Android 6 and
     * KEY_LOW_LATENCY Android 11, asked of a decoder only if it has it.
     */
    static MediaFormat format(int w, int h, byte[] sps, byte[] pps, int maxInput, int sdk, boolean lowLatency) {
        MediaFormat f = MediaFormat.createVideoFormat(MIME, w, h);
        f.setByteBuffer("csd-0", ByteBuffer.wrap(withStartCode(sps)));
        f.setByteBuffer("csd-1", ByteBuffer.wrap(withStartCode(pps)));
        f.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, maxInput);
        if (sdk >= 23) f.setInteger(MediaFormat.KEY_PRIORITY, 0); // realtime
        if (sdk >= 30 && lowLatency) f.setInteger(MediaFormat.KEY_LOW_LATENCY, 1);
        return f;
    }

    private static byte[] withStartCode(byte[] nal) {
        byte[] out = new byte[4 + nal.length];
        out[3] = 1;
        System.arraycopy(nal, 0, out, 4, nal.length);
        return out;
    }

    /** The size of the decoded picture: its crop rectangle if it has one, else its width and height. */
    static int[] shownSize(MediaFormat f) {
        if (f == null) return null;
        int w, h;
        try {
            if (f.containsKey("crop-left") && f.containsKey("crop-right") && f.containsKey("crop-top") && f.containsKey("crop-bottom")) {
                w = f.getInteger("crop-right") - f.getInteger("crop-left") + 1;
                h = f.getInteger("crop-bottom") - f.getInteger("crop-top") + 1;
            } else if (f.containsKey(MediaFormat.KEY_WIDTH) && f.containsKey(MediaFormat.KEY_HEIGHT)) {
                w = f.getInteger(MediaFormat.KEY_WIDTH);
                h = f.getInteger(MediaFormat.KEY_HEIGHT);
            } else {
                return null;
            }
        } catch (RuntimeException unreadable) {
            return null;
        }
        return w > 0 && h > 0 ? new int[]{w, h} : null;
    }

    private static final class Unit {
        final byte[] data;
        final boolean key;
        Unit(byte[] data, boolean key) {
            this.data = data;
            this.key = key;
        }
    }

    private final Codecs codecs;
    private final Listener listener;
    // Told, on whichever thread noticed, that decoding waits for a keyframe the host may not send for a while.
    private volatile Runnable keyListener;
    // Told, on the decoder's thread, that the stream could not be decoded.
    private volatile Runnable failureListener;
    private final HandlerThread thread;
    private final Handler handler;

    // The queue, the surface and these flags, shared with the engine's and the main thread.
    private final Object lock = new Object();
    private final ArrayDeque<Unit> units = new ArrayDeque<>();
    private Surface surface;
    // Deltas are dropped until a keyframe: what they follow from is gone, or never came.
    private boolean awaitKey = true;
    private boolean released, feedPosted, keyNeeded;
    private long queuedBytes;

    // The decoder's thread only.
    private Codec codec;
    private Surface codecSurface;
    private byte[] codecSps;
    private final ArrayDeque<Integer> inputs = new ArrayDeque<>();
    private int[] shown;
    private long lastUs;
    private int neededInput;

    VideoDecoder(Codecs codecs, Listener listener) {
        this.codecs = codecs;
        this.listener = listener;
        thread = new HandlerThread("video-decoder", Process.THREAD_PRIORITY_DISPLAY);
        thread.start();
        handler = new Handler(thread.getLooper());
    }

    /**
     * What to do when this decoder has lost the picture and waits for a
     * keyframe: after a codec error, a codec that would not configure, a queue
     * that overflowed, or a surface that went. It is called once per loss, on
     * the thread that noticed and with no lock held, and must not block.
     */
    void setKeyListener(Runnable listener) {
        keyListener = listener;
    }

    /**
     * What to do each time the stream could not be decoded: a keyframe that
     * opened no decoder (its parameter sets unreadable, its size beyond the
     * limits, configure or start refused), or a decoder that failed while
     * decoding. Not a full queue, a surface going or a unit that needs a
     * larger input buffer: those are not the stream's. Called on the
     * decoder's thread with no lock held; it must not block.
     */
    void setFailureListener(Runnable listener) {
        failureListener = listener;
    }

    /**
     * The surface to draw into, or null when it goes. Going waits, a bounded
     * time, for the codec to stop: SurfaceHolder.Callback.surfaceDestroyed
     * must not return while anything still draws into it. Decoding then
     * starts again at a keyframe on the next surface.
     */
    void attach(Surface s) {
        if (s != null && !s.isValid()) s = null;
        synchronized (lock) {
            if (released || s == surface) return;
            surface = s;
            if (s != null) {
                postFeed();
                return;
            }
            awaitKeyframe();
        }
        askForKey();
        CountDownLatch stopped = new CountDownLatch(1);
        if (!handler.post(() -> {
            close();
            stopped.countDown();
        })) return;
        try {
            stopped.await(DETACH_WAIT_MS, TimeUnit.MILLISECONDS);
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
        }
    }

    /**
     * One access unit, copied. A keyframe makes whatever waits before it
     * unnecessary; a delta with nothing to follow from is dropped, and so is
     * the whole queue when it is full (decoding is two seconds behind), until
     * the next keyframe.
     */
    void queue(byte[] unit, boolean key) {
        if (unit == null || unit.length == 0) return;
        boolean overflowed = false;
        synchronized (lock) {
            if (released) return;
            if (key) {
                clearUnits();
                awaitKey = false;
            } else if (awaitKey) {
                return;
            } else if (units.size() >= MOST_UNITS || queuedBytes + unit.length > MOST_BYTES) {
                clearUnits();
                awaitKey = true;
                keyNeeded = true;
                overflowed = true;
            }
            if (!overflowed) {
                units.addLast(new Unit(unit.clone(), key));
                queuedBytes += unit.length;
                postFeed();
            }
        }
        if (overflowed) askForKey();
    }

    /** Ends this decoder: the codec is released on its own thread, which then ends. Safe from any thread, more than once. */
    void release() {
        synchronized (lock) {
            if (released) return;
            released = true;
            clearUnits();
            surface = null;
        }
        if (!handler.post(() -> {
            close();
            thread.quit();
        })) thread.quit();
    }

    /** Whether decoding waits for a keyframe that has not come. */
    boolean waitingForKey() {
        synchronized (lock) {
            return !released && awaitKey;
        }
    }

    /** How many units wait to be decoded; for tests. */
    int waiting() {
        synchronized (lock) {
            return units.size();
        }
    }

    /** How many bytes wait to be decoded; for tests. */
    long waitingBytes() {
        synchronized (lock) {
            return queuedBytes;
        }
    }

    private void clearUnits() { // under lock
        units.clear();
        queuedBytes = 0;
    }

    private void postFeed() { // under lock
        if (feedPosted) return;
        feedPosted = true;
        handler.post(this::feed);
    }

    // Decoding goes on at a keyframe: keep one waiting at the front and what follows it, else drop deltas until one comes.
    private void awaitKeyframe() { // under lock
        Unit first = units.peekFirst();
        if (first != null && first.key) return;
        clearUnits();
        if (!awaitKey) keyNeeded = true;
        awaitKey = true;
    }

    // Outside the lock: tells the listener of a keyframe now needed, once.
    private void askForKey() {
        synchronized (lock) {
            if (!keyNeeded) return;
            keyNeeded = false;
        }
        Runnable r = keyListener;
        if (r == null) return;
        try {
            r.run();
        } catch (RuntimeException ignored) {
        }
    }

    // Takes u off the front, unless a newer keyframe has replaced everything meanwhile.
    private void taken(Unit u) { // under lock
        if (units.peekFirst() != u) return;
        units.pollFirst();
        queuedBytes -= u.data.length;
    }

    // The decoder's thread: hands the codec what waits, while it has free input buffers.
    private void feed() {
        while (true) {
            Unit u;
            Surface s;
            synchronized (lock) {
                feedPosted = false;
                if (released || surface == null) return;
                s = surface;
                u = units.peekFirst();
                if (u == null) return;
            }
            byte[][] sets = u.key ? parameterSets(u.data) : null;
            if (codec != null && (s != codecSurface || (sets != null && !Arrays.equals(sets[0], codecSps)))) {
                // A new surface, or new parameter sets (the picture turned): a new decoder from this keyframe.
                close();
            }
            if (codec == null && !(u.key && open(sets, s))) {
                // Nothing to decode it with: a delta has nothing to follow from, a keyframe that
                // opens no decoder neither. Both go, and so does what follows, until a keyframe.
                synchronized (lock) {
                    taken(u);
                    awaitKeyframe();
                }
                askForKey();
                if (u.key) failed();
                continue;
            }
            if (inputs.isEmpty()) return; // the codec's next free input buffer brings this back
            synchronized (lock) {
                taken(u);
            }
            int before = neededInput;
            if (!write(inputs.pollFirst(), u)) {
                // A unit too large for the buffer only needs the next decoder to be made larger.
                broken(neededInput == before);
            }
        }
    }

    private boolean open(byte[][] sets, Surface s) {
        if (sets == null) return false;
        int[] size = spsSize(sets[0]);
        if (size == null) size = SOME_SIZE;
        // No screen is this large: nothing is configured, and the next keyframe is waited for.
        if (size[0] > LARGEST_SIDE || size[1] > LARGEST_SIDE) return false;
        int maxInput = inputSize(size[0], size[1], neededInput);
        Codec c = null;
        try {
            c = codecs.create();
            Codec mine = c;
            c.setCallback(new Events() {
                @Override public void onInputBufferAvailable(int index) {
                    if (codec != mine) return;
                    inputs.addLast(index);
                    feed();
                }
                @Override public void onOutputBufferAvailable(int index, MediaCodec.BufferInfo info) {
                    if (codec != mine) return;
                    try {
                        if (shown == null) sized(mine.getOutputFormat());
                        mine.releaseOutputBuffer(index, true);
                    } catch (RuntimeException failure) {
                        broken(true);
                    }
                }
                @Override public void onOutputFormatChanged(MediaFormat format) {
                    if (codec == mine) sized(format);
                }
                @Override public void onError(Exception e) {
                    if (codec == mine) broken(true);
                }
            }, handler);
            c.configure(format(size[0], size[1], sets[0], sets[1], maxInput, Build.VERSION.SDK_INT, c.lowLatency()), s);
            c.start();
        } catch (Exception unusable) {
            if (c != null) {
                try { c.release(); } catch (RuntimeException gone) { }
            }
            return false;
        }
        codec = c;
        codecSurface = s;
        codecSps = sets[0];
        inputs.clear();
        shown = null;
        return true;
    }

    /**
     * Room for one unit: a coded picture is never larger than the raw one
     * (w*h*3/2), with room for one that once did not fit, between 64 KiB and
     * MOST_INPUT.
     */
    static int inputSize(int w, int h, int needed) {
        long raw = (long) w * h * 3 / 2;
        return (int) Math.min(MOST_INPUT, Math.max(1 << 16, Math.max(raw, needed)));
    }

    private boolean write(int index, Unit u) {
        try {
            ByteBuffer in = codec.getInputBuffer(index);
            if (in == null) return false;
            in.clear();
            if (in.remaining() < u.data.length) {
                // The next decoder is made with room for it, and for a keyframe somewhat larger.
                neededInput = (int) Math.min(MOST_INPUT, u.data.length * 2L);
                return false;
            }
            in.put(u.data);
            // Each input a later time than the one before; the picture is shown as it comes, whatever the time.
            long us = Math.max(lastUs + 1, System.nanoTime() / 1000);
            lastUs = us;
            codec.queueInputBuffer(index, u.data.length, us, u.key ? MediaCodec.BUFFER_FLAG_KEY_FRAME : 0);
            return true;
        } catch (RuntimeException failed) {
            return false;
        }
    }

    private void sized(MediaFormat format) {
        int[] s = shownSize(format);
        if (s == null || (shown != null && shown[0] == s[0] && shown[1] == s[1])) return;
        shown = s;
        try {
            listener.onSize(s[0], s[1]);
        } catch (RuntimeException ignored) {
        }
    }

    // The codec failed: it goes, and decoding starts again at the next keyframe.
    // failure: the stream's fault, not a buffer to be made larger.
    private void broken(boolean failure) {
        close();
        synchronized (lock) {
            keyNeeded = true;
            awaitKeyframe();
        }
        askForKey();
        if (failure) failed();
    }

    // The decoder's thread, no lock held: the stream could not be decoded.
    private void failed() {
        Runnable r = failureListener;
        if (r == null) return;
        try {
            r.run();
        } catch (RuntimeException ignored) {
        }
    }

    private void close() {
        Codec c = codec;
        codec = null;
        codecSurface = null;
        codecSps = null;
        inputs.clear();
        shown = null;
        if (c == null) return;
        try { c.stop(); } catch (RuntimeException notRunning) { }
        try { c.release(); } catch (RuntimeException gone) { }
    }
}
