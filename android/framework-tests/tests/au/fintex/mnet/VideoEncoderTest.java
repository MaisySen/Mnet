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

    // A size the encoder cannot run at 60 a second goes at 30, and the encoder is told so: an
    // encoder set for a rate it cannot keep falls behind and stutters. A size it runs at no rate is stepped down from.
    @Test public void aSizeTheEncoderCannotRunAt60GoesAt30() throws Exception {
        FakeCodec codec = new FakeCodec();
        codec.fastest = 1280;
        VideoEncoder encoder = new VideoEncoder(codec);
        assertEquals(60, encoder.frameRate(720, 1280));
        assertEquals(30, encoder.frameRate(1072, 2336));
        int[] size = encoder.size(1080, 2340);
        assertNotNull(size);
        assertTrue("the size went down for a rate it was not chosen for: " + Arrays.toString(size), size[1] > 1280);
        assertTrue(encoder.start(size[0], size[1], 2_000_000));
        try {
            assertEquals(30, codec.configured.getInteger(MediaFormat.KEY_FRAME_RATE));
        } finally {
            encoder.stop();
        }
        FakeCodec quick = new FakeCodec();
        VideoEncoder full = new VideoEncoder(quick);
        assertTrue(full.start(720, 1600, 2_000_000));
        try {
            assertEquals(60, quick.configured.getInteger(MediaFormat.KEY_FRAME_RATE));
        } finally {
            full.stop();
        }
        // An encoder that takes a large size at no rate at all: a smaller one.
        FakeCodec small = new FakeCodec();
        small.largest = 1088;
        int[] fitted = new VideoEncoder(small).size(1080, 2400);
        assertNotNull(fitted);
        assertTrue(Arrays.toString(fitted), fitted[0] <= 1088 && fitted[1] <= 1088);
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
        assertEquals("B-frames hold pictures back", 0, format.getInteger(MediaFormat.KEY_MAX_B_FRAMES));
        assertEquals(1, format.getInteger(MediaFormat.KEY_LATENCY));
        assertEquals(MediaCodecInfo.EncoderCapabilities.BITRATE_MODE_VBR, format.getInteger(MediaFormat.KEY_BITRATE_MODE));
        MediaFormat older = VideoEncoder.format(720, 1600, 2_000_000, 24);
        assertEquals(0, older.getInteger(MediaFormat.KEY_PRIORITY));
        assertFalse("KEY_LATENCY is Android 11 and later", older.containsKey(MediaFormat.KEY_LATENCY));
        assertFalse("KEY_MAX_B_FRAMES is Android 10 and later", older.containsKey(MediaFormat.KEY_MAX_B_FRAMES));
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
            byte[] newer = {0, 0, 0, 1, 0x65, 9, 9};
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, newer);
            assertTrue(codec.awaitDrained());
            List<byte[]> queued = drain(encoder);
            assertEquals("old video waited in front of the newest keyframe", 1, queued.size());
            assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(newer)), queued.get(0));
        } finally {
            encoder.stop();
        }
    }

    // Decoding starts again at a keyframe and a still is a whole picture: nothing waiting before either is needed.
    @Test public void aNewerKeyframeOrStillSupersedesWhatCameBefore() throws Exception {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            byte[] newer = {0, 0, 0, 1, 0x65, 9, 9};
            codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            codec.emit(0, DELTA);
            codec.emit(0, DELTA);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, newer);
            codec.emit(0, DELTA);
            assertTrue(codec.awaitDrained());
            List<byte[]> queued = drain(encoder);
            assertEquals(2, queued.size());
            assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(newer)), queued.get(0));
            assertArrayEquals(VideoEncoder.unit(1, false, null, ByteBuffer.wrap(DELTA)), queued.get(1));
            // The screen goes off twice while nobody reads: the newest notice alone.
            codec.emit(0, DELTA);
            assertTrue(codec.awaitDrained());
            byte[] one = {(byte) 0xFF, (byte) 0xD8, 1}, two = {(byte) 0xFF, (byte) 0xD8, 2}, three = {(byte) 0xFF, (byte) 0xD8, 3};
            encoder.queueStill(one);
            encoder.queueStill(two);
            queued = drain(encoder);
            assertEquals(1, queued.size());
            assertArrayEquals(VideoEncoder.unit(2, false, null, ByteBuffer.wrap(two)), queued.get(0));
            // A keyframe after the screen comes on keeps the notice still waiting, in front of it.
            encoder.queueStill(three);
            encoder.screenOn();
            codec.emit(0, DELTA);
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            assertTrue(codec.awaitDrained());
            queued = drain(encoder);
            assertEquals(2, queued.size());
            assertArrayEquals(VideoEncoder.unit(2, false, null, ByteBuffer.wrap(three)), queued.get(0));
            assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), queued.get(1));
        } finally {
            encoder.stop();
        }
    }

    // A viewer away for a long time: the queue fills again and again, and holds one keyframe and what follows it.
    @Test public void fillCyclesWhileNobodyReadsKeepOneKeyframe() throws Exception {
        FakeCodec codec = new FakeCodec();
        VideoEncoder encoder = new VideoEncoder(codec);
        assertTrue(encoder.start(720, 1600, 2_000_000));
        try {
            codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
            for (int cycle = 0; cycle < 6; cycle++) {
                codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, bigKey(cycle));
                for (int i = 0; i < 130; i++) codec.emit(0, DELTA);
                assertTrue(codec.awaitDrained());
            }
            codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, bigKey(6));
            for (int i = 0; i < 5; i++) codec.emit(0, DELTA);
            assertTrue(codec.awaitDrained());
            List<byte[]> queued = drain(encoder);
            int keys = 0;
            long bytes = 0;
            for (byte[] unit : queued) {
                if (unit[1] == 1) keys++;
                bytes += unit.length;
            }
            assertEquals("old keyframes piled up", 1, keys);
            assertArrayEquals("the newest keyframe is not the one kept", VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(bigKey(6))), queued.get(0));
            assertEquals(6, queued.size());
            assertTrue("the queue held " + bytes + " bytes", bytes < 2 * bigKey(0).length);
        } finally {
            encoder.stop();
        }
    }

    private static byte[] bigKey(int n) {
        byte[] key = new byte[10_000];
        System.arraycopy(IDR, 0, key, 0, IDR.length);
        key[IDR.length] = (byte) n;
        return key;
    }

    private static List<byte[]> drain(VideoEncoder encoder) {
        List<byte[]> queued = new ArrayList<>();
        for (byte[] unit; (unit = encoder.next(30)) != null; ) queued.add(unit);
        return queued;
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
        java.lang.reflect.Method publishing = HostSessionService.class.getDeclaredMethod("publish", byte[].class);
        publishing.setAccessible(true);
        publishing.invoke(s, (Object) new byte[]{7, 7, 7});
        FakeCodec codec = videoOn(s, 720, 1600);
        s.stopVideo();
        assertNull("the picture from before video was served after it", s.capture());
        assertTrue("the encoder was not released", codec.released);
        assertEquals("pictures are not back at their own size", 360, s.screenWidth());
        assertEquals(780, s.screenHeight());
        s.stopVideo();
        s.requestKeyFrame();
        assertFalse(codec.calledAfterRelease);
        // Pictures go on as before.
        java.lang.reflect.Method publish = HostSessionService.class.getDeclaredMethod("publish", byte[].class);
        publish.setAccessible(true);
        byte[] frame = {1, 2, 3};
        publish.invoke(s, (Object) frame);
        assertSame(frame, s.capture());
    }

    // The engine stops each connection's video itself, from the connection that started it. The end of
    // a session can be told after the next session's video started: it leaves that video running, and
    // its screen goes on. Sharing stopping releases the encoder.
    @Test public void aSessionEndLeavesTheVideoAndSharingStoppingReleasesIt() throws Exception {
        HostSessionService s = hosting();
        FakeCodec next = videoOn(s, 720, 1600);
        next.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
        next.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        s.onSessionEnd();
        assertFalse("the end of an earlier session stopped the video", next.released);
        byte[] unit = s.nextVideo(1000);
        assertNotNull("the video's screen was ended", unit);
        assertEquals("the video's screen was ended", 1, unit[1]);
        controller.destroy();
        controller = null;
        for (int i = 0; i < 200 && !next.released; i++) Thread.sleep(10);
        assertTrue("sharing stopped and the encoder ran on", next.released);
        assertNotSame("the main thread waited for the encoder", android.os.Looper.getMainLooper().getThread(), next.releasedOn);
        s.stopVideo();
        assertFalse(next.calledAfterRelease);
    }

    // The engine asks for units only between its start and its stop of video. Video this phone stopped
    // itself (sharing stopped) ends the screen instead of freezing it.
    @Test public void videoThisPhoneStoppedEndsTheScreen() throws Exception {
        HostSessionService s = hosting();
        long started = System.nanoTime();
        assertArrayEquals("no video and the engine waits on", VideoEncoder.FAILED, s.nextVideo(500));
        assertTrue("no video and it waited", (System.nanoTime() - started) / 1_000_000 < 400);
        videoOn(s, 720, 1600);
        assertNull(s.nextVideo(30));
        controller.destroy();
        controller = null;
        assertArrayEquals(VideoEncoder.FAILED, s.nextVideo(500));
    }

    // Settings, Advanced, "Send screen as video" off: a start gives pictures and makes no encoder, and
    // the video that ran before it stops, as any start stops it. On again, video starts again.
    @Test public void videoTurnedOffInSettingsStartsNoEncoder() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        assertTrue("on unless turned off", HostSessionService.sendsVideo(s));
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        FakeCodec running = made.get(0);
        s.getSharedPreferences("mnet", Context.MODE_PRIVATE).edit().putBoolean(HostSessionService.VIDEO_KEY, false).commit();
        assertEquals("video went on with it turned off", "", s.startVideo("h264", 2_000_000));
        assertEquals("an encoder was made with video turned off", 1, made.size());
        assertTrue("the video that ran before went on", running.released);
        assertSame("the display is not back on the picture reader", reader.getSurface(), mirror.surface);
        assertEquals(360, s.screenWidth());
        s.getSharedPreferences("mnet", Context.MODE_PRIVATE).edit().putBoolean(HostSessionService.VIDEO_KEY, true).commit();
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        assertEquals(2, made.size());
        s.stopVideo();
    }

    // Android's word that the screen came on can be missed: the next unit asked for notices it.
    @Test public void aScreenThatCameOnUnheardIsNoticedAtTheNextUnit() throws Exception {
        HostSessionService s = hosting();
        FakeCodec codec = videoOn(s, 720, 1600);
        codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
        codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertEquals(1, s.nextVideo(1000)[1]);
        java.lang.reflect.Method publish = HostSessionService.class.getDeclaredMethod("publish", byte[].class);
        publish.setAccessible(true);
        power().setIsInteractive(false);
        publish.invoke(s, (Object) null);
        assertEquals(2, s.nextVideo(1000)[0]);
        codec.params.clear();
        power().setIsInteractive(true);
        assertNull(s.nextVideo(50));
        assertTrue("a screen that came on unheard kept the notice up", codec.askedForKey());
        codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertEquals(1, s.nextVideo(1000)[1]);
    }

    // ---- The display switch, through the Mirror seam on a real capture thread ----

    private static final int DPI = 320;

    // Capture as startCapture leaves it for a 720x1600 screen shared as 360x780 pictures; every encoder made is kept.
    private static android.media.ImageReader captured(HostSessionService s, FakeMirror mirror, List<FakeCodec> made) throws Exception {
        return captured(s, mirror, made, codec -> { });
    }

    // The same, with each new codec prepared before it is used (to refuse, for one).
    private static android.media.ImageReader captured(HostSessionService s, FakeMirror mirror, List<FakeCodec> made,
            java.util.function.Consumer<FakeCodec> prepare) throws Exception {
        android.os.HandlerThread thread = new android.os.HandlerThread("capture");
        thread.start();
        set(s, "captureThread", thread);
        set(s, "captureHandler", new android.os.Handler(thread.getLooper()));
        android.media.ImageReader reader = android.media.ImageReader.newInstance(360, 780, android.graphics.PixelFormat.RGBA_8888, 3);
        set(s, "reader", reader);
        set(s, "mirror", mirror);
        set(s, "jpegW", 360);
        set(s, "jpegH", 780);
        set(s, "frameW", 360);
        set(s, "frameH", 780);
        // The phone's screen is the 720x1600 one capture was set up for.
        turn(s, 720, 1600, Surface.ROTATION_0);
        for (String field : new String[]{"captureDisplayW", "jpegDisplayW"}) set(s, field, 720);
        for (String field : new String[]{"captureDisplayH", "jpegDisplayH"}) set(s, field, 1600);
        for (String field : new String[]{"captureRotation", "jpegRotation"}) set(s, field, Surface.ROTATION_0);
        set(s, "captureDpi", DPI);
        set(s, "encoders", (java.util.function.Supplier<VideoEncoder>) () -> {
            FakeCodec codec = new FakeCodec();
            prepare.accept(codec);
            made.add(codec);
            codec.owner = new VideoEncoder(codec);
            return codec.owner;
        });
        return reader;
    }

    // A phone that runs one hardware encoder at a time: a codec refuses to start while another is in use.
    private static java.util.function.Consumer<FakeCodec> oneAtATime(List<FakeCodec> made) {
        return codec -> codec.busy = () -> made.stream().anyMatch(other -> other != codec && other.started && !other.released);
    }

    // Waits for what is queued on the capture thread.
    private static void settleCapture(HostSessionService s) throws Exception {
        java.lang.reflect.Field f = HostSessionService.class.getDeclaredField("captureHandler");
        f.setAccessible(true);
        java.util.concurrent.CountDownLatch done = new java.util.concurrent.CountDownLatch(1);
        assertTrue(((android.os.Handler) f.get(s)).post(done::countDown));
        assertTrue("the capture thread is stuck", done.await(5, TimeUnit.SECONDS));
    }

    @Test public void startAndStopSwitchTheDisplayBetweenTheReaderAndTheEncoder() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        java.lang.reflect.Method publish = HostSessionService.class.getDeclaredMethod("publish", byte[].class);
        publish.setAccessible(true);
        publish.invoke(s, (Object) new byte[]{1, 2, 3});
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        FakeCodec first = made.get(0);
        assertNotNull(first.surface);
        assertEquals("the display is not drawing into the encoder", Arrays.asList("none", "resize 720x1600@" + DPI, first.surface), mirror.calls);
        assertEquals(720, s.screenWidth());
        assertEquals(1600, s.screenHeight());
        mirror.calls.clear();
        s.stopVideo();
        assertEquals("the display is not back on the picture reader", Arrays.asList("none", "resize 360x780@" + DPI, reader.getSurface()), mirror.calls);
        assertTrue("the encoder ran on", first.released);
        assertEquals(360, s.screenWidth());
        assertEquals(780, s.screenHeight());
        settleCapture(s);
        assertNull("a picture from before video was served after it", s.capture());
        // Again, with a fresh encoder, and this time the screen is off when video stops.
        mirror.calls.clear();
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        assertEquals("no fresh encoder for the new start", 2, made.size());
        assertSame(made.get(1).surface, mirror.surface);
        settleCapture(s); // the start's own look at the screen, while it is on
        assertNull(s.capture());
        power().setIsInteractive(false);
        s.stopVideo();
        assertSame(reader.getSurface(), mirror.surface);
        assertTrue(made.get(1).released);
        settleCapture(s);
        byte[] notice = s.capture();
        assertNotNull("a viewer of pictures after video was not told the screen is off", notice);
        android.graphics.Bitmap shown = android.graphics.BitmapFactory.decodeByteArray(notice, 0, notice.length);
        assertNotNull(shown);
        assertEquals("the notice is not the picture's size", 360, shown.getWidth());
    }

    @Test public void aDisplayThatRefusesTheSwitchKeepsThePictureReader() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        mirror.refuse = "720x1600";
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        assertEquals("", s.startVideo("h264", 2_000_000));
        assertTrue("the encoder ran on", made.get(0).released);
        assertSame("the picture reader was not put back", reader.getSurface(), mirror.surface);
        assertFalse("the display drew into the encoder", mirror.calls.contains(made.get(0).surface));
        assertEquals(360, s.screenWidth());
        assertEquals(780, s.screenHeight());
    }

    @Test public void aStuckCaptureThreadMakesAStartGiveUpWithinTwoSeconds() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        java.lang.reflect.Field f = HostSessionService.class.getDeclaredField("captureHandler");
        f.setAccessible(true);
        java.util.concurrent.CountDownLatch stuck = new java.util.concurrent.CountDownLatch(1);
        ((android.os.Handler) f.get(s)).post(() -> {
            try {
                stuck.await(20, TimeUnit.SECONDS);
            } catch (InterruptedException stopped) {
                Thread.currentThread().interrupt();
            }
        });
        long started = System.nanoTime();
        assertEquals("", s.startVideo("h264", 2_000_000));
        long tookMs = (System.nanoTime() - started) / 1_000_000;
        assertTrue("took " + tookMs + " ms", tookMs >= HostSessionService.VIDEO_SWITCH_MS - 100 && tookMs < HostSessionService.VIDEO_SWITCH_MS + 1500);
        assertTrue("the encoder ran on", made.get(0).released);
        assertTrue("the display changed while the capture thread was stuck", mirror.calls.isEmpty());
        stuck.countDown();
        settleCapture(s);
        assertFalse("a late switch drew into a released encoder", mirror.calls.contains(made.get(0).surface));
        assertSame("the picture reader was not put back", reader.getSurface(), mirror.surface);
        assertEquals(360, s.screenWidth());
        // The capture thread is back: video starts, the late switch long superseded.
        mirror.calls.clear();
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        assertSame(made.get(1).surface, mirror.surface);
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

    // ---- The video turns with the phone --------------------------------------

    @Test public void turnedSwapsForQuarterTurns() {
        assertArrayEquals(new int[]{1080, 2400}, HostSessionService.turned(1080, 2400, Surface.ROTATION_0));
        assertArrayEquals(new int[]{2400, 1080}, HostSessionService.turned(1080, 2400, Surface.ROTATION_90));
        assertArrayEquals(new int[]{1080, 2400}, HostSessionService.turned(1080, 2400, Surface.ROTATION_180));
        assertArrayEquals(new int[]{2400, 1080}, HostSessionService.turned(1080, 2400, Surface.ROTATION_270));
        // The quarter turns between two rotations, either way round.
        assertArrayEquals(new int[]{2400, 1080}, HostSessionService.turned(1080, 2400, Surface.ROTATION_0 - Surface.ROTATION_270));
        assertArrayEquals(new int[]{1080, 2400}, HostSessionService.turned(1080, 2400, Surface.ROTATION_90 - Surface.ROTATION_270));
        // The screen after a turn, from the geometry known before it: as the display reports it once it has turned...
        assertArrayEquals(new int[]{2400, 1080, Surface.ROTATION_90},
                HostSessionService.turnedScreen(2400, 1080, Surface.ROTATION_90, 1080, 2400, Surface.ROTATION_0));
        // ...while the size it reports is still the one from before the turn...
        assertArrayEquals(new int[]{2400, 1080, Surface.ROTATION_90},
                HostSessionService.turnedScreen(1080, 2400, Surface.ROTATION_90, 1080, 2400, Surface.ROTATION_0));
        assertArrayEquals("the size had not caught up after the video turned", new int[]{2400, 1080, Surface.ROTATION_90},
                HostSessionService.turnedScreen(1080, 2400, Surface.ROTATION_90, 2400, 1080, Surface.ROTATION_90));
        // ...or already the turned one while the rotation is not.
        assertArrayEquals(new int[]{1080, 2400, Surface.ROTATION_0},
                HostSessionService.turnedScreen(2400, 1080, Surface.ROTATION_0, 1080, 2400, Surface.ROTATION_0));
        // A half turn keeps the sides. A size of the display's own (a fold, a new resolution) is taken as it is.
        assertArrayEquals(new int[]{1080, 2400, Surface.ROTATION_180},
                HostSessionService.turnedScreen(1080, 2400, Surface.ROTATION_180, 1080, 2400, Surface.ROTATION_0));
        assertArrayEquals(new int[]{1768, 2208, Surface.ROTATION_0},
                HostSessionService.turnedScreen(1768, 2208, Surface.ROTATION_0, 1080, 2400, Surface.ROTATION_0));
    }

    @Test public void rotationDuringVideoKeepsControl() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        assertTrue("video does not hear of the screen turning", listensForTurns(s));
        s.setVideoBitrate(1_500_000);
        FakeCodec first = made.get(0);
        mirror.calls.clear();
        // The engine asks for units all the while, and must never find no video: that would end the screen.
        java.util.concurrent.atomic.AtomicBoolean polling = new java.util.concurrent.atomic.AtomicBoolean(true);
        List<byte[]> polled = new java.util.concurrent.CopyOnWriteArrayList<>();
        Thread engine = new Thread(() -> {
            while (polling.get()) {
                byte[] unit = s.nextVideo(20);
                if (unit != null) polled.add(unit);
            }
        }, "engine");
        engine.start();
        // The phone turns. Android tells of its size and its rotation one at a time.
        turn(s, 1600, 720, Surface.ROTATION_90);
        // A tap before the video has turned is not mapped into a screen it no longer shows, and control stays.
        s.inject(click(400, 800));
        assertEquals("a tap went into the turned screen through the old picture", 0, sink.injections);
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
        settleTurn(s);
        polling.set(false);
        engine.join(2000);
        assertFalse("the engine is stuck asking for units", engine.isAlive());
        for (byte[] unit : polled) assertFalse("the screen ended while the video turned", Arrays.equals(VideoEncoder.FAILED, unit));
        assertEquals("one turn makes one fresh encoder", 2, made.size());
        FakeCodec second = made.get(1);
        assertEquals("the video is not at the turned size", 1600, second.configured.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(720, second.configured.getInteger(MediaFormat.KEY_HEIGHT));
        assertEquals("the bitrate did not go on", 1_500_000, second.configured.getInteger(MediaFormat.KEY_BIT_RATE));
        assertEquals("the display is not drawing into the fresh encoder", Arrays.asList("none", "resize 1600x720@" + DPI, second.surface), mirror.calls);
        assertTrue("the encoder from before the turn ran on", first.released);
        assertFalse(second.released);
        assertEquals(1600, s.screenWidth());
        assertEquals(720, s.screenHeight());
        // The fresh encoder's first unit is the keyframe the viewer starts again from.
        second.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
        second.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), s.nextVideo(1000));
        s.setVideoBitrate(900_000);
        assertEquals(900_000, second.last(MediaCodec.PARAMETER_KEY_VIDEO_BITRATE));
        // Control goes on, in the turned screen.
        s.inject(click(1200, 600));
        assertEquals("control stopped when the phone turned", 1, sink.injections);
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
        assertTrue(HostSessionService.controlAllowed());
        org.json.JSONObject sent = new org.json.JSONObject(sink.lastJson);
        assertEquals(1200, sent.getDouble("x"), 0.01);
        assertEquals(600, sent.getDouble("y"), 0.01);
        assertEquals(1f, sink.lastScale, 0f);
    }

    // Android can report the size from before a turn for a moment after it: the turn is told by the rotation.
    @Test public void aTurnIsSeenWhileTheSizeReportedLags() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        shadowOf(display(s)).setRotation(Surface.ROTATION_270);
        settleTurn(s);
        assertEquals(2, made.size());
        assertEquals(1600, made.get(1).configured.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(720, s.screenHeight());
        // Still the old size reported: the tap goes where the turned screen has it.
        s.inject(click(1599, 0));
        assertEquals(1, sink.injections);
        org.json.JSONObject sent = new org.json.JSONObject(sink.lastJson);
        assertEquals(1599, sent.getDouble("x"), 0.01);
        assertEquals(0, sent.getDouble("y"), 0.01);
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
    }

    // A viewer that comes while the phone is turned (one coming back in landscape, say): video starts turned,
    // and no turn follows. Pictures after it are still those of the screen sharing started with.
    @Test public void videoStartedOnATurnedPhoneStartsTurned() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        MnetAccessibilityService sink = controlled(s);
        turn(s, 1600, 720, Surface.ROTATION_90);
        assertEquals("video did not start turned", "1600x720", s.startVideo("h264", 2_000_000));
        assertEquals(Arrays.asList("none", "resize 1600x720@" + DPI, made.get(0).surface), mirror.calls);
        settleTurn(s); // the start's own look at the screen
        assertEquals("a start on a turned phone was turned again", 1, made.size());
        s.inject(click(1200, 600));
        assertEquals(1, sink.injections);
        org.json.JSONObject sent = new org.json.JSONObject(sink.lastJson);
        assertEquals(1200, sent.getDouble("x"), 0.01);
        assertEquals(600, sent.getDouble("y"), 0.01);
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
        s.stopVideo();
        assertSame(reader.getSurface(), mirror.surface);
        s.inject(click(100, 100));
        assertEquals("a picture tap was mapped into a turned screen", 1, sink.injections);
        assertTrue((Boolean) get(s, "inputGeometryInvalid"));
    }

    // Locking a phone held sideways turns its screen upright for the lock screen while it is off. The viewer
    // keeps the notice, at the turned size, not black video from the fresh encoder; video goes on once it is on.
    @Test public void aTurnWhileTheScreenIsOffKeepsTheNoticeUp() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        power().setIsInteractive(false);
        receiver(s).onReceive(s, new Intent(Intent.ACTION_SCREEN_OFF));
        settleCapture(s);
        assertEquals("the viewer was not told the screen is off", 2, s.nextVideo(1000)[0]);
        // The moment the display draws into the fresh encoder, before it takes over, the notice must
        // already be what it shows: its first (black) keyframe, made right then, must not go.
        java.util.concurrent.atomic.AtomicReference<Boolean> darkAtSwitch = new java.util.concurrent.atomic.AtomicReference<>();
        mirror.onSurface = surface -> {
            if (made.size() < 2 || surface != made.get(1).surface || darkAtSwitch.get() != null) return;
            darkAtSwitch.set(made.get(1).owner.dark());
            made.get(1).emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
            made.get(1).emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
            try {
                assertTrue(made.get(1).awaitDrained());
            } catch (InterruptedException interrupted) {
                throw new AssertionError(interrupted);
            }
        };
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals(2, made.size());
        assertEquals("the fresh encoder could send black video before the notice", Boolean.TRUE, darkAtSwitch.get());
        FakeCodec fresh = made.get(1);
        fresh.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertTrue(fresh.awaitDrained());
        byte[] still = s.nextVideo(1000);
        assertNotNull(still);
        assertEquals("black video took the notice's place", 2, still[0]);
        byte[] jpeg = Arrays.copyOfRange(still, 2, still.length);
        android.graphics.Bitmap shown = android.graphics.BitmapFactory.decodeByteArray(jpeg, 0, jpeg.length);
        assertNotNull(shown);
        assertEquals("the notice is not at the turned size", 1600, shown.getWidth());
        assertNull("black video went after the notice", s.nextVideo(50));
        // The screen comes on: the fresh encoder is asked for a keyframe, and video goes on from it.
        fresh.params.clear();
        power().setIsInteractive(true);
        receiver(s).onReceive(s, new Intent(Intent.ACTION_SCREEN_ON));
        settleCapture(s);
        assertTrue("the screen came on and the fresh encoder was asked for no keyframe", fresh.askedForKey());
        fresh.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), s.nextVideo(1000));
    }

    // A phone that runs one encoder at a time refuses a second while the first runs. The old one stops first and
    // stays the video, stopped: the engine waits on it and never sees the screen end. Then the next takes over.
    @Test public void aPhoneWithOneEncoderTurnsByStoppingTheOldOneFirst() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made, oneAtATime(made));
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        mirror.calls.clear();
        // Between the two encoders, the engine asking for a unit waits for the next, and gets none.
        java.util.concurrent.atomic.AtomicLong waitedMs = new java.util.concurrent.atomic.AtomicLong(-1);
        java.util.concurrent.atomic.AtomicReference<byte[]> between = new java.util.concurrent.atomic.AtomicReference<>();
        mirror.onSurface = surface -> {
            if (made.size() < 3 || surface != made.get(2).surface || waitedMs.get() >= 0) return;
            long started = System.nanoTime();
            between.set(s.nextVideo(150));
            waitedMs.set((System.nanoTime() - started) / 1_000_000);
        };
        java.util.concurrent.atomic.AtomicBoolean polling = new java.util.concurrent.atomic.AtomicBoolean(true);
        List<byte[]> polled = new java.util.concurrent.CopyOnWriteArrayList<>();
        Thread engine = new Thread(() -> {
            while (polling.get()) {
                byte[] unit = s.nextVideo(20);
                if (unit != null) polled.add(unit);
            }
        }, "engine");
        engine.start();
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        polling.set(false);
        engine.join(2000);
        assertFalse("the engine is stuck asking for units", engine.isAlive());
        for (byte[] unit : polled) assertFalse("the screen ended while the video turned", Arrays.equals(VideoEncoder.FAILED, unit));
        assertEquals("a fresh encoder beside the old one, then one more once it stopped", 3, made.size());
        assertEquals(1600, made.get(1).asked.getInteger(MediaFormat.KEY_WIDTH));
        assertNull("two encoders ran at once", made.get(1).configured);
        assertTrue(made.get(1).released);
        assertTrue("the old encoder ran on", made.get(0).released);
        FakeCodec next = made.get(2);
        assertEquals("the video is not at the turned size", 1600, next.configured.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(720, next.configured.getInteger(MediaFormat.KEY_HEIGHT));
        assertFalse(next.released);
        assertEquals(Arrays.asList("none", "none", "resize 1600x720@" + DPI, next.surface), mirror.calls);
        assertNull("a unit came between the two encoders", between.get());
        assertTrue("the engine was not kept waiting between the encoders: " + waitedMs.get() + " ms", waitedMs.get() >= 100);
        assertEquals(1600, s.screenWidth());
        assertEquals(720, s.screenHeight());
        next.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
        next.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertArrayEquals(VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), s.nextVideo(1000));
        // Control goes on, in the turned screen.
        s.inject(click(1200, 600));
        assertEquals("control stopped when a phone with one encoder turned", 1, sink.injections);
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
        assertTrue(HostSessionService.controlAllowed());
    }

    // One encoder at a time, and none takes the turned size: one at the old size takes over, video goes on as it
    // was, and only control ends, as it does for pictures. The same screen is not tried again; another turn is.
    @Test public void aTurnNoEncoderCanTakeGoesBackToTheOldSizeAndEndsOnlyControl() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        java.util.function.Consumer<FakeCodec> one = oneAtATime(made);
        // The third, the one tried once the old encoder stopped, refuses the turned size.
        captured(s, mirror, made, codec -> {
            one.accept(codec);
            codec.refuseConfigure = made.size() == 2;
        });
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        mirror.calls.clear();
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals(4, made.size());
        assertEquals(1600, made.get(2).asked.getInteger(MediaFormat.KEY_WIDTH));
        FakeCodec back = made.get(3);
        assertEquals("the video is not back at its own size", 720, back.configured.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(1600, back.configured.getInteger(MediaFormat.KEY_HEIGHT));
        assertTrue(made.get(0).released && made.get(1).released && made.get(2).released);
        assertEquals(Arrays.asList("none", "none", "resize 720x1600@" + DPI, back.surface), mirror.calls);
        keptTheVideo(s, back, mirror, sink);
        // Changes of other kinds with the phone still turned stop no encoder again; another turn tries again.
        otherChange(s);
        settleTurn(s);
        assertEquals("a turn already refused was tried again", 4, made.size());
        assertFalse(back.released);
        turn(s, 1600, 720, Surface.ROTATION_270);
        settleTurn(s);
        assertEquals(6, made.size());
        assertEquals(1600, s.screenWidth());
    }

    // One encoder at a time, and the display refuses the turned size: the encoder started for it goes before
    // the one at the old size is asked for, which takes over; only control ends.
    @Test public void aTurnTheDisplayRefusesOnAPhoneWithOneEncoderGoesBackToTheOldSize() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made, oneAtATime(made));
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        mirror.calls.clear();
        mirror.refuse = "1600x720";
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals(4, made.size());
        assertNotNull("no encoder started at the turned size once the old one stopped", made.get(2).configured);
        assertTrue(made.get(2).released);
        assertFalse("the display drew into the encoder it refused", mirror.calls.contains(made.get(2).surface));
        FakeCodec back = made.get(3);
        assertNotNull("the encoder at the old size did not start", back.configured);
        assertEquals(720, back.configured.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(Arrays.asList("none", "none", "none", "resize 720x1600@" + DPI, back.surface), mirror.calls);
        keptTheVideo(s, back, mirror, sink);
    }

    // No encoder starts at all once the old one stopped: video ends, and only after one at the old size was tried.
    // The engine's next unit is FAILED, which ends the viewer's screen; coming back, it starts again, the encoder free.
    @Test public void aTurnNoEncoderAtAllCanTakeEndsVideoAfterTryingTheOldSize() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made, codec -> codec.refuseConfigure = !made.isEmpty());
        controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        mirror.calls.clear();
        java.util.concurrent.atomic.AtomicInteger endedAt = new java.util.concurrent.atomic.AtomicInteger(-1);
        Thread engine = new Thread(() -> {
            long until = System.nanoTime() + TimeUnit.SECONDS.toNanos(10);
            while (System.nanoTime() < until) {
                if (Arrays.equals(VideoEncoder.FAILED, s.nextVideo(20))) {
                    endedAt.set(made.size());
                    return;
                }
            }
        }, "engine");
        engine.start();
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        engine.join(5000);
        assertFalse("the screen did not end", engine.isAlive());
        assertEquals(4, made.size());
        assertEquals("the screen ended before the old size was tried", 4, endedAt.get());
        assertEquals(1600, made.get(1).asked.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(1600, made.get(2).asked.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals("the old size was not tried", 720, made.get(3).asked.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(1600, made.get(3).asked.getInteger(MediaFormat.KEY_HEIGHT));
        for (FakeCodec codec : made) assertTrue("an encoder ran on", codec.released);
        assertArrayEquals(VideoEncoder.FAILED, s.nextVideo(10));
        assertEquals("the display is not back on the picture reader",
                Arrays.asList("none", "none", "resize 360x780@" + DPI, reader.getSurface()), mirror.calls);
        assertEquals(360, s.screenWidth());
        assertEquals(780, s.screenHeight());
        assertFalse("still listening once video ended", listensForTurns(s));
        assertFalse("control ended for good with a session that starts again", (Boolean) get(s, "inputGeometryInvalid"));
    }

    @Test public void aTurnTheDisplayRefusesKeepsTheVideoAndEndsOnlyControl() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        mirror.calls.clear();
        mirror.refuse = "1600x720";
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals(2, made.size());
        assertTrue("the encoder that could not take over ran on", made.get(1).released);
        assertFalse("the display drew into the encoder that could not take over", mirror.calls.contains(made.get(1).surface));
        assertEquals("the display is not back on the encoder it had", Arrays.asList("none", "none", "resize 720x1600@" + DPI, made.get(0).surface), mirror.calls);
        keptTheVideo(s, made.get(0), mirror, sink);
        // Turning back needs nothing: the video was never turned.
        mirror.calls.clear();
        turn(s, 720, 1600, Surface.ROTATION_0);
        settleTurn(s);
        assertEquals(2, made.size());
        assertTrue(mirror.calls.isEmpty());
    }

    // After a turn that could not be followed: the same encoder at the same size, the screen not ended, control off.
    private static void keptTheVideo(HostSessionService s, FakeCodec codec, FakeMirror mirror, MnetAccessibilityService sink) throws Exception {
        assertFalse("the encoder that was running stopped", codec.released);
        assertSame(codec.surface, mirror.surface);
        assertEquals(720, s.screenWidth());
        assertEquals(1600, s.screenHeight());
        codec.emit(MediaCodec.BUFFER_FLAG_CODEC_CONFIG, CONFIG);
        codec.emit(MediaCodec.BUFFER_FLAG_KEY_FRAME, IDR);
        assertArrayEquals("viewing did not go on", VideoEncoder.unit(1, true, CONFIG, ByteBuffer.wrap(IDR)), s.nextVideo(1000));
        assertTrue("control went on in a screen the video does not show", (Boolean) get(s, "inputGeometryInvalid"));
        assertFalse(HostSessionService.controlAllowed());
        s.inject(click(360, 800));
        assertEquals(0, sink.injections);
    }

    // A half turn keeps the video's size: nothing is made again, and control follows the screen.
    // A change of another kind (here the screen's state) changes nothing.
    @Test public void aHalfTurnOrAnotherChangeOfTheDisplayMakesNoEncoder() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s); // the start's own look at the screen
        mirror.calls.clear();
        otherChange(s);
        settleTurn(s);
        assertEquals(1, made.size());
        turn(s, 720, 1600, Surface.ROTATION_180);
        settleTurn(s);
        assertEquals("a half turn made a fresh encoder", 1, made.size());
        assertTrue(mirror.calls.isEmpty());
        assertFalse(made.get(0).released);
        s.inject(click(360, 800));
        assertEquals("control stopped after a half turn", 1, sink.injections);
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
    }

    // A finger the viewer holds lets go whenever what input maps through changes: video starting,
    // a turn (a half turn too, which keeps the size), and video stopping. A stroke never goes on
    // in a screen that turned under it.
    @Test public void everyChangeOfWhatInputMapsThroughLetsGoOfTheFingers() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        controlled(s);
        int before = MnetAccessibilityService.letGo;
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        assertTrue("video started with a finger down", MnetAccessibilityService.letGo > before);
        before = MnetAccessibilityService.letGo;
        turn(s, 720, 1600, Surface.ROTATION_180);
        settleTurn(s);
        assertEquals(1, made.size());
        assertTrue("a half turn kept a finger down", MnetAccessibilityService.letGo > before);
        before = MnetAccessibilityService.letGo;
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals(2, made.size());
        assertTrue("a quarter turn kept a finger down", MnetAccessibilityService.letGo > before);
        before = MnetAccessibilityService.letGo;
        s.stopVideo();
        assertTrue("video stopped with a finger down", MnetAccessibilityService.letGo > before);
    }

    // The virtual display video draws into is a display too, as is any other: only the phone's own screen turns video.
    @Test public void aChangeOfAnotherDisplayTurnsNothing() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        settleTurn(s);
        int other = org.robolectric.shadows.ShadowDisplayManager.addDisplay("w320dp-h470dp");
        settleCapture(s);
        org.robolectric.shadows.ShadowDisplayManager.changeDisplay(other, "w470dp-h320dp");
        settleCapture(s);
        assertFalse("another display's change was taken for the phone's", (Boolean) get(s, "turnAsked"));
        settleTurn(s);
        assertEquals(1, made.size());
    }

    // Video that stopped no longer turns. Pictures go on with the geometry they were set up for, control as before.
    @Test public void aTurnAfterVideoStoppedLeavesPicturesAsTheyWere() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        MnetAccessibilityService sink = controlled(s);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals(2, made.size());
        s.stopVideo();
        assertFalse("still listening after video stopped", listensForTurns(s));
        assertSame(reader.getSurface(), mirror.surface);
        assertEquals(360, s.screenWidth());
        assertEquals(780, s.screenHeight());
        // A picture tap with the phone still turned ends control, as it always has for pictures.
        s.inject(click(100, 100));
        assertEquals(0, sink.injections);
        assertTrue("a picture tap was mapped into a turned screen", (Boolean) get(s, "inputGeometryInvalid"));
        // Turning again makes nothing: video is not running.
        turn(s, 720, 1600, Surface.ROTATION_0);
        settleTurn(s);
        assertEquals(2, made.size());
        // Every way video ends stops listening. The end of a session is not one: the engine stops each
        // connection's video itself, and a late end must leave the next session's video turning.
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        assertTrue(listensForTurns(s));
        s.onSessionEnd();
        assertTrue("the end of a session stopped the video turning", listensForTurns(s));
        s.stopVideo();
        assertFalse("still listening after video stopped", listensForTurns(s));
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        assertTrue(listensForTurns(s));
        controller.destroy();
        controller = null;
        assertFalse("still listening after sharing stopped", listensForTurns(s));
    }

    // An earlier video's stop that comes late (from an older connection, on another thread) leaves a newer video listening,
    // with the look at the screen it asked for still on its way.
    @Test public void aLateStopLeavesANewerVideoTurning() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        captured(s, mirror, made);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        java.lang.reflect.Method late = HostSessionService.class.getDeclaredMethod("stopListeningForTurns");
        late.setAccessible(true);
        late.invoke(s);
        assertTrue("a late stop left the running video deaf to turns", listensForTurns(s));
        assertTrue("a late stop took the running video's look at the screen", (Boolean) get(s, "turnAsked"));
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertEquals("the video did not turn", 2, made.size());
        assertEquals(1600, s.screenWidth());
    }

    // Video stopping just as the display switched to the fresh encoder: it goes too, and the display ends on the picture reader.
    @Test public void videoStoppingWhileItTurnsReleasesBothEncoders() throws Exception {
        HostSessionService s = hosting();
        FakeMirror mirror = new FakeMirror();
        List<FakeCodec> made = new java.util.concurrent.CopyOnWriteArrayList<>();
        android.media.ImageReader reader = captured(s, mirror, made);
        assertEquals("720x1600", s.startVideo("h264", 2_000_000));
        java.util.concurrent.atomic.AtomicReference<Thread> stopping = new java.util.concurrent.atomic.AtomicReference<>();
        mirror.onSurface = surface -> {
            if (made.size() < 2 || surface != made.get(1).surface || stopping.get() != null) return;
            Thread stop = new Thread(s::stopVideo, "engine-stop");
            stopping.set(stop);
            stop.start();
            // Until the stop has taken the video: its switch back to pictures waits behind this turn.
            try {
                for (int i = 0; i < 400 && get(s, "video") != null; i++) Thread.sleep(5);
            } catch (Exception interrupted) {
                throw new AssertionError(interrupted);
            }
        };
        turn(s, 1600, 720, Surface.ROTATION_90);
        settleTurn(s);
        assertNotNull("the display never switched to a fresh encoder", stopping.get());
        stopping.get().join(5000);
        assertFalse(stopping.get().isAlive());
        assertEquals(2, made.size());
        assertTrue("the fresh encoder ran on after video stopped", made.get(1).released);
        assertTrue(made.get(0).released);
        assertSame("the display is not back on the picture reader", reader.getSurface(), mirror.surface);
        assertEquals(360, s.screenWidth());
        assertEquals(780, s.screenHeight());
        assertFalse((Boolean) get(s, "inputGeometryInvalid"));
        assertFalse(listensForTurns(s));
        assertArrayEquals("video this phone stopped goes on", VideoEncoder.FAILED, s.nextVideo(10));
    }

    private static android.view.Display display(HostSessionService s) {
        return ((android.view.WindowManager) s.getSystemService(Context.WINDOW_SERVICE)).getDefaultDisplay();
    }

    // The phone's screen as Android reports it: its width, its height and its rotation, each a change
    // of its own that reaches the capture thread before the next. Halfway, the screen is neither shape.
    private static void turn(HostSessionService s, int w, int h, int rotation) throws Exception {
        org.robolectric.shadows.ShadowDisplay screen = shadowOf(display(s));
        screen.setRealWidth(w);
        settleCapture(s);
        screen.setRealHeight(h);
        settleCapture(s);
        screen.setRotation(rotation);
    }

    // A change of the screen that is not its size or rotation (it dozes), heard by the service.
    private static void otherChange(HostSessionService s) throws Exception {
        shadowOf(display(s)).setState(android.view.Display.STATE_DOZE);
        settleCapture(s);
        assertTrue("the service did not hear of the change", (Boolean) get(s, "turnAsked"));
    }

    // Lets Android's word of a change reach the capture thread, then the screen settle and video turn with it.
    private static void settleTurn(HostSessionService s) throws Exception {
        settleCapture(s);
        org.robolectric.shadows.ShadowSystemClock.advanceBy(java.time.Duration.ofMillis(HostSessionService.turnSettleMs));
        settleCapture(s);
    }

    // Control allowed for the viewer, as the person here allows it; taps reach the returned stub.
    private static MnetAccessibilityService controlled(HostSessionService s) throws Exception {
        MnetAccessibilityService sink = new MnetAccessibilityService();
        MnetAccessibilityService.current = sink;
        set(s, "autoAccept", true);
        assertTrue(s.acceptSession("viewer"));
        ServiceTest.requestControl(s);
        assertTrue(HostSessionService.answerControl(HostSessionService.controlSession(), true));
        ServiceTest.settle();
        assertTrue(HostSessionService.controlAllowed());
        return sink;
    }

    private static String click(int x, int y) {
        return "{\"kind\":\"pointer\",\"action\":\"click\",\"x\":" + x + ",\"y\":" + y + "}";
    }

    // Whether the service's display listener is registered with Android now.
    private static boolean listensForTurns(HostSessionService s) throws Exception {
        Object turns = get(s, "turns");
        Class<?> global = Class.forName("android.hardware.display.DisplayManagerGlobal");
        Object instance = global.getMethod("getInstance").invoke(null);
        java.lang.reflect.Field listeners = global.getDeclaredField("mDisplayListeners");
        listeners.setAccessible(true);
        for (Object delegate : (Iterable<?>) listeners.get(instance)) {
            java.lang.reflect.Field listener = delegate.getClass().getDeclaredField("mListener");
            listener.setAccessible(true);
            if (listener.get(delegate) == turns) return true;
        }
        return false;
    }

    private static Object get(Object o, String field) throws Exception {
        java.lang.reflect.Field f = o.getClass().getDeclaredField(field);
        f.setAccessible(true);
        return f.get(o);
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
        volatile MediaFormat configured, asked;
        volatile Surface surface;
        volatile VideoEncoder owner;
        // Refuses to start while this says another codec is in use (a phone that runs one encoder at a time).
        volatile java.util.function.BooleanSupplier busy = () -> false;
        volatile Thread releasedOn;
        private android.media.ImageReader surfaceOwner;
        volatile boolean started, released, calledAfterRelease, fail, refuseConfigure;
        volatile int largest = Integer.MAX_VALUE;
        // The largest side it runs at 60 a second; larger ones, up to largest, only at 30.
        volatile int fastest = Integer.MAX_VALUE;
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

        @Override public boolean supports(int w, int h, int fps) {
            return w <= largest && h <= largest && (fps <= VideoEncoder.SLOWER_RATE || (w <= fastest && h <= fastest));
        }
        @Override public void configure(MediaFormat format) {
            use();
            asked = format;
            if (refuseConfigure || busy.getAsBoolean()) throw new IllegalArgumentException("unsupported");
            configured = format;
        }
        @Override public Surface createInputSurface() {
            use();
            surfaceOwner = android.media.ImageReader.newInstance(16, 16, android.graphics.PixelFormat.RGBA_8888, 2);
            surface = surfaceOwner.getSurface();
            return surface;
        }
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
        @Override public void release() {
            releasedOn = Thread.currentThread();
            released = true;
        }
    }

    // The virtual display's switches, recorded: "none" for no surface, "resize WxH@dpi", or the surface set.
    static final class FakeMirror implements HostSessionService.Mirror {
        final List<Object> calls = new java.util.concurrent.CopyOnWriteArrayList<>();
        volatile Surface surface;
        volatile String refuse = "";
        // Called on the capture thread once a surface is set: what else happens at that moment.
        volatile java.util.function.Consumer<Surface> onSurface = s -> { };

        @Override public void setSurface(Surface s) {
            calls.add(s == null ? "none" : s);
            surface = s;
            onSurface.accept(s);
        }

        @Override public void resize(int width, int height, int dpi) {
            if (refuse.equals(width + "x" + height)) throw new IllegalStateException("refused");
            calls.add("resize " + width + "x" + height + "@" + dpi);
        }
    }
}
