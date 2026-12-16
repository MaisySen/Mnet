package au.fintex.mnet;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;

/**
 * Whether the phone itself has a way to the internet, not counting Mnet's
 * own tunnel. Only the fact is read: never a network's name or address.
 */
final class Connection {
    private Connection() {}

    // Tests set this to pretend the phone is offline or online.
    static volatile Boolean forced;

    static boolean online(Context c) {
        Boolean f = forced;
        if (f != null) return f;
        try {
            ConnectivityManager cm = (ConnectivityManager) c.getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return true;
            Network[] all = cm.getAllNetworks();
            if (all == null) return true;
            for (Network n : all) {
                NetworkCapabilities caps = cm.getNetworkCapabilities(n);
                if (caps != null && caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                        && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return true;
            }
            // Robolectric and some older builds report networks without
            // capabilities: an active network that says it is connected counts.
            android.net.NetworkInfo active = cm.getActiveNetworkInfo();
            return active != null && active.isConnected() && active.getType() != ConnectivityManager.TYPE_VPN;
        } catch (RuntimeException unreadable) {
            // Not knowing is not offline: the page does not claim it.
            return true;
        }
    }

    /** Calls back on the main thread when the phone's own networks change. */
    static final class Watch extends ConnectivityManager.NetworkCallback {
        private final Runnable changed;
        private final android.os.Handler main = new android.os.Handler(android.os.Looper.getMainLooper());
        private boolean registered;

        Watch(Runnable changed) {
            this.changed = changed;
        }

        void start(Context c) {
            if (registered) return;
            try {
                ConnectivityManager cm = (ConnectivityManager) c.getSystemService(Context.CONNECTIVITY_SERVICE);
                if (cm == null) return;
                cm.registerNetworkCallback(new NetworkRequest.Builder()
                        .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                        .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).build(), this);
                registered = true;
            } catch (RuntimeException refused) {
                // The page still reads the state when it comes to the front.
            }
        }

        void stop(Context c) {
            if (!registered) return;
            registered = false;
            try {
                ((ConnectivityManager) c.getSystemService(Context.CONNECTIVITY_SERVICE)).unregisterNetworkCallback(this);
            } catch (RuntimeException gone) {
            }
        }

        private void post() {
            main.removeCallbacks(changed);
            main.post(changed);
        }

        @Override public void onAvailable(Network network) { post(); }
        @Override public void onLost(Network network) { post(); }
    }
}
