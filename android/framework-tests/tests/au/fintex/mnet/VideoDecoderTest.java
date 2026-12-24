package au.fintex.mnet;

import android.content.Intent;
import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.os.Handler;
import android.view.MotionEvent;
import android.view.Surface;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.view.View;
import android.view.ViewGroup;
import android.widget.ImageView;
import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;
import java.util.function.BooleanSupplier;
import org.junit.After;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.Shadows;
import org.robolectric.android.controller.ActivityController;
import org.robolectric.annotation.Config;
import org.robolectric.shadows.MediaCodecInfoBuilder;
import org.robolectric.shadows.ShadowMediaCodecList;
import static org.junit.Assert.*;

// The viewing phone's H.264 decoder, through a fake codec: no real MediaCodec,
// surface or SurfaceFlinger runs here. The viewer page is driven as in
// ViewerActivityTest, with a fake engine.
@RunWith(RobolectricTestRunner.class) @Config(manifest = Config.NONE, sdk = {24, 33})
public class VideoDecoderTest {
    private static final byte[] PPS = {0x68, (byte) 0xCE, 0x3C, (byte) 0x80};
    private static final byte[] SLICE = {0x65, (byte) 0x88, (byte) 0x84, 0x21};
    private static final byte[] DELTA = {0, 0, 0, 1, 0x41, (byte) 0x9A, 0x02};

    @After public void reset() {
        ViewerActivity.videos = ViewerActivity.HARDWARE;
        MnetVpnService.node = null;
        ShadowMediaCodecList.reset();
        ViewerActivity.forgetKept();
        ViewerActivity.picturesOnly.clear();
        readers.clear();
    }

    // ---- Annex-B ------------------------------------------------------------

    @Test public void nalsSplitsThreeAndFourByteStartCodes() {
        byte[] stream = {
                9, 9, // before the first start code: not a unit
                0, 0, 0, 1, 0x67, 1, 2,
                0, 0, 1, 0x68, 3,
                0, 0, 0, 1, 0, 0, 1, // an empty unit between two start codes
                0x65, 4, 5, 0, 0, // trailing zeros belong to no unit
                0, 0, 1, 0x41, 6};
        List<byte[]> units = VideoDecoder.nals(stream);
        assertEquals(4, units.size());
        assertArrayEquals(new byte[]{0x67, 1, 2}, units.get(0));
        assertArrayEquals(new byte[]{0x68, 3}, units.get(1));
        assertArrayEquals(new byte[]{0x65, 4, 5}, units.get(2));
        assertArrayEquals(new byte[]{0x41, 6}, units.get(3));
        assertTrue(VideoDecoder.nals(new byte[]{1, 2, 3}).isEmpty());
        assertTrue(VideoDecoder.nals(new byte[0]).isEmpty());
        assertTrue(VideoDecoder.nals(null).isEmpty());
    }

    @Test public void parameterSetsFindSpsAndPps() {
        byte[] sps = sps(720, 1600);
        byte[][] sets = VideoDecoder.parameterSets(key(sps));
        assertNotNull(sets);
        assertArrayEquals(sps, sets[0]);
        assertArrayEquals(PPS, sets[1]);
        assertNull("a delta has none", VideoDecoder.parameterSets(DELTA));
        assertNull("an SPS alone is not enough", VideoDecoder.parameterSets(join(start(sps), start(SLICE))));
        assertNull("a PPS alone is not enough", VideoDecoder.parameterSets(join(start(PPS), start(SLICE))));
        assertNull(VideoDecoder.parameterSets(null));
    }

    // Robolectric lists no codecs: a phone without an AVC decoder asks for pictures.
    @Test public void codecsEmptyWithoutDecoder() {
        assertEquals("", VideoDecoder.codecs());
    }

    @Config(sdk = 33)
    @Test public void codecsListH264OnlyForADecoder() {
        // MediaCodecList reads the phone's codecs once; reset() makes it read them again.
        ShadowMediaCodecList.reset();
        ShadowMediaCodecList.addCodec(avc("c2.fake.avc.encoder", true));
        assertEquals("an encoder decodes nothing", "", VideoDecoder.codecs());
        ShadowMediaCodecList.reset();
        ShadowMediaCodecList.addCodec(avc("c2.fake.avc.encoder", true));
        ShadowMediaCodecList.addCodec(avc("c2.fake.avc.decoder", false));
        assertEquals("h264", VideoDecoder.codecs());
    }

    // Only a hint for configure (the size shown comes from the decoder), but read as the standard says.
    @Test public void spsSizeReadsTheCodedPictureAndItsCropping() {
        assertArrayEquals(new int[]{720, 1600}, VideoDecoder.spsSize(sps(720, 1600)));
        assertArrayEquals(new int[]{1600, 720}, VideoDecoder.spsSize(sps(1600, 720)));
        // High profile, scaling lists, picture order type 1, cropped to 1080 wide (crop unit 2).
        Bits high = new Bits();
        high.u(8, 0x67).u(8, 100).u(8, 0).u(8, 41).ue(0);
        high.ue(1).ue(0).ue(0).u(1, 0).u(1, 1); // 4:2:0, 8 bits, no bypass, scaling matrix present
        high.u(1, 1).se(-8); // list 0: one delta, then all at the last scale
        for (int i = 1; i < 6; i++) high.u(1, 0);
        high.u(1, 1);
        for (int i = 0; i < 64; i++) high.se(0); // list 6 (8x8): every delta read
        high.u(1, 0);
        high.ue(0).ue(1).u(1, 0).se(-2).se(1).ue(2).se(3).se(-3); // frame num; POC type 1 with its cycle
        high.ue(1).u(1, 0).ue(67).ue(149).u(1, 1).u(1, 1); // 68x150 macroblocks, frames only
        high.u(1, 1).ue(0).ue(4).ue(0).ue(0).u(1, 0); // crop 8 px on the right; no VUI
        assertArrayEquals(new int[]{1080, 2400}, VideoDecoder.spsSize(high.nal()));
        // Interlaced: map units are field pairs and the crop unit is 4 rows.
        Bits fields = new Bits();
        fields.u(8, 0x67).u(8, 77).u(8, 0).u(8, 40).ue(0).ue(0).ue(0).ue(0).ue(2).u(1, 0);
        fields.ue(119).ue(33).u(1, 0).u(1, 1).u(1, 1);
        fields.u(1, 1).ue(0).ue(0).ue(0).ue(2).u(1, 0);
        assertArrayEquals(new int[]{1920, 1080}, VideoDecoder.spsSize(fields.nal()));
        // Three zero bytes in a row need an emulation prevention byte; it is not part of the bits.
        Bits escaped = new Bits();
        escaped.u(8, 0x67).u(8, 66).u(8, 0).u(8, 0).ue(127).ue(0).ue(2).ue(1).u(1, 0);
        escaped.ue(44).ue(99).u(1, 1).u(1, 1).u(1, 0).u(1, 0);
        byte[] nal = escaped.nal();
        assertEquals("the fixture needs an escape", 3, nal[4]);
        assertArrayEquals(new int[]{720, 1600}, VideoDecoder.spsSize(nal));
        assertNull(VideoDecoder.spsSize(new byte[]{0x67, 66}));
        assertNull(VideoDecoder.spsSize(new byte[0]));
    }

