package au.fintex.mnet;

public final class DeviceNameTest {
    public static void main(String[] args) {
        // The same table as internal/daemon/node_name_test.go: the screen must
        // show the name the engine will join with.
        String[][] cases = {
            {"phone", "phone"},
            {"sm-s918b", "sm-s918b"},
            {"SM-S918B", "sm-s918b"},
            {"Android SDK built for x86_64", "android-sdk-built-for-x86-64"},
            {"Pixel 8 Pro", "pixel-8-pro"},
            {"Maisy's iPhone", "maisy-s-iphone"},
            {"studio.local", "studio-local"},
            {"build_host_01", "build-host-01"},
            {"  spaced  out  ", "spaced-out"},
            {"-edge-", "edge"},
            {"a", "a"},
            {"", "device"},
            {"...", "device"},
            {"फोन", "device"},
            {"a-very-long-workstation-name-that-goes-past-the-limit", "a-very-long-workstation-name-tha"},
            {"thirty-one-characters-then-dash-x", "thirty-one-characters-then-dash"},
        };
        java.util.regex.Pattern accepted = java.util.regex.Pattern.compile("^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$");
        for (String[] c : cases) {
            String got = DeviceName.fit(c[0]);
            if (!c[1].equals(got)) throw new AssertionError("fit(" + c[0] + ") = " + got + ", want " + c[1]);
            if (!accepted.matcher(got).matches()) throw new AssertionError("control plane refuses " + got);
            if (!got.equals(DeviceName.fit(got))) throw new AssertionError("fitting twice changed " + got);
        }
        if (!"device".equals(DeviceName.fit(null))) throw new AssertionError("null label");
        System.out.println("PASS device names fitted to the control plane's rule, " + cases.length + " labels; JVM only");
    }
}
