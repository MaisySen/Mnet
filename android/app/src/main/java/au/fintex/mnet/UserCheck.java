package au.fintex.mnet;

import android.app.Activity;
import android.app.KeyguardManager;
import android.content.Context;
import android.content.Intent;

/**
 * Asks the person to confirm it is them, with Android's own fingerprint, face,
 * PIN, pattern or password screen, before Always allow is turned on, raised or
 * turned back on, and before a device that opens without asking is opened.
 *
 * Only Android's success callback records a confirmation (Verified), for the
 * page that asked. A page made again while the question was open is not
 * continued for: the person asks again. A phone with no screen lock cannot
 * confirm anyone, and the pages say so instead of asking.
 *
 * Android 11 and later: BiometricPrompt with a strong biometric or the screen
 * lock. Earlier: the screen lock confirmation, which offers the fingerprint
 * too where the phone has one.
 */
final class UserCheck {
    private UserCheck() {}

    static final String NO_LOCK = "This phone has no screen lock, so Mnet cannot check it is you. Set a PIN, pattern or password in Android Settings, then try again.";
    static final String NOT_CONFIRMED = "Not confirmed, so nothing changed";
    static final int REQUEST = 7301;

    interface Then { void confirmed(); }

    /** A test stands in for Android's screen. It must call confirmed only for a person who confirmed. */
    interface Prompt { void ask(Activity page, String why, Then then); }
    static volatile Prompt fake;

    // The one question open, and the page that asked it.
    private static Then waiting;
    private static Activity asker;
    private static android.os.CancellationSignal cancel;

    /** The phone has a PIN, pattern or password to confirm the person with. */
    static boolean canConfirm(Context c) {
        if (fake != null) return fakeSecure;
        KeyguardManager keyguard = (KeyguardManager) c.getSystemService(Context.KEYGUARD_SERVICE);
        return keyguard != null && keyguard.isDeviceSecure();
    }
    static volatile boolean fakeSecure = true;

    /** Asks, and runs then on the main thread only after a real confirmation. */
    static void ask(Activity page, String why, Then then) {
        if (!canConfirm(page)) return;
        forget();
        waiting = then;
        asker = page;
        if (fake != null) {
            fake.ask(page, why, () -> succeeded(page));
            return;
        }
        if (android.os.Build.VERSION.SDK_INT >= 30) {
            android.hardware.biometrics.BiometricPrompt prompt = new android.hardware.biometrics.BiometricPrompt.Builder(page)
                    .setTitle("Confirm it's you")
                    .setDescription(why)
                    .setAllowedAuthenticators(android.hardware.biometrics.BiometricManager.Authenticators.BIOMETRIC_STRONG
                            | android.hardware.biometrics.BiometricManager.Authenticators.DEVICE_CREDENTIAL)
                    .build();
            cancel = new android.os.CancellationSignal();
            prompt.authenticate(cancel, page.getMainExecutor(), new android.hardware.biometrics.BiometricPrompt.AuthenticationCallback() {
                @Override public void onAuthenticationSucceeded(android.hardware.biometrics.BiometricPrompt.AuthenticationResult result) {
                    succeeded(page);
                }
                @Override public void onAuthenticationError(int code, CharSequence message) {
                    if (asker != page) return; // the page closed it
                    forget();
                    HomeCards.toast(page, NOT_CONFIRMED);
                }
            });
            return;
        }
        KeyguardManager keyguard = (KeyguardManager) page.getSystemService(Context.KEYGUARD_SERVICE);
        Intent confirm = keyguard == null ? null : keyguard.createConfirmDeviceCredentialIntent("Confirm it's you", why);
        if (confirm == null) { forget(); return; }
        try {
            page.startActivityForResult(confirm, REQUEST);
        } catch (android.content.ActivityNotFoundException missing) {
            forget();
        }
    }

    /** The page's onActivityResult, for Android 10 and earlier. True when it was this question's answer. */
    static boolean onResult(Activity page, int request, int result) {
        if (request != REQUEST) return false;
        if (result == Activity.RESULT_OK) succeeded(page);
        else if (asker == page) { forget(); HomeCards.toast(page, NOT_CONFIRMED); }
        return true;
    }

    private static void succeeded(Activity page) {
        // Only for the page that asked, still alive: a page made again continues nothing.
        if (asker != page || waiting == null || page.isFinishing() || page.isDestroyed()) { forget(); return; }
        Then then = waiting;
        forget();
        Verified.succeeded(android.os.SystemClock.elapsedRealtime());
        then.confirmed();
    }

    /** The page is going: its question no longer leads anywhere. */
    static void closed(Activity page) {
        if (asker == page) {
            if (cancel != null) cancel.cancel();
            forget();
        }
    }

    private static void forget() {
        waiting = null;
        asker = null;
        cancel = null;
    }
}