    @Test public void formatCarriesTheParameterSetsWithStartCodes() {
        byte[] sps = sps(720, 1600);
        MediaFormat f = VideoDecoder.format(720, 1600, sps, PPS, 2_000_000, 33, true);
        assertEquals(MediaFormat.MIMETYPE_VIDEO_AVC, f.getString(MediaFormat.KEY_MIME));
        assertEquals(720, f.getInteger(MediaFormat.KEY_WIDTH));
        assertEquals(1600, f.getInteger(MediaFormat.KEY_HEIGHT));
        assertArrayEquals(start(sps), bytes(f.getByteBuffer("csd-0")));
        assertArrayEquals(start(PPS), bytes(f.getByteBuffer("csd-1")));
        assertEquals(2_000_000, f.getInteger(MediaFormat.KEY_MAX_INPUT_SIZE));
        assertEquals(0, f.getInteger(MediaFormat.KEY_PRIORITY));
        assertEquals(1, f.getInteger(MediaFormat.KEY_LOW_LATENCY));
        assertFalse("only a decoder that has the feature is asked for it",
                VideoDecoder.format(720, 1600, sps, PPS, 1, 33, false).containsKey(MediaFormat.KEY_LOW_LATENCY));
        MediaFormat old = VideoDecoder.format(720, 1600, sps, PPS, 1, 24, true);
        assertFalse("KEY_LOW_LATENCY needs Android 11", old.containsKey(MediaFormat.KEY_LOW_LATENCY));
        assertEquals(0, old.getInteger(MediaFormat.KEY_PRIORITY));
    }

