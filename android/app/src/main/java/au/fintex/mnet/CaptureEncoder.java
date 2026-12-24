package au.fintex.mnet;

import android.graphics.Bitmap;
import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;

// Copy only visible RGBA bytes. Image.Plane does not promise trailing padding
// after the last row. A duplicate preserves the caller's buffer cursor/limit.
final class CaptureEncoder {
    private CaptureEncoder() {}

    /** The longest side of a shared picture, in pixels. */
    static final int LONGEST = 1600;

    /**
     * The size a screen is shared at: its own size when it fits, otherwise
     * scaled to exactly LONGEST on the longer side. Both sides are rounded
     * down, so a point in the picture never maps outside the screen.
     */
    static int[] size(int width, int height) {
        int longest = Math.max(width, height);
        if (width <= 0 || height <= 0) throw new IllegalArgumentException("Screen size unavailable");
        if (longest <= LONGEST) return new int[]{width, height};
        int w = Math.max(1, (int) ((long) width * LONGEST / longest));
        // From the rounded width, which is what input is scaled by.
        int h = Math.max(1, (int) ((long) height * w / width));
        return new int[]{w, h};
    }

    /** The JPEG quality until the engine asks for another. */
    static final int DEFAULT_QUALITY = 70;

    /** A quality the engine asked for, held to what JPEG pictures can use. */
    static int quality(long asked) {
        return (int) Math.max(20, Math.min(90, asked));
    }

    static byte[] jpeg(ByteBuffer pixels, int width, int height, int pixelStride, int rowStride) {
        return jpeg(pixels, width, height, pixelStride, rowStride, DEFAULT_QUALITY);
    }

    static byte[] jpeg(ByteBuffer pixels, int width, int height, int pixelStride, int rowStride, int quality) {
        long rowBytes = (long) width * 4;
        long packedBytes = rowBytes * height;
        long required = (long) rowStride * (height - 1) + rowBytes;
        if (width <= 0 || height <= 0 || pixelStride != 4 || rowStride < rowBytes
                || rowStride % 4 != 0 || packedBytes > Integer.MAX_VALUE
                || required > pixels.remaining()) {
            throw new IllegalArgumentException("Unsupported capture frame layout");
        }
        ByteBuffer source = pixels.duplicate();
        ByteBuffer packed;
        if (rowStride == rowBytes) {
            source.limit(source.position() + (int) packedBytes);
            packed = source;
        } else {
            packed = ByteBuffer.allocate((int) packedBytes);
            int start = source.position();
            for (int y = 0; y < height; y++) {
                int offset = (int) (start + (long) y * rowStride);
                source.limit(pixels.limit());
                source.position(offset);
                source.limit(offset + (int) rowBytes);
                packed.put(source);
            }
            packed.flip();
        }
        Bitmap frame = null;
        try {
            frame = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888);
            frame.copyPixelsFromBuffer(packed);
            ByteArrayOutputStream output = new ByteArrayOutputStream();
            if (!frame.compress(Bitmap.CompressFormat.JPEG, quality(quality), output)) {
                throw new IllegalStateException("Capture frame encoding failed");
            }
            return output.toByteArray();
        } finally {
            if (frame != null) frame.recycle();
        }
    }
}
