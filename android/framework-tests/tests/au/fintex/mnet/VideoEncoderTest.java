package au.fintex.mnet;

import android.content.Context;
import android.content.Intent;
import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.os.Bundle;
import android.os.PowerManager;
import android.view.Surface;
import java.nio.ByteBuffer;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;
import org.junit.After;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.android.controller.ServiceController;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.ShadowPowerManager;
import static org.junit.Assert.*;
import static org.robolectric.Shadows.shadowOf;

// The sharing phone's hardware H.264 encoder, through a fake codec: no real
// MediaCodec, surface or virtual display runs here.
@RunWith(RobolectricTestRunner.class) @Config(manifest = Config.NONE, sdk = {24, 33})
public class VideoEncoderTest {
    private static final byte[] CONFIG = {0, 0, 0, 1, 0x67, 0x42, 0, 0, 0, 1, 0x68};
    private static final byte[] IDR = {0, 0, 0, 1, 0x65, 1, 2};
    private static final byte[] DELTA = {0, 0, 0, 1, 0x41, 3};

    @Test public void fitKeepsAspectInSixteens() {
        assertArrayEquals(new int[]{720, 1600}, VideoEncoder.fit(720, 1600, 1920, 1920));
        int[] tall = VideoEncoder.fit(1080, 2400, 1920, 1088);
        assertEquals(0, tall[0] % 16);
        assertEquals(0, tall[1] % 16);
        assertTrue(Arrays.toString(tall), tall[0] <= 1920 && tall[1] <= 1088);
        double aspect = (double) tall[0] / tall[1], screen = 1080.0 / 2400;
        assertTrue(Arrays.toString(tall), Math.abs(aspect / screen - 1) <= 0.02);
        assertArrayEquals(new int[]{1072, 2336}, VideoEncoder.fit(1080, 2340, 4096, 4096));
        // Never below one macroblock.
        assertArrayEquals(new int[]{16, 16}, VideoEncoder.fit(10, 10, 4096, 4096));
    }

    @Test public void sizeStepsDownToWhatTheEncoderSupports() {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        // A screen that fits is shared at its own size, in sixteens.
        assertArrayEquals(new int[]{720, 1600}, encoder.size(720, 1600));
        // A larger one at most at the picture size (CaptureEncoder.size), then smaller until the encoder takes it.
        codec.largest = 1088;
        int[] size = encoder.size(1080, 2400);
        assertNotNull(size);
        assertTrue(Arrays.toString(size), size[0] <= 1088 && size[1] <= 1088 && size[0] % 16 == 0 && size[1] % 16 == 0);
        assertTrue(Arrays.toString(size), size[1] >= 1000);
        // An encoder that takes nothing: no video, the screen goes as pictures.
        codec.largest = 0;
        assertNull(encoder.size(1080, 2400));
    }