    @Test public void shownSizeUsesTheCropRectangle() {
        MediaFormat f = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 1088, 2400);
        assertArrayEquals(new int[]{1088, 2400}, VideoDecoder.shownSize(f));
        f.setInteger("crop-left", 0);
        f.setInteger("crop-top", 0);
        f.setInteger("crop-right", 1079);
        f.setInteger("crop-bottom", 2399);
        assertArrayEquals(new int[]{1080, 2400}, VideoDecoder.shownSize(f));
        assertNull(VideoDecoder.shownSize(new MediaFormat()));
        assertNull(VideoDecoder.shownSize(null));
    }

    // ---- The decoder --------------------------------------------------------

    @Test public void theFirstKeyframeConfiguresTheDecoderAndItsPicturesAreDrawn() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        List<int[]> sizes = new CopyOnWriteArrayList<>();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> sizes.add(new int[]{w, h}));
        Surface surface = surface();
        try {
            decoder.attach(surface);
            decoder.queue(DELTA, false);
            byte[] sps = sps(720, 1600), key = key(sps);
            decoder.queue(key, true);
            decoder.queue(DELTA, false);
            FakeCodec codec = codecs.await(1);
            await(() -> codec.fed.size() == 2, "both units fed");
            assertEquals("the delta before any keyframe is dropped, and makes no decoder", 1, codecs.made.size());
            assertSame(surface, codec.surface);
            assertTrue(codec.started);
            assertArrayEquals(start(sps), bytes(codec.format.getByteBuffer("csd-0")));
            assertArrayEquals(start(PPS), bytes(codec.format.getByteBuffer("csd-1")));
            assertEquals("configured at the SPS's size", 720, codec.format.getInteger(MediaFormat.KEY_WIDTH));
            assertEquals(1600, codec.format.getInteger(MediaFormat.KEY_HEIGHT));
            assertTrue(codec.format.getInteger(MediaFormat.KEY_MAX_INPUT_SIZE) >= 720 * 1600);
            assertArrayEquals("the whole unit, parameter sets and all", key, codec.fed.get(0));
            assertArrayEquals(DELTA, codec.fed.get(1));
            assertEquals(MediaCodec.BUFFER_FLAG_KEY_FRAME, (int) codec.flags.get(0));
            assertEquals(0, (int) codec.flags.get(1));
            assertTrue("each input has a later time", codec.times.get(1) > codec.times.get(0));
            // Pictures go straight to the surface.
            codec.output(5);
            await(() -> codec.rendered.contains(5), "the picture is drawn");
            assertFalse(codec.dropped.contains(5));
            // The size comes from the decoder, its crop rectangle first, and is said once.
            MediaFormat out = MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 720, 1616);
            out.setInteger("crop-left", 0);
            out.setInteger("crop-top", 0);
            out.setInteger("crop-right", 719);
            out.setInteger("crop-bottom", 1599);
            codec.formatChanged(out);
            codec.formatChanged(out);
            codec.output(6);
            await(() -> codec.rendered.contains(6), "the next picture");
            assertEquals(1, sizes.size());
            assertArrayEquals(new int[]{720, 1600}, sizes.get(0));
        } finally {
            decoder.release();
        }
    }

    @Test public void aKeyframeWaitsForTheSurface() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            byte[] key = key(sps(720, 1600));
            decoder.queue(key, true);
            decoder.queue(DELTA, false);
            Thread.sleep(50);
            assertTrue("nothing to draw on yet", codecs.made.isEmpty());
            decoder.attach(surface());
            FakeCodec codec = codecs.await(1);
            await(() -> codec.fed.size() == 2, "the keyframe and what follows it are kept");
            assertArrayEquals(key, codec.fed.get(0));
        } finally {
            decoder.release();
        }
    }

    // Rotation (a later task) changes the size, and so the SPS: a new decoder.
    @Test public void aNewSpsRebuildsTheDecoderAndTheOldOneIsHeardNoMore() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            decoder.attach(surface());
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec first = codecs.await(1);
            decoder.queue(DELTA, false);
            // (A keyframe drops what waits before it, so the delta goes in first.)
            await(() -> first.fed.size() == 2, "the delta");
            decoder.queue(key(sps(720, 1600)), true);
            await(() -> first.fed.size() == 3, "the same SPS keeps the decoder");
            assertEquals(1, codecs.made.size());
            byte[] turned = key(sps(1600, 720));
            decoder.queue(turned, true);
            FakeCodec second = codecs.await(2);
            await(() -> second.fed.size() == 1, "the new decoder starts at the keyframe");
            assertTrue("the old decoder stops before the new one starts", first.released && first.stopped);
            assertEquals(1600, second.format.getInteger(MediaFormat.KEY_WIDTH));
            assertArrayEquals(turned, second.fed.get(0));
            // What the old codec still had queued is ignored: its input buffer is never used for the new one.
            first.inputAgain(7);
            first.output(1);
            for (int i = 0; i < 4; i++) decoder.queue(DELTA, false);
            await(() -> second.fed.size() == 5, "video goes on");
            Thread.sleep(30);
            assertFalse(first.calledAfterRelease);
            assertFalse("a buffer the new codec never offered", second.misused);
            assertFalse(first.misused);
            assertEquals(3, first.fed.size());
        } finally {
            decoder.release();
        }
    }

    @Test public void aDecoderErrorWaitsForTheNextKeyframe() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            decoder.attach(surface());
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec first = codecs.await(1);
            await(() -> first.fed.size() == 1, "keyframe fed");
            first.error();
            await(() -> first.released, "a failed decoder is released");
            decoder.queue(DELTA, false);
            decoder.queue(DELTA, false);
            Thread.sleep(40);
            assertEquals("deltas after an error are worth nothing", 1, codecs.made.size());
            assertFalse(first.calledAfterRelease);
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec second = codecs.await(2);
            await(() -> second.fed.size() == 1, "the next keyframe starts again");
            // A codec that throws while being fed is treated the same.
            second.failQueue = true;
            decoder.queue(DELTA, false);
            await(() -> second.released, "a throwing decoder is released");
            second.failQueue = false;
            // One that cannot be configured at all is released, and the next keyframe tries again.
            codecs.refuse = true;
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec refused = codecs.await(3);
            await(() -> refused.released, "a refused configure releases the codec");
            codecs.refuse = false;
            decoder.queue(DELTA, false);
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec fourth = codecs.await(4);
            await(() -> fourth.fed.size() == 1, "fed after the refusal");
            assertEquals("from the keyframe, not the delta before it", MediaCodec.BUFFER_FLAG_KEY_FRAME, (int) fourth.flags.get(0));
        } finally {
            decoder.release();
        }
    }

    // A decoder that lost the picture asks, once, for a keyframe: after an error, a codec
    // that cannot be configured, a full queue and a surface going.
    @Test public void aDecoderThatLostThePictureAsksForAKeyframe() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        java.util.concurrent.atomic.AtomicInteger asked = new java.util.concurrent.atomic.AtomicInteger();
        decoder.setKeyListener(asked::incrementAndGet);
        try {
            // A queue that overflows, before any surface.
            decoder.queue(key(sps(720, 1600)), true);
            for (int i = 0; i < VideoDecoder.MOST_UNITS + 10; i++) decoder.queue(DELTA, false);
            assertEquals("a full queue", 1, asked.get());
            decoder.queue(DELTA, false);
            assertEquals("deltas while waiting do not ask again", 1, asked.get());
            decoder.attach(surface());
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec first = codecs.await(1);
            await(() -> first.fed.size() == 1, "keyframe fed");
            assertEquals("a keyframe that decodes asks for nothing", 1, asked.get());
            first.error();
            await(() -> asked.get() == 2, "a decoder error asks");
            codecs.refuse = true;
            decoder.queue(key(sps(720, 1600)), true);
            await(() -> asked.get() == 3, "a refused configure asks");
            codecs.refuse = false;
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec ok = codecs.await(3);
            await(() -> ok.fed.size() == 1, "fed");
            decoder.attach(null);
            await(() -> asked.get() == 4, "a surface going asks");
            assertEquals(4, asked.get());
        } finally {
            decoder.release();
        }
    }

    // The activity relays that to the host through its viewer, off the main thread, and
    // a decoder that fails again at once does not ask again at once.
    @Test public void aDecoderErrorMakesTheActivityRequestAKeyframe() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            created(video, surface());
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            FakeCodec first = videos.codecs.await(1);
            await(() -> first.fed.size() == 1, "keyframe fed");
            assertEquals(0, s.viewer.keyRequests);
            first.error();
            await(() -> s.viewer.keyRequests == 1, "the viewer is asked for a keyframe");
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            FakeCodec second = videos.codecs.await(2);
            await(() -> second.fed.size() == 1, "decoding goes on");
            second.error();
            Thread.sleep(150);
            assertEquals("a second failure within 500 ms does not ask at once", 1, s.viewer.keyRequests);
            // The decoder still waits for a key: a second later the activity asks again.
            Thread.sleep(600);
            org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(1100));
            await(() -> s.viewer.keyRequests == 2, "asks again while no keyframe comes");
        } finally {
            s.close();
        }
    }

    // A request that never left is not counted against the rate limit, and is made again.
    @Test public void aKeyRequestThatFailedIsMadeAgain() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            s.viewer.keyRequestFails = true;
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            created(video, surface());
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            FakeCodec first = videos.codecs.await(1);
            await(() -> first.fed.size() == 1, "keyframe fed");
            first.error();
            await(() -> s.viewer.keyRequests == 1, "the first request, refused");
            Thread.sleep(50);
            org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(1100));
            await(() -> s.viewer.keyRequests == 2, "asked again at once, not after a quiet time");
            // A keyframe ends the asking.
            s.viewer.keyRequestFails = false;
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            FakeCodec second = videos.codecs.await(2);
            await(() -> second.fed.size() == 1, "decoding goes on");
            org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(1100));
            Thread.sleep(100);
            assertEquals(2, s.viewer.keyRequests);
        } finally {
            s.close();
        }
    }

    // Two seconds of units nobody decoded: they all go, and decoding waits for a keyframe.
    @Test public void aFullQueueDropsUntilTheNextKeyframe() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            decoder.queue(key(sps(720, 1600)), true);
            for (int i = 0; i < VideoDecoder.MOST_UNITS + 10; i++) decoder.queue(DELTA, false);
            assertEquals(0, decoder.waiting());
            decoder.queue(DELTA, false);
            assertEquals("still waiting for a keyframe", 0, decoder.waiting());
            byte[] next = key(sps(720, 1600));
            decoder.queue(next, true);
            decoder.queue(DELTA, false);
            assertEquals(2, decoder.waiting());
            // A keyframe makes everything before it unnecessary.
            decoder.queue(next, true);
            assertEquals(1, decoder.waiting());
            decoder.attach(surface());
            FakeCodec codec = codecs.await(1);
            await(() -> codec.fed.size() == 1, "fed");
            Thread.sleep(30);
            assertEquals(1, codec.fed.size());
            assertArrayEquals(next, codec.fed.get(0));
        } finally {
            decoder.release();
        }
    }

    // An SPS is the sender's word for the size: one claiming more than any screen opens no decoder,
    // and input buffers are held to what the engine carries whatever it claims.
    @Test public void anSpsClaimingAHugePictureOpensNoDecoder() throws Exception {
        assertArrayEquals(new int[]{16384, 16384}, VideoDecoder.spsSize(sps(16384, 16384)));
        assertEquals(VideoDecoder.MOST_INPUT, VideoDecoder.inputSize(16384, 16384, 0));
        assertEquals(VideoDecoder.MOST_INPUT, VideoDecoder.inputSize(4096, 4096, 0));
        assertEquals(VideoDecoder.MOST_INPUT, VideoDecoder.inputSize(720, 1600, 64 << 20));
        assertEquals(720 * 1600 * 3 / 2, VideoDecoder.inputSize(720, 1600, 0));
        assertEquals(1 << 16, VideoDecoder.inputSize(16, 16, 0));
        assertTrue("room for the largest unit the engine carries (1 MiB)", VideoDecoder.MOST_INPUT >= 1 << 20);
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            decoder.attach(surface());
            decoder.queue(key(sps(16384, 16384)), true);
            decoder.queue(DELTA, false);
            Thread.sleep(50);
            assertTrue("nothing is configured", codecs.made.isEmpty());
            assertEquals("what follows waits for a keyframe", 0, decoder.waiting());
            decoder.queue(DELTA, false);
            assertEquals(0, decoder.waiting());
            decoder.queue(key(sps(4096, 2304)), true);
            FakeCodec codec = codecs.await(1);
            await(() -> codec.fed.size() == 1, "a picture as large as allowed decodes");
            assertEquals(4096, codec.format.getInteger(MediaFormat.KEY_WIDTH));
            assertEquals(VideoDecoder.MOST_INPUT, codec.format.getInteger(MediaFormat.KEY_MAX_INPUT_SIZE));
        } finally {
            decoder.release();
        }
    }

    // A few large units fill the queue long before 120 of them: the byte budget drops them too.
    @Test public void aQueueOverItsByteBudgetDropsUntilTheNextKeyframe() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            byte[] key = key(sps(720, 1600));
            byte[] big = new byte[1 << 20];
            big[3] = 1;
            big[4] = 0x41;
            decoder.queue(key, true);
            int fits = (VideoDecoder.MOST_BYTES - key.length) / big.length;
            for (int i = 0; i < fits; i++) decoder.queue(big, false);
            assertEquals(1 + fits, decoder.waiting());
            assertTrue("far fewer than the count allows", 1 + fits < VideoDecoder.MOST_UNITS);
            assertEquals(key.length + (long) fits * big.length, decoder.waitingBytes());
            decoder.queue(big, false);
            assertEquals("over the budget: all of it goes", 0, decoder.waiting());
            assertEquals(0, decoder.waitingBytes());
            decoder.queue(DELTA, false);
            assertEquals("and deltas wait for a keyframe", 0, decoder.waiting());
            decoder.queue(key, true);
            decoder.queue(DELTA, false);
            assertEquals(2, decoder.waiting());
            assertEquals(key.length + DELTA.length, decoder.waitingBytes());
            decoder.attach(surface());
            FakeCodec codec = codecs.await(1);
            await(() -> codec.fed.size() == 2, "fed");
            assertEquals("units fed leave the budget", 0, decoder.waitingBytes());
        } finally {
            decoder.release();
        }
    }

    // SurfaceHolder.Callback.surfaceDestroyed: nothing may draw into the surface after it returns.
    @Test public void detachingStopsTheCodecBeforeItReturns() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        codecs.stopMs = 60;
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        try {
            decoder.attach(surface());
            decoder.queue(key(sps(720, 1600)), true);
            FakeCodec first = codecs.await(1);
            await(() -> first.fed.size() == 1, "fed");
            long detached = System.nanoTime();
            decoder.attach(null);
            stopped(detached, first, "the codec stops before attach(null) returns");
            // The picture the codec had is gone: deltas wait for a keyframe, which waits for a surface.
            decoder.queue(DELTA, false);
            assertEquals(0, decoder.waiting());
            byte[] key = key(sps(720, 1600));
            decoder.queue(key, true);
            decoder.queue(DELTA, false);
            Thread.sleep(30);
            assertEquals(1, codecs.made.size());
            Surface again = surface();
            decoder.attach(again);
            FakeCodec second = codecs.await(2);
            await(() -> second.fed.size() == 2, "fed on the new surface");
            assertSame(again, second.surface);
            assertArrayEquals(key, second.fed.get(0));
            // A surface that is no longer valid is no surface.
            again.release();
            long gone = System.nanoTime();
            decoder.attach(again);
            stopped(gone, second, "a surface no longer valid stops the codec");
        } finally {
            decoder.release();
        }
    }

    @Test public void releaseIsFinalAndSafeInAnyOrder() throws Exception {
        FakeCodecs codecs = new FakeCodecs();
        VideoDecoder decoder = new VideoDecoder(codecs, (w, h) -> { });
        decoder.attach(surface());
        decoder.queue(key(sps(720, 1600)), true);
        FakeCodec codec = codecs.await(1);
        await(() -> codec.fed.size() == 1, "fed");
        Thread releaser = new Thread(decoder::release);
        releaser.start();
        decoder.release();
        releaser.join(2000);
        await(() -> codec.released, "released");
        codec.inputAgain(1);
        codec.output(2);
        codec.formatChanged(MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 10, 10));
        decoder.queue(key(sps(720, 1600)), true);
        decoder.attach(surface());
        decoder.attach(null);
        Thread.sleep(50);
        assertFalse("no codec call after release", codec.calledAfterRelease);
        assertEquals("no decoder after release", 1, codecs.made.size());
        assertEquals(0, decoder.waiting());
        // Released before it ever made a codec.
        VideoDecoder unused = new VideoDecoder(codecs, (w, h) -> { });
        unused.release();
        unused.queue(key(sps(720, 1600)), true);
        unused.attach(surface());
        Thread.sleep(30);
        assertEquals(1, codecs.made.size());
    }

    // ---- The viewer page ----------------------------------------------------

    @Test public void viewerShowsVideoSurfaceAfterKeyframe() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            assertEquals("this phone says what it decodes", "h264", s.callbacks.get().videoCodecs());
            ImageView screen = (ImageView) Pages.field(s.activity, "screen");
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            View waiting = (View) Pages.field(s.activity, "emptyScreen");
            assertEquals("no video before a keyframe", View.GONE, video.getVisibility());
            assertSame("the video sits in the picture's area", screen.getParent(), video.getParent());
            ViewGroup picture = (ViewGroup) screen.getParent();
            assertTrue("a still draws over the video", picture.indexOfChild(screen) > picture.indexOfChild(video));
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertEquals(View.VISIBLE, video.getVisibility());
            assertNotEquals(View.VISIBLE, screen.getVisibility());
            assertEquals(View.GONE, waiting.getVisibility());
            assertEquals("Viewing Sam", text(s.activity, "sessionStatus"));
            assertEquals(1, videos.made.size());
            // The screen went off: its notice shows over the video, which stays.
            frame(s.callbacks.get(), 72, 160);
            assertEquals(View.VISIBLE, screen.getVisibility());
            assertNotNull(screen.getDrawable());
            assertEquals("hiding the video would lose its surface", View.VISIBLE, video.getVisibility());
            // The next keyframe takes the notice away.
            s.callbacks.get().onVideo(DELTA, false);
            Pages.idle();
            assertEquals(View.VISIBLE, screen.getVisibility());
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertNotEquals(View.VISIBLE, screen.getVisibility());
            assertEquals("one decoder for the session", 1, videos.made.size());
        } finally {
            s.close();
        }
    }

    @Test public void tapUsesVideoSize() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created(video, surface());
            FakeCodec codec = videos.codecs.await(1);
            codec.formatChanged(MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 720, 1600));
            until(() -> frameWidth(s.activity) == 720, "the frame takes the video's size");
            assertEquals(1600, (int) Pages.field(s.activity, "frameH"));
            s.controls.get().onControl("{\"state\":\"allowed\"}");
            Pages.idle();
            Page page = new Page(s);
            View picture = (View) video.getParent();
            // The video keeps its shape inside the picture's area, centred, as FIT_CENTER shows a picture.
            assertTrue(video.getWidth() > 0 && video.getHeight() > 0);
            assertTrue(video.getWidth() <= picture.getWidth() && video.getHeight() <= picture.getHeight());
            assertTrue(video.getWidth() == picture.getWidth() || video.getHeight() == picture.getHeight());
            assertEquals(720.0 / 1600, (double) video.getWidth() / video.getHeight(), 0.01);
            assertEquals(picture.getWidth() / 2.0, video.getLeft() + video.getWidth() / 2.0, 1);
            assertEquals(picture.getHeight() / 2.0, video.getTop() + video.getHeight() / 2.0, 1);
            // A finger on the middle of the video, through the real page.
            assertArrayEquals(new int[]{360, 800}, page.tap(video, video.getWidth() / 2f, video.getHeight() / 2f));
            assertTrue(s.viewer.input.get(0), s.viewer.input.get(0).contains("\"action\":\"click\""));
            // Near two corners: through the video's own size, not the area's, whose shape differs.
            assertNotEquals("the area is not the video's shape", 720.0 / 1600, (double) picture.getWidth() / picture.getHeight(), 0.05);
            float perX = video.getWidth() / 720f, perY = video.getHeight() / 1600f;
            near(new int[]{12, 20}, page.tap(video, 12.5f * perX, 20.5f * perY));
            near(new int[]{700, 1580}, page.tap(video, 700.5f * perX, 1580.5f * perY));
            // Beside the video, in the picture's area: nothing.
            assertTrue("bars beside the video", video.getLeft() >= 4 || video.getTop() >= 4);
            if (video.getLeft() >= 4) assertNull(page.tap(picture, video.getLeft() / 2f, picture.getHeight() / 2f));
            else assertNull(page.tap(picture, picture.getWidth() / 2f, video.getTop() / 2f));
            assertEquals(3, s.viewer.input.size());
        } finally {
            s.close();
        }
    }

    // Live touch on the video, for a phone that takes it: through the video's own size,
    // which each event carries, never the picture area's.
    @Test public void liveTouchUsesVideoSize() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        mobile.SessionViewer viewer = new mobile.SessionViewer();
        viewer.inputs = "touch,nav";
        Session s = open(viewer, null);
        try {
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created(video, surface());
            videos.codecs.await(1).formatChanged(MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 720, 1600));
            until(() -> frameWidth(s.activity) == 720, "the frame takes the video's size");
            s.controls.get().onControl("{\"state\":\"allowed\"}");
            Pages.idle();
            Page page = new Page(s);
            page.layout();
            float perX = video.getWidth() / 720f, perY = video.getHeight() / 1600f;
            long now = android.os.SystemClock.uptimeMillis();
            for (int action : new int[]{MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP}) {
                MotionEvent e = MotionEvent.obtain(now, now, action, 700.5f * perX, 1580.5f * perY, 0);
                video.dispatchTouchEvent(e);
                e.recycle();
            }
            await(() -> s.viewer.input.size() == 2, "down and up sent");
            String[] actions = {"down", "up"};
            for (int i = 0; i < 2; i++) {
                org.json.JSONObject sent = new org.json.JSONObject(s.viewer.input.get(i));
                assertEquals(actions[i], sent.getString("action"));
                near(new int[]{700, 1580}, new int[]{sent.getInt("x"), sent.getInt("y")});
                assertEquals(720, sent.getInt("fw"));
                assertEquals(1600, sent.getInt("fh"));
            }
        } finally {
            s.close();
        }
    }

    // A still letterboxed in the picture's area maps taps through its own size; a keyframe
    // before the decoder has said the video's size sends none, rather than map them by the still's.
    @Test public void aKeyframeBeforeItsSizeSendsNoTaps() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            ImageView screen = (ImageView) Pages.field(s.activity, "screen");
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            s.controls.get().onControl("{\"state\":\"allowed\"}");
            Pages.idle();
            Page page = new Page(s);
            frame(s.callbacks.get(), 72, 160);
            page.layout();
            float fit = Math.min(screen.getWidth() / 72f, screen.getHeight() / 160f);
            float offX = (screen.getWidth() - 72 * fit) / 2, offY = (screen.getHeight() - 160 * fit) / 2;
            assertTrue("the still is letterboxed", offX >= 4 || offY >= 4);
            assertArrayEquals(new int[]{10, 20}, page.tap(screen, offX + 10.5f * fit, offY + 20.5f * fit));
            assertArrayEquals(new int[]{70, 150}, page.tap(screen, offX + 70.5f * fit, offY + 150.5f * fit));
            if (offX >= 4) assertNull("on a bar", page.tap(screen, offX / 2, screen.getHeight() / 2f));
            else assertNull("on a bar", page.tap(screen, screen.getWidth() / 2f, offY / 2));
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertEquals(View.VISIBLE, video.getVisibility());
            assertEquals("no size yet", 0, frameWidth(s.activity));
            assertNull(page.tap(video, video.getWidth() / 2f, video.getHeight() / 2f));
            assertEquals(2, s.viewer.input.size());
        } finally {
            s.close();
        }
    }

    // Each session starts from a fresh decoder; ending one, in any way, releases it.
    @Test public void eachSessionGetsAFreshDecoderAndEndingItReleasesIt() throws Exception {
        FakeVideos videos = new FakeVideos();
        videos.codecs.stopMs = 60;
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            ImageView screen = (ImageView) Pages.field(s.activity, "screen");
            mobile.ViewerCallbacks first = s.callbacks.get();
            first.onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created(video, surface());
            FakeCodec codec = videos.codecs.await(1);
            await(() -> codec.fed.size() == 1, "fed");
            // The connection goes and this host cannot be come back to: the page dials again.
            long lost = System.nanoTime();
            first.onClosed();
            Pages.idle();
            stopped(lost, codec, "the codec stops before its surface is hidden");
            assertEquals("its picture goes", View.GONE, video.getVisibility());
            assertEquals(View.VISIBLE, screen.getVisibility());
            assertEquals(0, frameWidth(s.activity));
            // A unit the old session still had is not shown and makes no decoder.
            first.onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertEquals(1, videos.made.size());
            assertEquals(View.GONE, video.getVisibility());
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(2));
            until(() -> s.callbacks.get() != first, "dialled again");
            until(() -> s.gate().current() != null, "connected again");
            mobile.ViewerCallbacks second = s.callbacks.get();
            second.onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertEquals("a fresh decoder", 2, videos.made.size());
            created(video, surface());
            FakeCodec next = videos.codecs.await(2);
            await(() -> next.fed.size() == 1, "the new session decodes");
            // End: released, and a late unit makes nothing.
            long ended = System.nanoTime();
            ((android.widget.Button) Pages.field(s.activity, "endViewing")).performClick();
            stopped(ended, next, "End stops the codec before its surface is hidden");
            second.onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertEquals(2, videos.made.size());
            assertEquals(View.GONE, video.getVisibility());
        } finally {
            s.close();
        }
    }

    // A connection that goes with a ticket keeps the last picture while the page comes back; the session that comes back decodes afresh.
    @Test public void comingBackKeepsTheLastPictureAndStartsAFreshDecoder() throws Exception {
        FakeVideos videos = new FakeVideos();
        videos.codecs.stopMs = 60;
        ViewerActivity.videos = videos;
        mobile.SessionViewer resumed = new mobile.SessionViewer() {{ ticket = "fixture-ticket-2"; }};
        AtomicReference<mobile.ViewerCallbacks> back = new AtomicReference<>();
        Session s = open(new mobile.SessionViewer() {{ ticket = "fixture-ticket"; }}, (peer, ticket, cb) -> { back.set(cb); return resumed; });
        boolean closed = false;
        try {
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            mobile.ViewerCallbacks first = s.callbacks.get();
            first.onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created(video, surface());
            FakeCodec codec = videos.codecs.await(1);
            long lost = System.nanoTime();
            first.onClosed();
            Pages.idle();
            stopped(lost, codec, "the codec lets go of the surface before the session that comes back can take it");
            until(() -> back.get() != null, "came back");
            until(() -> s.gate().current() == resumed, "the same session");
            assertEquals("the last picture stays while coming back", View.VISIBLE, video.getVisibility());
            // The screen there went off meanwhile: its notice comes first, and the old video goes from under it.
            ImageView screen = (ImageView) Pages.field(s.activity, "screen");
            frame(back.get(), 72, 160);
            assertEquals(View.GONE, video.getVisibility());
            assertEquals(View.VISIBLE, screen.getVisibility());
            back.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            assertEquals(View.VISIBLE, video.getVisibility());
            assertNotEquals(View.VISIBLE, screen.getVisibility());
            FakeCodec next = videos.codecs.await(2);
            await(() -> next.fed.size() == 1, "decoding again");
            assertEquals(2, videos.made.size());
            // Android makes the page again (a dark mode switch): the window goes, so the codec stops first.
            long destroyed = System.nanoTime();
            s.controller.pause().stop().destroy();
            closed = true;
            stopped(destroyed, next, "the window goes after the codec stops");
        } finally {
            if (!closed) s.close();
        }
    }

    @Test public void theSurfaceGoingStopsTheCodecAndDestroyReleasesIt() throws Exception {
        FakeVideos videos = new FakeVideos();
        videos.codecs.stopMs = 60;
        ViewerActivity.videos = videos;
        Session s = open();
        boolean closed = false;
        try {
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created(video, surface());
            FakeCodec codec = videos.codecs.await(1);
            await(() -> codec.fed.size() == 1, "fed");
            long destroyed = System.nanoTime();
            for (SurfaceHolder.Callback c : Shadows.shadowOf(video).getFakeSurfaceHolder().getCallbacks()) c.surfaceDestroyed(video.getHolder());
            stopped(destroyed, codec, "stopped before surfaceDestroyed returns");
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created(video, surface());
            FakeCodec again = videos.codecs.await(2);
            await(() -> again.fed.size() == 1, "the same session decodes on the new surface");
            assertEquals("the same decoder", 1, videos.made.size());
            s.activity.finish();
            long closing = System.nanoTime();
            s.controller.pause().stop().destroy();
            closed = true;
            stopped(closing, again, "onDestroy stops the codec before the window goes");
        } finally {
            if (!closed) s.close();
        }
    }

    // A phone that cannot decode this device's video: the third time in a session, that device is marked, and
    // only its next connection asks for pictures. The live connection is neither abandoned nor reconnected
    // (nothing would close what abandon() returned). Failures that are not the stream's (a surface going) do not count.
    @Test public void videoThisPhoneCannotShowIsLeftAloneAndTheNextConnectionAsksForPictures() throws Exception {
        FakeVideos videos = new FakeVideos();
        videos.codecs.refuse = true;
        ViewerActivity.videos = videos;
        mobile.SessionViewer resumed = new mobile.SessionViewer() {{ ticket = "fixture-ticket-2"; }};
        AtomicReference<mobile.ViewerCallbacks> back = new AtomicReference<>();
        mobile.SessionViewer live = new mobile.SessionViewer() {{ ticket = "fixture-ticket"; }};
        Session s = open(live, (peer, ticket, cb) -> { back.set(cb); return resumed; });
        boolean closed = false;
        try {
            mobile.ViewerCallbacks first = s.callbacks.get();
            assertEquals("h264", first.videoCodecs());
            SurfaceView video = (SurfaceView) Pages.field(s.activity, "video");
            created(video, surface());
            for (int i = 1; i < ViewerActivity.VIDEO_FAILURES; i++) {
                first.onVideo(key(sps(720, 1600)), true);
                FakeCodec refused = videos.codecs.await(i);
                await(() -> refused.released, "refused " + refused);
            }
            // A surface going is not the stream's failure.
            for (SurfaceHolder.Callback c : Shadows.shadowOf(video).getFakeSurfaceHolder().getCallbacks()) c.surfaceDestroyed(video.getHolder());
            created(video, surface());
            Pages.idle();
            assertTrue("marked before the decoder had failed enough", ViewerActivity.picturesOnly.isEmpty());
            assertEquals("h264", first.videoCodecs());
            first.onVideo(key(sps(720, 1600)), true);
            until(() -> ViewerActivity.picturesOnly.contains("100.64.0.2"), "marked for pictures");
            Pages.idle();
            Thread.sleep(100);
            Pages.idle();
            assertNull("reconnected on its own", back.get());
            assertSame("the live connection was abandoned", live, s.gate().current());
            s.close();
            closed = true;
            Session next = open();
            try {
                assertEquals("the next connection offers no video", "", next.callbacks.get().videoCodecs());
            } finally {
                next.close();
            }
        } finally {
            if (!closed) s.close();
        }
    }

    // The count of failures is a session's own: two in one session and two in the session it comes back to
    // are not four.
    @Test public void videoFailuresStartAgainAtZeroInANewSession() throws Exception {
        FakeVideos videos = new FakeVideos();
        videos.codecs.refuse = true;
        ViewerActivity.videos = videos;
        mobile.SessionViewer resumed = new mobile.SessionViewer() {{ ticket = "fixture-ticket-2"; }};
        AtomicReference<mobile.ViewerCallbacks> back = new AtomicReference<>();
        Session s = open(new mobile.SessionViewer() {{ ticket = "fixture-ticket"; }}, (peer, ticket, cb) -> { back.set(cb); return resumed; });
        try {
            mobile.ViewerCallbacks first = s.callbacks.get();
            created((SurfaceView) Pages.field(s.activity, "video"), surface());
            int codecs = 0;
            for (int i = 1; i < ViewerActivity.VIDEO_FAILURES; i++) {
                first.onVideo(key(sps(720, 1600)), true);
                FakeCodec refused = videos.codecs.await(++codecs);
                await(() -> refused.released, "refused " + refused);
            }
            assertEquals(ViewerActivity.VIDEO_FAILURES - 1, Pages.field(s.activity, "videoFailures"));
            first.onClosed();
            until(() -> back.get() != null, "came back");
            until(() -> s.gate().current() == resumed, "the same session");
            mobile.ViewerCallbacks second = back.get();
            for (int i = 1; i < ViewerActivity.VIDEO_FAILURES; i++) {
                second.onVideo(key(sps(720, 1600)), true);
                FakeCodec refused = videos.codecs.await(++codecs);
                await(() -> refused.released, "refused " + refused);
                if (i == 1) assertEquals("a new session's count starts at 0, then this one failure", 1, Pages.field(s.activity, "videoFailures"));
            }
            assertEquals(ViewerActivity.VIDEO_FAILURES - 1, Pages.field(s.activity, "videoFailures"));
            assertTrue("failures of two sessions were added up", ViewerActivity.picturesOnly.isEmpty());
        } finally {
            s.close();
        }
    }

    // Video units count as pictures arriving: steady units read Good, a stall reads Slow.
    @Test public void videoArrivingReadsGood() throws Exception {
        FakeVideos videos = new FakeVideos();
        ViewerActivity.videos = videos;
        Session s = open();
        try {
            android.widget.TextView quality = (android.widget.TextView) Pages.field(s.activity, "quality");
            s.callbacks.get().onVideo(key(sps(720, 1600)), true);
            Pages.idle();
            created((SurfaceView) Pages.field(s.activity, "video"), surface());
            videos.codecs.await(1).formatChanged(MediaFormat.createVideoFormat(MediaFormat.MIMETYPE_VIDEO_AVC, 720, 1600));
            until(() -> frameWidth(s.activity) == 720, "sized");
            for (int i = 0; i < 30; i++) {
                s.callbacks.get().onVideo(DELTA, false);
                Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(200));
            }
            assertEquals("Good", quality.getText().toString());
            Shadows.shadowOf(android.os.Looper.getMainLooper()).idleFor(java.time.Duration.ofSeconds(6));
            assertEquals("Slow", quality.getText().toString());
        } finally {
            s.close();
        }
    }

    // ---- Fixtures -----------------------------------------------------------

    private static void near(int[] expected, int[] got) {
        assertNotNull("nothing was sent", got);
        assertTrue(Arrays.toString(expected) + " vs " + Arrays.toString(got),
                Math.abs(expected[0] - got[0]) <= 1 && Math.abs(expected[1] - got[1]) <= 1);
    }

    /** The viewer page laid out at a phone's size, tapped through its real root and scrolling page. */
    private static final class Page {
        final ViewGroup root;
        final android.widget.ScrollView viewport;
        final mobile.SessionViewer viewer;

        Page(Session s) {
            root = (ViewGroup) ((ViewGroup) s.activity.findViewById(android.R.id.content)).getChildAt(0);
            viewer = s.viewer;
            layout();
            android.widget.ScrollView found = null;
            for (int i = 0; i < root.getChildCount(); i++) if (root.getChildAt(i) instanceof android.widget.ScrollView) found = (android.widget.ScrollView) root.getChildAt(i);
            viewport = found;
        }

        void layout() {
            root.measure(View.MeasureSpec.makeMeasureSpec(390, View.MeasureSpec.EXACTLY), View.MeasureSpec.makeMeasureSpec(640, View.MeasureSpec.EXACTLY));
            root.layout(0, 0, 390, 640);
        }

        /** Taps this point of the view (its own coordinates), scrolled into sight first: the {x, y} sent, or null. */
        int[] tap(View v, float x, float y) throws Exception {
            layout();
            android.graphics.Rect bounds = new android.graphics.Rect();
            v.getDrawingRect(bounds);
            root.offsetDescendantRectToMyCoords(v, bounds);
            viewport.scrollBy(0, Math.round(bounds.top + y - (viewport.getTop() + viewport.getHeight() / 2f)));
            Pages.idle();
            v.getDrawingRect(bounds);
            root.offsetDescendantRectToMyCoords(v, bounds);
            float rx = bounds.left + x, ry = bounds.top + y;
            assertTrue("the point is on the page", ry > viewport.getTop() && ry < viewport.getBottom());
            int before = viewer.input.size();
            long now = android.os.SystemClock.uptimeMillis();
            for (int action : new int[]{MotionEvent.ACTION_DOWN, MotionEvent.ACTION_UP}) {
                MotionEvent e = MotionEvent.obtain(now, now + 10, action, rx, ry, 0);
                root.dispatchTouchEvent(e);
                e.recycle();
            }
            long end = System.nanoTime() + TimeUnit.MILLISECONDS.toNanos(500);
            while (viewer.input.size() == before && System.nanoTime() < end) Thread.sleep(1);
            if (viewer.input.size() == before) return null;
            org.json.JSONObject sent = new org.json.JSONObject(viewer.input.get(before));
            return new int[]{sent.getInt("x"), sent.getInt("y")};
        }
    }

    private interface Resume { mobile.SessionViewer resume(String peer, String ticket, mobile.ViewerCallbacks cb) throws Exception; }

    private static final class Session {
        ActivityController<ViewerActivity> controller;
        ViewerActivity activity;
        mobile.SessionViewer viewer;
        final AtomicReference<mobile.ViewerCallbacks> callbacks = new AtomicReference<>();
        final AtomicReference<mobile.ControlCallbacks> controls = new AtomicReference<>();
        @SuppressWarnings("unchecked") ViewerGate<mobile.SessionViewer> gate() {
            try { return (ViewerGate<mobile.SessionViewer>) Pages.field(activity, "viewers"); } catch (Exception e) { throw new AssertionError(e); }
        }
        void close() {
            activity.finish();
            controller.pause().stop().destroy();
            MnetVpnService.node = null;
        }
    }

    private static Session open() throws Exception {
        return open(new mobile.SessionViewer(), null);
    }

    private static Session open(mobile.SessionViewer viewer, Resume resume) throws Exception {
        Session s = new Session();
        s.viewer = viewer;
        MnetVpnService.node = new mobile.Node() {
            @Override public mobile.SessionViewer connectSessionWithControl(String peer, mobile.ViewerCallbacks cb, mobile.ControlCallbacks control) {
                s.controls.set(control);
                s.callbacks.set(cb);
                return viewer;
            }
            @Override public mobile.SessionViewer resumeSession(String peer, String ticket, mobile.ViewerCallbacks cb, mobile.ControlCallbacks control) throws Exception {
                if (resume == null) return super.resumeSession(peer, ticket, cb, control);
                s.controls.set(control);
                mobile.SessionViewer v = resume.resume(peer, ticket, cb);
                s.callbacks.set(cb);
                return v;
            }
        };
        s.controller = Robolectric.buildActivity(ViewerActivity.class, new Intent().putExtra("peer_ip", "100.64.0.2")
                .putExtra(ViewerActivity.EXTRA_OWNER, "Sam")).setup();
        s.activity = s.controller.get();
        until(() -> s.gate().current() == viewer, "connected");
        return s;
    }

    private static void created(SurfaceView view, Surface surface) {
        SurfaceHolder holder = new Holder(surface);
        for (SurfaceHolder.Callback c : Shadows.shadowOf(view).getFakeSurfaceHolder().getCallbacks()) c.surfaceCreated(holder);
    }

    private static int frameWidth(ViewerActivity a) {
        try { return (int) Pages.field(a, "frameW"); } catch (Exception e) { throw new AssertionError(e); }
    }

    private static String text(ViewerActivity a, String name) throws Exception {
        return ((android.widget.TextView) Pages.field(a, name)).getText().toString();
    }

    private static void frame(mobile.ViewerCallbacks callbacks, int width, int height) {
        android.graphics.Bitmap bitmap = android.graphics.Bitmap.createBitmap(width, height, android.graphics.Bitmap.Config.ARGB_8888);
        ByteArrayOutputStream encoded = new ByteArrayOutputStream();
        bitmap.compress(android.graphics.Bitmap.CompressFormat.JPEG, 80, encoded);
        bitmap.recycle();
        callbacks.onFrame(encoded.toByteArray());
        Pages.idle();
    }

    // Waits on the main looper too: the page posts there.
    private static void until(BooleanSupplier done, String what) throws Exception {
        long end = System.nanoTime() + TimeUnit.SECONDS.toNanos(5);
        while (!done.getAsBoolean() && System.nanoTime() < end) {
            Pages.idle();
            Thread.sleep(2);
        }
        assertTrue("timed out: " + what, done.getAsBoolean());
    }

    // The decoder's own thread, without touching the main looper.
    private static void await(BooleanSupplier done, String what) throws Exception {
        long end = System.nanoTime() + TimeUnit.SECONDS.toNanos(5);
        while (!done.getAsBoolean() && System.nanoTime() < end) Thread.sleep(2);
        assertTrue("timed out: " + what, done.getAsBoolean());
    }

    // A surface going waits for the codec to stop on the decoder's thread, but only up to
    // DETACH_WAIT_MS: on a busy machine that thread can take longer. The codec has stopped, or the
    // wait since `since` ran its whole bound; either way it stops.
    private static void stopped(long since, FakeCodec codec, String what) throws Exception {
        if (!codec.released) {
            long waited = (System.nanoTime() - since) / 1_000_000;
            assertTrue(what + ": returned after " + waited + " ms without waiting for the codec", waited >= VideoDecoder.DETACH_WAIT_MS);
        }
        await(() -> codec.released, what);
    }

    // Kept for the test: a reader nobody holds is collected, and its surface released with it.
    private static final List<android.media.ImageReader> readers = new CopyOnWriteArrayList<>();

    private static Surface surface() {
        android.media.ImageReader reader = android.media.ImageReader.newInstance(16, 16, android.graphics.PixelFormat.RGBA_8888, 2);
        readers.add(reader);
        return reader.getSurface();
    }

    private static MediaCodecInfo avc(String name, boolean encoder) {
        MediaFormat format = new MediaFormat();
        format.setString(MediaFormat.KEY_MIME, MediaFormat.MIMETYPE_VIDEO_AVC);
        MediaCodecInfo.CodecCapabilities caps = MediaCodecInfoBuilder.CodecCapabilitiesBuilder.newBuilder()
                .setMediaFormat(format).setIsEncoder(encoder)
                .setProfileLevels(new MediaCodecInfo.CodecProfileLevel[0])
                .setColorFormats(new int[]{MediaCodecInfo.CodecCapabilities.COLOR_FormatSurface}).build();
        return MediaCodecInfoBuilder.newBuilder().setName(name).setIsEncoder(encoder).setCapabilities(caps).build();
    }

    private static byte[] start(byte[] nal) { return join(new byte[]{0, 0, 0, 1}, nal); }

    private static byte[] join(byte[]... parts) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (byte[] p : parts) out.write(p, 0, p.length);
        return out.toByteArray();
    }

    /** A keyframe as the sharing phone sends it: SPS and PPS in front of the slice. */
    private static byte[] key(byte[] sps) { return join(start(sps), start(PPS), new byte[]{0, 0, 1}, SLICE); }

    /** A Baseline SPS for this size, in 16s. */
    static byte[] sps(int w, int h) {
        Bits b = new Bits();
        b.u(8, 0x67).u(8, 66).u(8, 0xC0).u(8, 40).ue(0).ue(0).ue(2).ue(1).u(1, 0);
        b.ue(w / 16 - 1).ue(h / 16 - 1).u(1, 1).u(1, 1).u(1, 0).u(1, 0);
        return b.nal();
    }

    private static byte[] bytes(ByteBuffer b) {
        ByteBuffer d = b.duplicate();
        byte[] out = new byte[d.remaining()];
        d.get(out);
        return out;
    }

    /** Writes H.264 bits: fixed fields, Exp-Golomb codes, then the stop bit and the escapes. */
    static final class Bits {
        private final List<Boolean> bits = new ArrayList<>();
        Bits u(int n, int v) { for (int i = n - 1; i >= 0; i--) bits.add(((v >> i) & 1) == 1); return this; }
        Bits ue(int v) {
            int code = v + 1, len = 32 - Integer.numberOfLeadingZeros(code);
            for (int i = 1; i < len; i++) bits.add(false);
            return u(len, code);
        }
        Bits se(int v) { return ue(v > 0 ? 2 * v - 1 : -2 * v); }
        byte[] nal() {
            List<Boolean> all = new ArrayList<>(bits);
            all.add(true);
            while (all.size() % 8 != 0) all.add(false);
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            int zeros = 0;
            for (int i = 0; i < all.size(); i += 8) {
                int v = 0;
                for (int j = 0; j < 8; j++) v = v << 1 | (all.get(i + j) ? 1 : 0);
                if (zeros >= 2 && v <= 3) { out.write(3); zeros = 0; }
                out.write(v);
                zeros = v == 0 ? zeros + 1 : 0;
            }
            return out.toByteArray();
        }
    }

    private static final class Holder implements SurfaceHolder {
        private final Surface surface;
        Holder(Surface s) { surface = s; }
        @Override public Surface getSurface() { return surface; }
        @Override public void addCallback(Callback c) { }
        @Override public void removeCallback(Callback c) { }
        @Override public boolean isCreating() { return false; }
        @Override public void setType(int type) { }
        @Override public void setFixedSize(int w, int h) { }
        @Override public void setSizeFromLayout() { }
        @Override public void setFormat(int format) { }
        @Override public void setKeepScreenOn(boolean on) { }
        @Override public android.graphics.Canvas lockCanvas() { return null; }
        @Override public android.graphics.Canvas lockCanvas(android.graphics.Rect dirty) { return null; }
        @Override public void unlockCanvasAndPost(android.graphics.Canvas canvas) { }
        @Override public android.graphics.Rect getSurfaceFrame() { return new android.graphics.Rect(); }
    }

    static final class FakeVideos implements ViewerActivity.Videos {
        final FakeCodecs codecs = new FakeCodecs();
        final List<VideoDecoder> made = new CopyOnWriteArrayList<>();
        @Override public String codecs() { return "h264"; }
        @Override public VideoDecoder decoder(VideoDecoder.Listener listener) {
            VideoDecoder d = new VideoDecoder(codecs, listener);
            made.add(d);
            return d;
        }
    }

    static final class FakeCodecs implements VideoDecoder.Codecs {
        final List<FakeCodec> made = new CopyOnWriteArrayList<>();
        volatile boolean refuse;
        // How long stopping takes: long enough that a caller who does not wait for it sees it unfinished.
        volatile long stopMs;
        @Override public VideoDecoder.Codec create() {
            FakeCodec c = new FakeCodec();
            c.refuse = refuse;
            c.stopMs = stopMs;
            made.add(c);
            return c;
        }
        FakeCodec await(int count) throws Exception {
            VideoDecoderTest.await(() -> made.size() >= count, count + " codecs");
            return made.get(count - 1);
        }
    }

    /**
     * Like MediaCodec in its asynchronous mode: events come on the handler
     * given with the callback. Every input queued is free again at once.
     */
    static final class FakeCodec implements VideoDecoder.Codec {
        volatile VideoDecoder.Events events;
        volatile Handler handler;
        volatile MediaFormat format, output;
        volatile Surface surface;
        volatile boolean refuse, started, stopped, released, calledAfterRelease, failQueue;
        volatile long stopMs;
        // An input buffer used that this codec did not offer (another codec's, or one already queued).
        volatile boolean misused;
        private final java.util.Set<Integer> offered = ConcurrentHashMap.newKeySet();
        final List<byte[]> fed = new CopyOnWriteArrayList<>();
        final List<Integer> flags = new CopyOnWriteArrayList<>();
        final List<Long> times = new CopyOnWriteArrayList<>();
        final List<Integer> rendered = new CopyOnWriteArrayList<>(), dropped = new CopyOnWriteArrayList<>();
        private final Map<Integer, ByteBuffer> buffers = new ConcurrentHashMap<>();

        private void use() { if (released) calledAfterRelease = true; }

        void inputAgain(int index) {
            offered.add(index);
            handler.post(() -> events.onInputBufferAvailable(index));
        }
        void output(int index) {
            MediaCodec.BufferInfo info = new MediaCodec.BufferInfo();
            info.set(0, 100, 0, 0);
            handler.post(() -> events.onOutputBufferAvailable(index, info));
        }
        void formatChanged(MediaFormat f) { output = f; handler.post(() -> events.onOutputFormatChanged(f)); }
        void error() { handler.post(() -> events.onError(new IllegalStateException("decoder error"))); }

        @Override public void setCallback(VideoDecoder.Events e, Handler h) { use(); events = e; handler = h; }
        @Override public void configure(MediaFormat f, Surface s) {
            use();
            if (refuse) throw new IllegalArgumentException("unsupported");
            format = f;
            surface = s;
        }
        @Override public boolean lowLatency() { return false; }
        @Override public void start() {
            use();
            started = true;
            for (int i = 0; i < 2; i++) inputAgain(i);
        }
        @Override public ByteBuffer getInputBuffer(int index) {
            use();
            if (!offered.contains(index)) misused = true;
            return buffers.computeIfAbsent(index, i -> ByteBuffer.allocate(4096));
        }
        @Override public void queueInputBuffer(int index, int size, long timeUs, int flag) {
            use();
            if (!offered.remove(index)) misused = true;
            if (failQueue) throw new IllegalStateException("codec error");
            ByteBuffer b = buffers.get(index).duplicate();
            b.flip();
            byte[] data = new byte[size];
            b.get(data);
            fed.add(data);
            flags.add(flag);
            times.add(timeUs);
            inputAgain(index);
        }
        @Override public void releaseOutputBuffer(int index, boolean render) {
            use();
            (render ? rendered : dropped).add(index);
        }
        @Override public MediaFormat getOutputFormat() { use(); return output; }
        @Override public void stop() {
            use();
            if (stopMs > 0) {
                try { Thread.sleep(stopMs); } catch (InterruptedException e) { Thread.currentThread().interrupt(); }
            }
            stopped = true;
        }
        @Override public void release() { released = true; }
    }
}
