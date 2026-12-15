package au.fintex.mnet;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;

/**
 * An app update ends the running connection. Android tells only this app
 * that it was replaced, and allows it to start its connection again then,
 * so Mnet comes back without being opened. No permission is needed for it.
 * After a restart of the phone, Android's own Always-on VPN setting is the
 * way back; Mnet does not ask to start at boot.
 */
public class UpdateReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context context, Intent intent) {
        if (intent == null || !Intent.ACTION_MY_PACKAGE_REPLACED.equals(intent.getAction())) return;
        if (!shouldReconnect(context)) return;
        Intent start = new Intent(context, MnetVpnService.class);
        try {
            if (android.os.Build.VERSION.SDK_INT >= 26) context.startForegroundService(start);
            else context.startService(start);
        } catch (RuntimeException refused) {
            // The person opens Mnet and it connects from there.
        }
    }

    // On a network, allowed, not switched off and not removed: the same rule the home page uses.
    static boolean shouldReconnect(Context context) {
        SharedPreferences prefs = context.getSharedPreferences("mnet", Context.MODE_PRIVATE);
        if (prefs.getString("network", "").trim().isEmpty() || !prefs.getBoolean(MnetVpnService.JOINED_KEY, false)) return false;
        if (prefs.getBoolean(MultiesClient.OFF_KEY, false) || prefs.getBoolean(MultiesClient.REMOVED_KEY, false)) return false;
        if (!prefs.getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) return false;
        try {
            return android.net.VpnService.prepare(context) == null;
        } catch (RuntimeException unavailable) {
            return false;
        }
    }
}
