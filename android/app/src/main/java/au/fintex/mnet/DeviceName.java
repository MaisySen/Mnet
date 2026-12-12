package au.fintex.mnet;

/**
 * The form the control plane accepts for a device name: lowercase ASCII
 * letters, digits and dashes, starting and ending with a letter or digit, at
 * most 32 characters. The phone's model or the name its owner gave it is
 * fitted to that form so the screen shows the name the device will join
 * with. The Go engine applies the same rule (internal/daemon/node_name.go).
 */
final class DeviceName {
    private static final int MAX = 32;

    private DeviceName() {}

    static String fit(String label) {
        StringBuilder out = new StringBuilder();
        boolean dash = false;
        for (int i = 0; label != null && i < label.length(); i++) {
            char c = label.charAt(i);
            if (c >= 'A' && c <= 'Z') c = (char) (c + ('a' - 'A'));
            if (!((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'))) {
                // Any run of other characters becomes one dash between words.
                dash = out.length() > 0;
                continue;
            }
            if (dash) {
                out.append('-');
                dash = false;
            }
            out.append(c);
        }
        if (out.length() > MAX) out.setLength(MAX);
        while (out.length() > 0 && out.charAt(out.length() - 1) == '-') out.setLength(out.length() - 1);
        return out.length() == 0 ? "device" : out.toString();
    }
}
