package au.fintex.mnet;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.IntentFilter;
import android.os.Build;

// Keep API26/33 entry points behind version checks. The legacy receiver uses
// the same signature-only permission, rather than becoming an exported input.
final class VpnPlatform {
    private VpnPlatform() {}

    static Notification.Builder notification(Context context, String channel, String label) {
        return notification(context, channel, label, false);
    }

    // An urgent notification may appear over the app in front, for a person
    // who is waiting on an answer. Everything else stays quiet.
    static Notification.Builder notification(Context context, String channel, String label, boolean urgent) {
        if (Build.VERSION.SDK_INT >= 26) {
            NotificationManager manager = context.getSystemService(NotificationManager.class);
            NotificationChannel known = manager.getNotificationChannel(channel);
            // Android keeps the name a channel was first given. Creating it again
            // changes only that name, and never the importance the person chose.
            if (known == null || !label.contentEquals(known.getName())) {
                manager.createNotificationChannel(new NotificationChannel(channel, label,
                        urgent ? NotificationManager.IMPORTANCE_HIGH : NotificationManager.IMPORTANCE_LOW));
            }
            return new Notification.Builder(context, channel);
        }
        Notification.Builder builder = new Notification.Builder(context)
                .setPriority(urgent ? Notification.PRIORITY_HIGH : Notification.PRIORITY_LOW);
        // Before channels, Android shows a notification over other apps only if it also alerts.
        if (urgent) builder.setDefaults(Notification.DEFAULT_ALL);
        return builder;
    }

    // Engine error text can quote a request address, and an address can carry
    // a credential in its query. Nothing shown or cached keeps one.
    static String withoutAddresses(String text) {
        return text == null ? null : text.replaceAll("[A-Za-z][A-Za-z0-9+.-]*://[^\\s\"']+", "[address withheld]");
    }

    // Android counts its own starts. A connection marked under an earlier count
    // ended with the phone. Zero means this phone does not say.
    static int bootCount(Context context) {
        return android.provider.Settings.Global.getInt(context.getContentResolver(),
                android.provider.Settings.Global.BOOT_COUNT, 0);
    }

    static void registerPrivateReceiver(Context context, BroadcastReceiver receiver, IntentFilter filter) {
        String permission = context.getPackageName() + ".permission.PRIVATE_STATUS";
        if (Build.VERSION.SDK_INT >= 33) {
            context.registerReceiver(receiver, filter, permission, null, Context.RECEIVER_NOT_EXPORTED);
        } else {
            context.registerReceiver(receiver, filter, permission, null);
        }
    }
}