    @Test public void formatHasLowLatencyKeys() {
        MediaFormat format = VideoEncoder.format(720, 1600, 2_000_000, 33);
        assertEquals(MediaFormat.MIMETYPE_VIDEO_AVC, format.getString(MediaFormat.KEY_MIME));
        assertEquals(720, format.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(1600, format.getInteger(MediaFormat.KEY_HEIGHT));
        assertEquals(MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface, format.getInteger(MediaFormat.KEY_COLOR_FORMAT));
        assertEquals(2_000_000, format.getInteger(MediaFormat.KEY_BIT_RATE));
        assertEquals(60, format.getInteger(MediaFormat.KEY_FRAME_RATE));
        assertEquals(10, format.getInteger(MediaFormat.KEY_I_FRAME_INTERVAL));
        assertEquals(100_000L, format.getLong(MediaFormat.KEY_REPEAT_PREVIOUS_FRAME_AFTER));
        assertEquals(0, format.getInteger(MediaFormat.KEY_PRIORITY));
        assertEquals(1, format.getInteger(MediaFormat.KEY_LATENCY));
        assertEquals(MediaCodecInfo.EncoderCapabilities.BITRATE_MODE_VBR, format.getInteger(MediaFormat.KEY_BITRATE_MODE));
        MediaFormat older = VideoEncoder.format(720, 1600, 2_000_000, 24);
        assertEquals(0, older.getInteger(MediaFormat.KEY_PRIORITY));
        assertFalse("KEY_LATENCY is Android 11 and later", older.containsKey(MediaFormat.KEY_LATENCY));
    }

    @Test public void unitFramesKeyWithConfig() {
        byte[] config = {0, 0, 0, 1, 0x67}, idr = {0, 0, 0, 1, 0x65};
        ByteBuffer data = ByteBuffer.wrap(idr);
        assertArrayEquals(new byte[]{1, 1, 0, 0, 0, 1, 0x67, 0, 0, 0, 1, 0x65}, VideoEncoder.unit(1, true, config, data));
        assertEquals("the caller's buffer moved", 0, data.position());
        assertArrayEquals(new byte[]{1, 0, 0, 0, 0, 1, 0x65}, VideoEncoder.unit(1, false, config, ByteBuffer.wrap(idr)));
        assertArrayEquals("a keyframe before any config", new byte[]{1, 1, 0, 0, 0, 1, 0x65}, VideoEncoder.unit(1, true, null, ByteBuffer.wrap(idr)));
        byte[] jpeg = {(byte) 0xFF, (byte) 0xD8, 7, (byte) 0xFF, (byte) 0xD9};
        assertArrayEquals(new byte[]{2, 0, (byte) 0xFF, (byte) 0xD8, 7, (byte) 0xFF, (byte) 0xD9}, VideoEncoder.unit(2, false, null, ByteBuffer.wrap(jpeg)));
    }

    // The encoder is configured for a surface and the first unit is a keyframe with its parameter sets in front;
    // the config buffer itself is never a unit of its own.
    @Test public void encodedUnitsComeInOrderWithParameterSetsOnKeyframes() throws Exception {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            assertNotNull(codec.configured);
            assertEquals(720, codec.configured.getInteger(MediaFormat.KEY_WIDTH));
            assertTrue(codec.started);
            assertNull("nothing came yet", encoder.next(30));
            codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            codec.emit(0, DELTA);
            assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), encoder.next(1000));
            assertArrayEquals(VideoEncoder.unit(1, false, null, ByteBuffer.wrap(DELTA)), encoder.next(1000));
            assertNull(encoder.next(30));
            assertTrue("output buffers were not given back", codec.drained());
            encoder.setBitrate(850_000);
            assertEquals(850_000, codec.last(MediaCodec.PARAMETER_KEY_VIDEO_BITRATE));
        } finally {
            encoder.stop();
        }
    }

    // A wait for a unit is bounded: the engine waits for nextVideo before it stops the encoder.
    @Test public void nextReturnsWithinItsWait() {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            long started = System.nanoTime();
            assertNull(encoder.next(100));
            long tookMs = (System.nanoTime() - started) / 1_000_000;
            assertTrue("took " + tookMs + " ms", tookMs >= 90 && tookMs < 1000);
        } finally {
            encoder.stop();
        }
        long started = System.nanoTime();
        assertNull("a stopped encoder gives nothing", encoder.next(5000));
        assertTrue("a stopped encoder kept the engine waiting", (System.nanoTime() - started) / 1_000_000 < 1000);
    }

    @Test public void screenOffSendsStillThenKeyframe() throws Exception {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            assertEquals(1, encoder.next(1000)[0]);
            byte[] jpeg = {(byte) 0xFF, (byte) 0xD8, 9, (byte) 0xFF, (byte) 0xD9};
            encoder.queueStill(jpeg);
            byte[] still = encoder.next(1000);
            assertNotNull(still);
            assertEquals("the notice is a still", 2, still[0]);
            assertArrayEquals(jpeg, Arrays.copyOfRange(still, 2, still.length));
            // What a dark screen encodes, keyframes too, would take the notice's place: it waits.
            codec.emit(0, DELTA);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            assertTrue(codec.awaitDrained());
            assertNull("black video replaced the notice", encoder.next(50));
            // The engine asking for a keyframe meanwhile reaches the codec and still shows nothing.
            encoder.requestKeyFrame();
            assertTrue("the engine's keyframe request did not reach the codec", codec.askedForKey());
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            assertTrue(codec.awaitDrained());
            assertNull(encoder.next(50));
            // The screen comes on: a keyframe is asked for, and video goes on from it.
            codec.params.clear();
            encoder.screenOn();
            assertTrue("the screen came on and no keyframe was asked for", codec.askedForKey());
            codec.emit(0, DELTA);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            byte[] key = encoder.next(1000);
            assertNotNull(key);
            assertArrayEquals("video went on before a keyframe", VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), key);
        } finally {
            encoder.stop();
        }
        assertTrue(codec.released);
    }

    // A viewer that stops taking units (paused) never builds a backlog: the oldest deltas go, and video goes on from a keyframe.
    @Test public void aFullQueueDropsDeltasAndAsksForAKeyframe() throws Exception {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            for (int i = 0; i < 130; i++) codec.emit(0, DELTA);
            assertTrue(codec.awaitDrained());
            assertTrue("a full queue asked for no keyframe", codec.askedForKey());
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            assertTrue(codec.awaitDrained());
            List<byte[]> queued = new ArrayList<>();
            for (byte[] unit; (unit = encoder.next(30)) != null; ) queued.add(unit);
            assertTrue("queue grew to " + queued.size(), queued.size() <= VideoEncoder.MOST_UNITS);
            assertEquals("the first keyframe went", 2, queued.size());
            for (byte[] unit : queued) assertEquals("a delta whose references were dropped stayed", 1, unit[1]);
        } finally {
            encoder.stop();
        }
    }

    // An encoder that fails ends the screen, as a failed capture does, instead of freezing it.
    @Test public void aFailedEncoderEndsTheScreen() {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            codec.fail = true;
            byte[] unit = encoder.next(1000);
            assertNotNull("a failed encoder looked idle", unit);
            assertTrue("the engine would take this unit", unit.length < 3);
        } finally {
            encoder.stop();
        }
        // And one that does not start leaves nothing running.
        FakeCodec refuses = new FakeCodec();
        refuses.refuseConfigure = true;
        VideoEncoder never = new VideoEncoder(refuses);
        assertFalse(never.start(720, 1600, 2_000_000));
        assertTrue(refuses.released);
        never.stop();
    }

    @Test public void stopIsSafeInAnyOrderAndMoreThanOnce() throws Exception {
        // Stopped before it started: the codec is released and never starts.
        FakeCodec unused = new FakeCodec();
        VideoEncoder early = new VideoEncoder(unused);
        early.stop();
        assertTrue(unused.released);
        assertFalse(early.start(720, 1600, 2_000_000));
        assertFalse(unused.calledAfterRelease);
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        Thread other = new Thread(encoder::stop);
        other.start();
        encoder.stop();
        other.join(2000);
        assertFalse(other.isAlive());
        assertTrue(codec.released);
        encoder.stop();
        encoder.requestKeyFrame();
        encoder.setBitrate(1);
        encoder.queueStill(new byte[]{1});
        encoder.screenOn();
        assertFalse("a released codec was called", codec.calledAfterRelease);
        assertNull(encoder.next(10));
    }

    // Android's mirroring keeps the screen's shape inside the video, centred: a tap maps through those bars.
    @Test public void tapsMapThroughTheLetterbox() {
        // The same shape: plain scaling.
        assertArrayEquals(new float[]{1080f / 720 * 360, 2400f / 1600 * 800}, VideoEncoder.onScreen(360, 800, 720, 1600, 1080, 2400), 0.01f);
        // 1080x2400 into 480x1088: bars above and below.
        float[] top = VideoEncoder.onScreen(0, 11, 480, 1088, 1080, 2400);
        assertNotNull(top);
        assertEquals(0, top[0], 0.01f);
        assertTrue(Arrays.toString(top), top[1] >= 0 && top[1] < 3);
        float[] bottom = VideoEncoder.onScreen(479, 1076, 480, 1088, 1080, 2400);
        assertNotNull(bottom);
        assertTrue(Arrays.toString(bottom), bottom[1] < 2400 && bottom[1] > 2390);
        assertNull("a tap on a bar reached the screen", VideoEncoder.onScreen(10, 2, 480, 1088, 1080, 2400));
        assertNull(VideoEncoder.onScreen(10, 1087, 480, 1088, 1080, 2400));
        // 1080x2340 into 1072x2336: thin bars above and below.
        float[] middle = VideoEncoder.onScreen(536, 1168, 1072, 2336, 1080, 2340);
        assertNotNull(middle);
        assertEquals(540, middle[0], 1f);
        assertEquals(1170, middle[1], 1f);
        // 1080x2340 into 1088x2336: bars left and right.
        float[] left = VideoEncoder.onScreen(5, 0, 1088, 2336, 1080, 2340);
        assertNotNull(left);
        assertEquals(0, left[0], 0.01f);
        assertNull(VideoEncoder.onScreen(2, 100, 1088, 2336, 1080, 2340));
        float[] centre = VideoEncoder.onScreen(544, 1168, 1088, 2336, 1080, 2340);
        assertEquals(540, centre[0], 1f);
        assertEquals(1170, centre[1], 1f);
    }

    // ---- The sharing service while video goes ----------------------------

    private ServiceController<HostSessionService> controller;

    @After public void end() {
        if (controller != null) controller.destroy();
        MnetAccessibilityService.current = null;
    }

    private HostSessionService hosting() throws Exception {
        ShadowPowerManager.clearWakeLocks();
        controller = Robolectric.buildService(HostSessionService.class).create();
        HostSessionService s = controller.get();
        set(s, "node", new ServiceTest.Engine());
        set(s, "running", true);
        set(s, "hostStarted", true);
        power().setIsInteractive(true);
        return s;
    }

    // Video as startVideo leaves it, without a projection: the encoder runs, the frame is the video's size.
    private static FakeCodec videoOn(HostSessionService s, int w, int h) throws Exception {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(w, h, 2_000_000));
        set(s, "jpegW", 360);
        set(s, "jpegH", 780);
        set(s, "video", encoder);
        set(s, "frameW", w);
        set(s, "frameH", h);
        return codec;
    }

    @Test public void videoNeedsARunningCaptureAndTheH264Codec() throws Exception {
        HostSessionService s = hosting();
        assertEquals("video without a screen capture", "", s.startVideo("h264", 2_000_000));
        assertEquals("", s.startVideo("vp8", 2_000_000));
        long started = System.nanoTime();
        assertNull(s.nextVideo(50));
        assertTrue("no video and no wait", (System.nanoTime() - started) / 1_000_000 >= 40);
        s.setVideoBitrate(1_000_000);
        s.requestKeyFrame();
        s.stopVideo();
        s.stopVideo();
    }

    @Test public void whileVideoGoesTheDarkNoticeIsAStillAndTheScreenComingOnAsksForAKeyframe() throws Exception {
        HostSessionService s = hosting();
        FakeCodec codec = videoOn(s, 720, 1600);
        assertEquals(720, s.screenWidth());
        assertEquals(1600, s.screenHeight());
        codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
        codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertEquals(1, s.nextVideo(1000)[1]);
        java.lang.reflect.Method publish = HostSessionService.class.getDeclaredMethod("publish", byte[].class);
        publish.setAccessible(true);
        power().setIsInteractive(false);
        publish.invoke(s, (Object) null);
        byte[] still = s.nextVideo(1000);
        assertNotNull("the viewer was not told the screen is off", still);
        assertEquals(2, still[0]);
        byte[] jpeg = Arrays.copyOfRange(still, 2, still.length);
        android.graphics.Bitmap shown = android.graphics.BitmapFactory.decodeByteArray(jpeg, 0, jpeg.length);
        assertNotNull("the notice is not a picture", shown);
        assertEquals("the notice is not the video's size", 720, shown.getWidth());
        assertNull("the notice went as a picture too", s.capture());
        publish.invoke(s, (Object) null);
        assertNull("the same notice was sent again", s.nextVideo(50));
        // The screen comes on: Android says so, the capture thread asks for a keyframe.
        set(s, "captureHandler", new android.os.Handler(android.os.Looper.getMainLooper()));
        power().setIsInteractive(true);
        codec.params.clear();
        receiver(s).onReceive(s, new Intent(Intent.ACTION_SCREEN_ON));
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertTrue("the screen came on and no keyframe was asked for", codec.askedForKey());
        codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        byte[] key = s.nextVideo(1000);
        assertNotNull(key);
        assertEquals(1, key[1]);
        // Android saying the screen went off sends the notice again.
        power().setIsInteractive(false);
        receiver(s).onReceive(s, new Intent(Intent.ACTION_SCREEN_OFF));
        shadowOf(android.os.Looper.getMainLooper()).idle();
        assertEquals(2, s.nextVideo(1000)[0]);
        // Bitrate and keyframe requests reach the encoder.
        s.setVideoBitrate(900_000);
        assertEquals(900_000, codec.last(MediaCodec.PARAMETER_KEY_VIDEO_BITRATE));
    }

    @Test public void stoppingVideoGoesBackToPicturesAndIsSafeTwice() throws Exception {
        HostSessionService s = hosting();
        FakeCodec codec = videoOn(s, 720, 1600);
        s.stopVideo();
        assertTrue("the encoder was not released", codec.released);
        assertEquals("pictures are not back at their own size", 360, s.screenWidth());
        assertEquals(780, s.screenHeight());
        s.stopVideo();
        s.requestKeyFrame();
        assertFalse(codec.calledAfterRelease);
        long started = System.nanoTime();
        assertNull(s.nextVideo(50));
        assertTrue((System.nanoTime() - started) / 1_000_000 < 1000);
        // Pictures go on as before.
        java.lang.reflect.Method publish = HostSessionService.class.getDeclaredMethod("publish", byte[].class);
        publish.setAccessible(true);
        byte[] frame = {1, 2, 3};
        publish.invoke(s, (Object) frame);
        assertSame(frame, s.capture());
    }

    @Test public void theSessionEndingAndSharingStoppingReleaseTheEncoder() throws Exception {
        HostSessionService s = hosting();
        FakeCodec first = videoOn(s, 720, 1600);
        s.onSessionEnd();
        assertTrue("the session ended and the encoder ran on", first.released);
        s.stopVideo();
        FakeCodec second = videoOn(s, 720, 1600);
        controller.destroy();
        controller = null;
        assertTrue("sharing stopped and the encoder ran on", second.released);
        s.stopVideo();
        assertFalse(first.calledAfterRelease || second.calledAfterRelease);
    }

    // While video goes, taps come in video pixels and reach the same place on the screen.
    @Test public void videoTapsReachTheScreenThroughTheLetterbox() throws Exception {
        HostSessionService s = hosting();
        MnetAccessibilityService sink = new MnetAccessibilityService();
        MnetAccessibilityService.current = sink;
        android.util.DisplayMetrics metrics = new android.util.DisplayMetrics();
        android.view.Display display = ((android.view.WindowManager) s.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();
        display.getRealMetrics(metrics);
        set(s, "captureDisplayW", metrics.widthPixels);
        set(s, "captureDisplayH", metrics.heightPixels);
        set(s, "captureRotation", display.getRotation());
        set(s, "autoAccept", true);
        assertTrue(s.acceptSession("viewer"));
        ServiceTest.requestControl(s);
        assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(), true));
        ServiceTest.settle();
        int w = Math.max(16, metrics.widthPixels / 2 / 16 * 16), h = Math.max(16, metrics.heightPixels / 2 / 16 * 16);
        videoOn(s, w, h);
        s.inject("{\"kind\":\"pointer\",\"action\":\"click\",\"x\":" + (w / 2) + ",\"y\":" + (h / 2) + "}");
        assertEquals(1, sink.injections);
        assertEquals("video taps are sent in screen pixels", 1f, sink.lastScale, 0f);
        org.json.JSONObject sent = new org.json.JSONObject(sink.lastJson);
        float[] expected = VideoEncoder.onScreen(w / 2, h / 2, w, h, metrics.widthPixels, metrics.heightPixels);
        assertEquals(expected[0], sent.getDouble("x"), 0.01);
        assertEquals(expected[1], sent.getDouble("y"), 0.01);
        assertEquals("click", sent.getString("action"));
        s.inject("{\"kind\":\"pointer\",\"action\":\"click\",\"x\":" + w + ",\"y\":0}");
        assertEquals("a tap outside the video", 1, sink.injections);
    }

    private static android.content.BroadcastReceiver receiver(HostSessionService s) throws Exception {
        java.lang.reflect.Field f = HostSessionService.class.getDeclaredField("screenChanged");
        f.setAccessible(true);
        return (android.content.BroadcastReceiver) f.get(s);
    }

    private static ShadowPowerManager power() {
        return shadowOf(RuntimeEnvironment.getApplication().getSystemService(PowerManager.class));
    }

    private static void set(Object o, String field, Object value) throws Exception {
        java.lang.reflect.Field f = o.getClass().getDeclaredField(field);
        f.setAccessible(true);
        f.set(o, value);
    }

    // The MediaCodec calls VideoEncoder makes, recorded. Output buffers are handed out from emit(), in order.
    static final class FakeCodec implements VideoEncoder.Codec {
        final LinkedBlockingQueue<Object[]> outputs = new LinkedBlockingQueue<>();
        final Map<Integer, ByteBuffer> lent = new ConcurrentHashMap<>();
        final List<Bundle> params = new java.util.concurrent.CopyOnWriteArrayList<>();
        volatile MediaFormat configured;
        volatile boolean started, released, calledAfterRelease, fail, refuseConfigure;
        volatile int largest = Integer.MAX_VALUE;
        private int index;

        void emit(int flags, byte[] data) { outputs.add(new Object[]{flags, data}); }

        boolean drained() { return outputs.isEmpty() && lent.isEmpty(); }

        boolean awaitDrained() throws InterruptedException {
            for (int i = 0; i < 200 && !drained(); i++) Thread.sleep(10);
            Thread.sleep(20);
            return drained();
        }

        boolean askedForKey() {
            for (Bundle b : params) if (b.containsKey(MediaCodec.PARAMETER_KEY_REQUEST_SYNC_FRAME)) return true;
            return false;
        }

        int last(String key) {
            for (int i = params.size() - 1; i >= 0; i--) if (params.get(i).containsKey(key)) return params.get(i).getInt(key);
            return -1;
        }

        private void use() { if (released) calledAfterRelease = true; }

        @Override public boolean supports(int w, int h) { return w <= largest && h <= largest; }
        @Override public void configure(MediaFormat format) {
            use();
            if (refuseConfigure) throw new IllegalArgumentException("unsupported");
            configured = format;
        }
        @Override public Surface createInputSurface() { use(); return null; }
        @Override public void start() { use(); started = true; }
        @Override public int dequeueOutputBuffer(MediaCodec.BufferInfo info, long timeoutUs) {
            use();
            if (fail) throw new IllegalStateException("codec error");
            Object[] next;
            try {
                next = outputs.poll(timeoutUs, TimeUnit.MICROSECONDS);
            } catch (InterruptedException stopped) {
                Thread.currentThread().interrupt();
                return MediaCodec.INFO_TRY_AGAIN_LATER;
            }
            if (next == null) return MediaCodec.INFO_TRY_AGAIN_LATER;
            byte[] data = (byte[]) next[1];
            int i = index++;
            // Like a codec's buffer: the data sits at an offset inside a larger one.
            ByteBuffer buffer = ByteBuffer.allocate(data.length + 8);
            buffer.position(3);
            buffer.put(data);
            buffer.clear();
            lent.put(i, buffer);
            info.set(3, data.length, 0, (Integer) next[0]);
            return i;
        }
        @Override public ByteBuffer getOutputBuffer(int i) { use(); return lent.get(i); }
        @Override public MediaFormat getOutputFormat() { use(); return new MediaFormat(); }
        @Override public void releaseOutputBuffer(int i) { use(); lent.remove(i); }
        @Override public void setParameters(Bundle b) { use(); params.add(b); }
        @Override public void stop() { use(); }
        @Override public void release() { released = true; }
    }
}
