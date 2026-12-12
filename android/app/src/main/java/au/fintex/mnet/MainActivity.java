package au.fintex.mnet;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.graphics.Color;
import android.graphics.Typeface;
import android.net.VpnService;
import android.os.Bundle;
import android.view.Gravity;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

// MainActivity is the home page: it takes the join details, asks for VPN
// consent, and shows the live connection status pushed by MnetVpnService.
public class MainActivity extends Activity {

    private EditText server, network, authKey, name;
    private Button toggle, detailsAction, shareScreen, leave;
    private TextView detailsHeading;
    private TextView status, connectionTitle, connectionHint, technicalDetail;
    private String openedDetail;
    private LinearLayout batteryCard, batteryTop, batteryInDetails;
    private TextView batteryText;
    private Button batterySettings, batteryDismiss;
    private int batteryNote;
    private boolean batteryDismissed;
    private LinearLayout setupCard;
    private Button setupToggle, manualConnect;
    private LinearLayout invitePanel;
    private EditText inviteLink;
    private boolean inviteOpen;
    private LinearLayout detailsCard, devicesCard, deviceRows;
    private TextView devicesEmpty;
    private android.widget.ScrollView page;
    private boolean connected;
    private boolean alwaysOn;

    private final BroadcastReceiver statusReceiver = new BroadcastReceiver() {
        @Override
        public void onReceive(Context ctx, Intent intent) {
            String json = intent.getStringExtra(MnetVpnService.EXTRA_STATUS);
            // While leaving, the connection being stopped has nothing to say to the page.
            if (json != null && !LeaveNetwork.leaving()) {
                awaitingService = false;
                alwaysOn = intent.getBooleanExtra(MnetVpnService.EXTRA_ALWAYS_ON, false);
                render(json);
            }
        }
    };

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);

        LinearLayout root = AppUi.screen(this);
        page = (ScrollView) root.getParent();
        AppUi.text(root, "Mnet", 30, AppUi.INK, true);
        AppUi.text(root, "Your devices. Within reach.", 16, AppUi.MUTED, false);
        AppUi.gap(root, 24);

        LinearLayout connection = AppUi.card(root);
        AppUi.text(connection, "THIS DEVICE", 12, AppUi.ACCENT, true);
        AppUi.gap(connection, 8);
        connectionTitle = AppUi.text(connection, "Not connected", 25, AppUi.INK, true);
        connectionHint = AppUi.text(connection, JOIN_HINT, 15, AppUi.MUTED, false);
        // The connection changes by itself: it comes up, waits for approval, expires
        // or drops. A screen reader says the new state and what to do about it.
        connectionTitle.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        connectionHint.setAccessibilityLiveRegion(android.view.View.ACCESSIBILITY_LIVE_REGION_POLITE);
        // One field takes the whole invite. It opens when the person asks for it.
        invitePanel = AppUi.column(this);
        connection.addView(invitePanel, new LinearLayout.LayoutParams(-1, -2));
        invitePanel.setVisibility(android.view.View.GONE);
        inviteLink = field(invitePanel, "Invite link", R.string.invite_hint, R.id.invite_link);
        // The link carries a key: the keyboard is asked not to suggest or learn it.
        inviteLink.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_URI
                | android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        inviteLink.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_DONE
                | (android.os.Build.VERSION.SDK_INT >= 26 ? android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING : 0));
        // One line to type in, but what it shows wraps: the summary of a held invite
        // is read whole at any text size, not scrolled sideways.
        inviteLink.setHorizontallyScrolling(false);
        inviteLink.setMaxLines(4);
        inviteLink.setOnEditorActionListener((input, action, event) -> {
            if (action != android.view.inputmethod.EditorInfo.IME_ACTION_DONE) return false;
            continueWithInvite();
            return true;
        });
        clearErrorOnEdit(inviteLink);
        // What is in this field can be a one-time key. Android is not given it to
        // save: a rotation keeps it in memory (onRetainNonConfigurationInstance).
        inviteLink.setSaveEnabled(false);
        inviteLink.addTextChangedListener(new android.text.TextWatcher() {
            private boolean pasted;
            @Override public void beforeTextChanged(CharSequence text, int start, int count, int after) { }
            @Override public void onTextChanged(CharSequence text, int start, int before, int count) {
                // Nobody types this much in one edit. It was pasted with the keyboard.
                pasted = count >= PASTED_AT_ONCE;
            }
            @Override public void afterTextChanged(android.text.Editable text) {
                if (showingSummary) return;
                // The person changed what the field shows, so it no longer stands for the invite.
                heldInvite = null;
                if (!pasted) return;
                try {
                    hold(Invite.parse(text.toString()));
                } catch (IllegalArgumentException notAnInvite) {
                    // Left as typed. Continue says what is wrong with it.
                }
            }
        });
        Button paste = AppUi.button(invitePanel, "Paste", false);
        paste.setId(R.id.invite_paste_button);
        paste.setOnClickListener(v -> pasteInvite());
        Button next = AppUi.button(invitePanel, "Continue", true);
        next.setId(R.id.invite_continue_button);
        next.setOnClickListener(v -> continueWithInvite());
        toggle = AppUi.button(connection, "Join with an invite", true);
        toggle.setId(R.id.connect_button);
        toggle.setOnClickListener(v -> onToggle());
        detailsAction = AppUi.button(connection, "View connection details", false);
        detailsAction.setVisibility(android.view.View.GONE);
        detailsAction.setOnClickListener(v -> {
            // The engine's own wording is for support. It opens only on request.
            if (technicalDetail.getText().length() > 0) {
                technicalDetail.setVisibility(android.view.View.VISIBLE);
                openedDetail = technicalDetail.getText().toString();
            }
            // Asked for, so it is not a nag: what can end this connection unseen.
            if (!batteryRestricted()) showBatteryNote(BATTERY_NONE);
            else if (batteryNote == BATTERY_NONE && !batteryDismissed) showBatteryNote(BATTERY_DETAILS);
            boolean opening = detailsCard.getVisibility() != android.view.View.VISIBLE;
            detailsCard.setVisibility(android.view.View.VISIBLE);
            detailsHeading.requestFocus();
            Runnable reveal = () -> {
                android.graphics.Rect bounds = new android.graphics.Rect();
                detailsHeading.getDrawingRect(bounds);
                page.offsetDescendantRectToMyCoords(detailsHeading, bounds);
                page.scrollTo(0, Math.max(0, bounds.top - dp(16)));
            };
            if (!opening) {
                page.post(reveal);
                return;
            }
            // A card that was closed has no place on the page until the next
            // layout. Scroll to it once it has one.
            detailsCard.addOnLayoutChangeListener(new android.view.View.OnLayoutChangeListener() {
                @Override public void onLayoutChange(android.view.View card, int l, int t, int r, int b, int ol, int ot, int or, int ob) {
                    card.removeOnLayoutChangeListener(this);
                    page.post(reveal);
                }
            });
        });
        batteryTop = connection;
        batteryCard = AppUi.column(this);
        AppUi.gap(batteryCard, 14);
        batteryText = AppUi.text(batteryCard, "", 14, AppUi.INK, false);
        batterySettings = AppUi.button(batteryCard, "Open battery settings", false);
        batterySettings.setOnClickListener(v -> openBatterySettings());
        batteryDismiss = AppUi.button(batteryCard, "Not now", false);
        batteryDismiss.setOnClickListener(v -> {
            batteryDismissed = true;
            forgetInterruptedRun();
            showBatteryNote(BATTERY_NONE);
        });
        batteryCard.setVisibility(android.view.View.GONE);
        connection.addView(batteryCard);

        // Addresses, connection paths and the engine's wording are for
        // support. They wait under the status until the person asks for them.
        detailsCard = AppUi.card(root);
        ((LinearLayout.LayoutParams) detailsCard.getLayoutParams()).topMargin = dp(16);
        detailsCard.setVisibility(android.view.View.GONE);
        detailsHeading = AppUi.text(detailsCard, "Connection details", 18, AppUi.INK, true);
        detailsHeading.setFocusableInTouchMode(true);
        status = AppUi.text(detailsCard, NO_DETAILS, 14, AppUi.MUTED, false);
        status.setTextIsSelectable(true);
        technicalDetail = AppUi.text(detailsCard, "", 13, AppUi.MUTED, false);
        technicalDetail.setTextIsSelectable(true);
        technicalDetail.setVisibility(android.view.View.GONE);
        batteryInDetails = AppUi.column(this);
        detailsCard.addView(batteryInDetails, new LinearLayout.LayoutParams(-1, -2));
        Button hideDetails = AppUi.button(detailsCard, "Hide details", false);
        hideDetails.setOnClickListener(v -> {
            detailsCard.setVisibility(android.view.View.GONE);
            if (batteryNote == BATTERY_DETAILS) showBatteryNote(BATTERY_NONE);
            // The button that was under the finger or the screen reader is gone.
            // Put both back on the one that opens the details again.
            detailsAction.requestFocus();
            detailsAction.sendAccessibilityEvent(android.view.accessibility.AccessibilityEvent.TYPE_VIEW_FOCUSED);
        });
        // The way out of a network. It sits with the details, away from the
        // everyday buttons, and is there only while this device is on a network.
        leave = AppUi.button(detailsCard, "Leave this network", false);
        leave.setId(R.id.leave_network_button);
        leave.setVisibility(android.view.View.GONE);
        leave.setOnClickListener(v -> onLeave());

        // The other devices, once this one is connected. Tapping one replaces
        // typing its name or address.
        devicesCard = AppUi.card(root);
        ((LinearLayout.LayoutParams) devicesCard.getLayoutParams()).topMargin = dp(16);
        devicesCard.setVisibility(android.view.View.GONE);
        TextView devicesHeading = AppUi.text(devicesCard, "Devices on your network", 18, AppUi.INK, true);
        if (android.os.Build.VERSION.SDK_INT >= 28) devicesHeading.setAccessibilityHeading(true);
        devicesEmpty = AppUi.text(devicesCard, "No other devices yet. Add one from your network's dashboard.", 15, AppUi.MUTED, false);
        deviceRows = AppUi.column(this);
        devicesCard.addView(deviceRows, new LinearLayout.LayoutParams(-1, -2));
        Button viewBtn = AppUi.button(devicesCard, "Enter an address instead", false);
        viewBtn.setId(R.id.view_peer_button);
        viewBtn.setOnClickListener(v -> showPeerDialog(""));
        AppUi.gap(root, 14);

        // Sharing needs a network to share on, so it waits until this device is on one.
        shareScreen = AppUi.button(root, "Share this screen", false);
        shareScreen.setId(R.id.host_session_button);
        shareScreen.setOnClickListener(v -> startActivity(new Intent(this, HostingActivity.class)));

        // Typing a server, a network and a key by hand is for people who run
        // their own network. It waits behind one quiet button.
        setupToggle = AppUi.button(root, "Advanced: set up manually", false);
        setupCard = AppUi.card(root);
        ((LinearLayout.LayoutParams) setupCard.getLayoutParams()).topMargin = dp(10);
        setupCard.setVisibility(android.view.View.GONE);
        setupToggle.setOnClickListener(v -> setSetupOpen(setupCard.getVisibility() != android.view.View.VISIBLE));
        LinearLayout setupFields = setupCard;
        AppUi.text(setupFields, "Use the details from your network administrator.", 14, AppUi.MUTED, false);

        server = field(setupFields, "Control server URL", R.string.server_hint, R.id.server_url);
        server.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_URI);
        network = field(setupFields, "Network name", R.string.network_hint, R.id.network_name);
        authKey = field(setupFields, "Auth key (first time only)", R.string.authkey_hint, R.id.auth_key);
        authKey.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_PASSWORD);
        authKey.setTypeface(Typeface.create("sans-serif", Typeface.NORMAL));
        // A key is never written to the state Android saves. Rotation keeps it in memory.
        authKey.setSaveEnabled(false);
        name = field(setupFields, "This device name", R.string.name_hint, R.id.device_name);
        EditText[] orderedFields = {server, network, authKey, name};
        for (int i = 0; i < orderedFields.length; i++) {
            EditText input = orderedFields[i];
            input.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_NEXT);
            if (i + 1 < orderedFields.length) input.setNextFocusForwardId(orderedFields[i+1].getId());
        }
        // Keyboard Done finishes editing only. Connection still needs the
        // visible button and the existing disclosure and Android consent.
        name.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);
        name.setOnEditorActionListener((input, action, event) -> {
            if (action != android.view.inputmethod.EditorInfo.IME_ACTION_DONE) return false;
            android.view.inputmethod.InputMethodManager keyboard =
                    (android.view.inputmethod.InputMethodManager)getSystemService(INPUT_METHOD_SERVICE);
            if (keyboard != null) keyboard.hideSoftInputFromWindow(input.getWindowToken(), 0);
            input.clearFocus();
            return true;
        });
        if (android.os.Build.VERSION.SDK_INT >= 26) {
            authKey.setImeOptions(authKey.getImeOptions() |
                    android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        }

        SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
        server.setText(prefs.getString("server", getString(R.string.server_default)));
        network.setText(prefs.getString("network", ""));
        authKey.setText(prefs.getString("authkey", ""));
        name.setText(DeviceName.fit(prefs.getString("name", android.os.Build.MODEL)));
        // Details typed by hand change what the button at the top will do.
        android.text.TextWatcher detailsTyped = new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence text, int start, int count, int after) { }
            @Override public void onTextChanged(CharSequence text, int start, int before, int count) { }
            @Override public void afterTextChanged(android.text.Editable text) { refreshActions(); }
        };
        server.addTextChangedListener(detailsTyped);
        network.addTextChangedListener(detailsTyped);
        manualConnect = AppUi.button(setupFields, "Connect with these details", true);
        manualConnect.setOnClickListener(v -> onManualConnect());

        Button privacy = AppUi.button(root, "Privacy and support", false);
        privacy.setId(R.id.privacy_support_button);
        privacy.setOnClickListener(v -> showPrivacySupport());
        // Android restores the typed field text itself. Keep the form that holds
        // it open too, or a rotation mid-entry looks like the details were lost.
        if (saved != null && saved.getBoolean(STATE_SETUP_OPEN)) setSetupOpen(true);
        if (saved != null && saved.getBoolean(STATE_DETAILS_OPEN)) detailsCard.setVisibility(android.view.View.VISIBLE);
        inviteOpen = saved != null && saved.getBoolean(STATE_INVITE_OPEN);
        // Kept in memory across a rotation, a fold or a font-size change.
        Kept kept = (Kept) getLastNonConfigurationInstance();
        if (kept != null) {
            if (kept.held != null) hold(kept.held);
            else inviteLink.setText(kept.inviteText);
            if (kept.authKey != null) authKey.setText(kept.authKey);
            keptAsked = kept.asked;
        }
        refreshActions();
        // A page put back after rotation still holds the intent that first
        // opened it. Its link was asked about then, and is not asked about again.
        if (saved == null) openedLink = linkIn(getIntent());
        if (saved != null) {
            batteryDismissed = saved.getBoolean(STATE_BATTERY_DISMISSED);
            if (saved.getInt(STATE_BATTERY_NOTE) == BATTERY_DETAILS && batteryRestricted()) showBatteryNote(BATTERY_DETAILS);
        }
    }

    // One UI and other Android builds end a background app to save battery,
    // and the VPN goes with it. Mnet asks for no exemption. It reads whether
    // battery use is restricted, says what that can do, and shows the person
    // where the setting is. The choice stays theirs.
    private static final int BATTERY_NONE = 0, BATTERY_INTERRUPTED = 1, BATTERY_DETAILS = 2;
    private static final String STATE_BATTERY_NOTE = "battery_note", STATE_BATTERY_DISMISSED = "battery_dismissed";

    private boolean batteryRestricted() {
        android.os.PowerManager power = (android.os.PowerManager) getSystemService(POWER_SERVICE);
        return power != null && !power.isIgnoringBatteryOptimizations(getPackageName());
    }

    private static String batteryAdvice() {
        String steps = "To keep the connection running, open Mnet's battery settings and choose Unrestricted.";
        // One UI has a second list that overrides the choice above.
        if ("samsung".equalsIgnoreCase(android.os.Build.MANUFACTURER)) {
            steps += " On a Samsung phone, also open Settings, then Battery, then Background usage limits, and remove Mnet from Sleeping apps and Deep sleeping apps if it is listed.";
        }
        return steps;
    }

    private void showBatteryNote(int note) {
        batteryNote = note;
        if (note == BATTERY_NONE) {
            batteryCard.setVisibility(android.view.View.GONE);
            return;
        }
        // Beside what it explains: the connection at the top, or the details asked for.
        LinearLayout place = note == BATTERY_INTERRUPTED ? batteryTop : batteryInDetails;
        if (batteryCard.getParent() != place) {
            ((ViewGroup) batteryCard.getParent()).removeView(batteryCard);
            place.addView(batteryCard);
        }
        // Mnet cannot see why its process ended, so it does not say Android did it.
        batteryText.setText((note == BATTERY_INTERRUPTED
                ? "The last connection ended without being disconnected in Mnet. Android can close an app in the background to save battery, and battery use is restricted for Mnet on this phone. "
                : "Battery saving on this phone can stop Mnet in the background, which ends the connection. ")
                + batteryAdvice());
        batteryCard.setVisibility(android.view.View.VISIBLE);
    }

    private void forgetInterruptedRun() {
        SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
        if (prefs.contains(MnetVpnService.INTERRUPTED_KEY)) prefs.edit().remove(MnetVpnService.INTERRUPTED_KEY).apply();
    }

    private void openBatterySettings() {
        // Seen and acted on. It is not raised again for the same run.
        forgetInterruptedRun();
        Intent settings = new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                android.net.Uri.parse("package:" + getPackageName()));
        try {
            startActivity(settings);
        } catch (android.content.ActivityNotFoundException missing) {
            batteryText.setText("Mnet could not open that screen on this device. Open Android Settings, then Apps, then Mnet, then Battery.");
        }
    }

    // Runs each time the page comes to the front, including back from Settings.
    private void checkBattery() {
        SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
        if (!MnetVpnService.alive() && prefs.contains(MnetVpnService.RUN_MARK_KEY)) {
            // No run of this process holds the mark, so no stop of ours cleared it.
            // A mark from before a restart of the phone ended with the phone.
            int boot = VpnPlatform.bootCount(this);
            SharedPreferences.Editor edit = prefs.edit().remove(MnetVpnService.RUN_MARK_KEY);
            if (boot > 0 && prefs.getInt(MnetVpnService.RUN_MARK_KEY, 0) == boot) edit.putBoolean(MnetVpnService.INTERRUPTED_KEY, true);
            edit.apply();
        }
        if (!batteryRestricted()) {
            // Background use is allowed, so the cause lies elsewhere and there is nothing to advise.
            forgetInterruptedRun();
            showBatteryNote(BATTERY_NONE);
        } else if (prefs.getBoolean(MnetVpnService.INTERRUPTED_KEY, false)) {
            showBatteryNote(BATTERY_INTERRUPTED);
        }
    }

    private static final String STATE_SETUP_OPEN = "setup_open", STATE_INVITE_OPEN = "invite_open", STATE_DETAILS_OPEN = "details_open";
    private static final String STATE_DIALOG = "open_dialog";
    private static final String STATE_PEER_TEXT = "peer_text";
    private static final String DIALOG_PEER = "peer", DIALOG_PRIVACY = "privacy", DIALOG_DISCLOSURE = "disclosure";
    // The question before leaving a network, and a sentence about leaving that only needs OK.
    private static final String DIALOG_LEAVE = "leave", DIALOG_TOLD = "told", STATE_TOLD = "told_text";
    private String toldText;
    // The question about an invite, and the sentence that refuses a link that is not one.
    private static final String DIALOG_INVITE = "invite", DIALOG_REFUSED = "invite_refused";

    // What must outlive a rotation but must never be written to the state
    // Android saves to disk: an invite and its one-time key. After Android has
    // ended the app this is gone, and the person pastes the link again.
    private static final class Kept {
        Invite held, asked;
        String inviteText, authKey;
    }
    private Invite keptAsked;

    @Override
    public Object onRetainNonConfigurationInstance() {
        Kept kept = new Kept();
        kept.held = heldInvite;
        kept.inviteText = heldInvite == null ? inviteLink.getText().toString() : "";
        kept.authKey = authKey.getText().toString();
        if (openDialog != null && openDialog.isShowing() && DIALOG_INVITE.equals(openDialogKind)) kept.asked = askedInvite;
        return kept;
    }

    // The one dialog of this page that is open, if any. Rotation, a fold or a
    // font-size change recreates the page. The dialog in use is shown again.
    private android.app.AlertDialog openDialog;
    private String openDialogKind;
    private EditText peerInput;

    private void track(android.app.AlertDialog dialog, String kind) {
        openDialog = dialog;
        openDialogKind = kind;
        dialog.setOnDismissListener(closed -> {
            if (openDialog == dialog) { openDialog = null; openDialogKind = null; }
        });
    }

    @Override
    protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        out.putBoolean(STATE_SETUP_OPEN, setupCard.getVisibility() == android.view.View.VISIBLE);
        out.putBoolean(STATE_INVITE_OPEN, inviteOpen);
        out.putBoolean(STATE_DETAILS_OPEN, detailsCard.getVisibility() == android.view.View.VISIBLE);
        out.putInt(STATE_BATTERY_NOTE, batteryNote);
        out.putBoolean(STATE_BATTERY_DISMISSED, batteryDismissed);
        if (openDialog != null && openDialog.isShowing()) {
            out.putString(STATE_DIALOG, openDialogKind);
            if (DIALOG_PEER.equals(openDialogKind) && peerInput != null) out.putString(STATE_PEER_TEXT, peerInput.getText().toString());
            if (DIALOG_TOLD.equals(openDialogKind)) out.putString(STATE_TOLD, toldText);
        }
    }

    // After Android has put the typed setup details back into their fields.
    @Override
    protected void onRestoreInstanceState(Bundle saved) {
        super.onRestoreInstanceState(saved);
        String kind = saved.getString(STATE_DIALOG);
        if (DIALOG_PEER.equals(kind)) showPeerDialog(saved.getString(STATE_PEER_TEXT, ""));
        else if (DIALOG_PRIVACY.equals(kind)) showPrivacySupport();
        // Shown again for the person to answer. Never answered for them.
        else if (DIALOG_DISCLOSURE.equals(kind)) showVpnDisclosure();
        else if (DIALOG_REFUSED.equals(kind)) showInvite(null);
        // Asked again for the person to answer, unless the leave has begun or is over.
        else if (DIALOG_LEAVE.equals(kind)) { if (!LeaveNetwork.leaving() && !joinedNetwork().isEmpty()) showLeaveQuestion(); }
        else if (DIALOG_TOLD.equals(kind)) tell(saved.getString(STATE_TOLD, ""));
        // The invite itself is not in the saved state. Without it there is nothing to ask.
        else if (DIALOG_INVITE.equals(kind) && keptAsked != null) showInvite(keptAsked);
        keptAsked = null;
    }

    @Override
    protected void onDestroy() {
        // Closing with the page is not an answer, and a window must not outlive its page.
        if (openDialog != null) openDialog.dismiss();
        super.onDestroy();
    }

    private void setSetupOpen(boolean open) {
        setupCard.setVisibility(open ? android.view.View.VISIBLE : android.view.View.GONE);
        setupToggle.setText(open ? "Hide manual setup" : "Advanced: set up manually");
    }

    // The engine dials only an IPv4 address inside the private network's own
    // range, 100.64.0.0/10. Returns it in plain form, or null.
    static String networkAddress(String typed) {
        if (!typed.matches("[0-9]{1,3}(\\.[0-9]{1,3}){3}")) return null;
        String[] part = typed.split("\\.");
        int[] n = new int[4];
        for (int i = 0; i < 4; i++) {
            n[i] = Integer.parseInt(part[i]);
            if (n[i] > 255) return null;
        }
        if (n[0] != 100 || n[1] < 64 || n[1] > 127) return null;
        return n[0] + "." + n[1] + "." + n[2] + "." + n[3];
    }

    // Device names use lowercase letters, numbers and dashes (the server's rule).
    private static boolean deviceName(String typed) {
        return typed.matches("[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?");
    }

    // The address of the named device in the service's latest status, or null.
    private static String addressOfDevice(String name, String statusJson) {
        if (statusJson == null) return null;
        try {
            JSONArray peers = new JSONObject(statusJson).optJSONArray("peers");
            for (int i = 0; peers != null && i < peers.length(); i++) {
                JSONObject peer = peers.getJSONObject(i);
                if (name.equals(peer.optString("name"))) return networkAddress(peer.optString("ipv4"));
            }
        } catch (Exception unreadable) {
        }
        return null;
    }

    private void showPeerDialog(String typedBefore) {
        LinearLayout form = AppUi.column(this);
        int pad = dp(24); form.setPadding(pad, dp(8), pad, 0);
        AppUi.text(form, "Enter the other device's name or its Mnet address. It must be on your network and ready to share.", 15, AppUi.MUTED, false);
        EditText in = new EditText(this);
        in.setHint("Device name or Mnet address");
        in.setSingleLine(true);
        in.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_URI);
        in.setMinimumHeight(dp(52));
        AppUi.input(in);
        in.setText(typedBefore);
        in.setSelection(in.getText().length());
        peerInput = in;
        clearErrorOnEdit(in);
        form.addView(in);
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("View another device").setView(form)
                .setPositiveButton("Connect", null).setNegativeButton("Cancel", null).create();
        dialog.setOnShowListener(ignored -> dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            // Names are matched without regard to capitals, as people type them.
            String typed = in.getText().toString().trim();
            String name = typed.toLowerCase(java.util.Locale.ROOT);
            String address = networkAddress(typed);
            Intent view = new Intent(this, ViewerActivity.class);
            if (address == null && deviceName(name)) {
                view.putExtra("peer_name", name);
                address = addressOfDevice(name, MnetVpnService.lastStatus());
                if (address == null) {
                    in.setError("No device named \"" + typed + "\" is on your network right now. Check the name, or enter its address.");
                    return;
                }
            }
            if (address == null) {
                in.setError(typed.isEmpty() ? "Enter a device name or Mnet address"
                        : "Enter the device's Mnet address, such as 100.64.0.3, or its name. Mnet addresses start with 100.64 to 100.127.");
                return;
            }
            startActivity(view.putExtra("peer_ip", address));
            dialog.dismiss();
        }));
        track(dialog, DIALOG_PEER);
        dialog.show();
    }

    // One listed device: what the list says about it, and the views that say it.
    private static final class Device {
        final String name, address;
        final boolean online;
        android.view.View row;
        TextView state;
        Button view;

        Device(String name, String address, boolean online) {
            this.name = name;
            this.address = address;
            this.online = online;
        }

        // Two reports of the same device share a key, and so share a row.
        String key() { return name + '\n' + address; }
        boolean viewable() { return online && networkAddress(address) != null; }
    }

    private final java.util.Map<String, Device> listed = new java.util.HashMap<>();
    private String devicesShown;
    private long lastViewAt = Long.MIN_VALUE / 2;

    // The engine reports every second. A report that says what the list
    // already shows touches no view, so focus and a screen reader's place stay
    // where the person left them. A change touches only the rows it changes.
    private void showDevices(boolean up, JSONArray peers) {
        if (!up) {
            if (devicesCard.getVisibility() != android.view.View.GONE) devicesCard.setVisibility(android.view.View.GONE);
            return;
        }
        java.util.List<Device> wanted = new java.util.ArrayList<>();
        java.util.Set<String> seen = new java.util.HashSet<>();
        for (int i = 0; peers != null && i < peers.length(); i++) {
            JSONObject peer = peers.optJSONObject(i);
            if (peer == null) continue;
            // A name is what the person taps. Without one that follows the
            // server's rule there is nothing honest to show in a list.
            Device device = new Device(peer.optString("name"), peer.optString("ipv4"), peer.optBoolean("online"));
            if (deviceName(device.name) && seen.add(device.key())) wanted.add(device);
        }
        java.util.Collections.sort(wanted, (a, b) -> a.key().compareTo(b.key()));
        StringBuilder signature = new StringBuilder();
        for (Device device : wanted) signature.append(device.key()).append('\n').append(device.online).append('\n');
        if (!signature.toString().equals(devicesShown)) {
            devicesShown = signature.toString();
            for (java.util.Iterator<Device> old = listed.values().iterator(); old.hasNext();) {
                Device gone = old.next();
                if (seen.contains(gone.key())) continue;
                deviceRows.removeView(gone.row);
                old.remove();
            }
            // Both lists are in the same order, so a row that stays never moves.
            for (int i = 0; i < wanted.size(); i++) {
                Device now = wanted.get(i), shown = listed.get(now.key());
                if (shown == null) {
                    addDeviceRow(now, i);
                    listed.put(now.key(), now);
                } else if (shown.online != now.online) {
                    now.row = shown.row; now.state = shown.state; now.view = shown.view;
                    now.state.setText(now.online ? "Online" : "Offline");
                    now.view.setVisibility(now.viewable() ? android.view.View.VISIBLE : android.view.View.GONE);
                    listed.put(now.key(), now);
                }
            }
            devicesEmpty.setVisibility(wanted.isEmpty() ? android.view.View.VISIBLE : android.view.View.GONE);
        }
        if (devicesCard.getVisibility() != android.view.View.VISIBLE) devicesCard.setVisibility(android.view.View.VISIBLE);
    }

    private void addDeviceRow(Device device, int at) {
        LinearLayout row = AppUi.column(this);
        android.view.View line = new android.view.View(this);
        line.setBackgroundColor(AppUi.LINE);
        line.setImportantForAccessibility(android.view.View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams lineSize = new LinearLayout.LayoutParams(-1, dp(1));
        lineSize.topMargin = dp(12);
        row.addView(line, lineSize);
        // Beside the name where there is room. Under it on a narrow screen or
        // with large text, where a button beside it would squeeze the name.
        android.content.res.Configuration screen = getResources().getConfiguration();
        boolean beside = screen.screenWidthDp / Math.max(1f, screen.fontScale) >= 360;
        LinearLayout content = new LinearLayout(this);
        content.setOrientation(beside ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        content.setGravity(android.view.Gravity.CENTER_VERTICAL);
        // The button sits level with the middle of the name and its state. The
        // space above them is the row's own, so the taller of the two sets its height.
        content.setBaselineAligned(false);
        content.setPadding(0, dp(10), 0, 0);
        row.addView(content, new LinearLayout.LayoutParams(-1, -2));
        LinearLayout words = AppUi.column(this);
        LinearLayout.LayoutParams wordsSize = beside ? new LinearLayout.LayoutParams(0, -2, 1) : new LinearLayout.LayoutParams(-1, -2);
        content.addView(words, wordsSize);
        AppUi.text(words, device.name, 16, AppUi.INK, true);
        device.state = AppUi.text(words, device.online ? "Online" : "Offline", 14, AppUi.MUTED, false);
        device.view = AppUi.button(content, "View screen", false);
        device.view.setContentDescription("View the screen of " + device.name);
        if (beside) {
            LinearLayout.LayoutParams size = (LinearLayout.LayoutParams) device.view.getLayoutParams();
            size.width = -2;
            size.topMargin = 0;
            size.setMarginStart(dp(12));
        }
        device.view.setVisibility(device.viewable() ? android.view.View.VISIBLE : android.view.View.GONE);
        device.view.setOnClickListener(v -> {
            // The second tap of a double tap would open a second session.
            long now = android.os.SystemClock.uptimeMillis();
            if (now - lastViewAt < SWITCH_GUARD_MS) return;
            Device current = listed.get(device.key());
            if (current == null || !current.viewable()) return;
            lastViewAt = now;
            startActivity(new Intent(this, ViewerActivity.class)
                    .putExtra("peer_ip", networkAddress(current.address)).putExtra("peer_name", current.name));
        });
        device.row = row;
        deviceRows.addView(row, at, new LinearLayout.LayoutParams(-1, -2));
    }

    // Development notice, not a replacement for the final hosted policy.
    private void showPrivacySupport() {
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("Privacy and support")
                .setMessage("Mnet is operated by Fintex Australia Pty Ltd. Support/deletion: contact@fintex.au (monitored). Never email passwords or keys.\n\n" +
                        "Mnet saves this device's network membership and identity on this phone. The control service processes device/connection data. " +
                        "Google and Cloudflare STUN see your source IP address and port; upstream DNS sees queried names.\n\n" +
                        "Sharing and remote gestures require consent. Devices you share with may keep content. Disconnecting does not delete data.\n\n" +
                        "Read the policy for retention and manual-request limits. Opening email does not send or delete data.")
                .setNeutralButton("Privacy policy", (d, w) -> {
                    Intent policy = new Intent(Intent.ACTION_VIEW, android.net.Uri.parse("https://maisysen.github.io/Mnet/"));
                    try { startActivity(policy); }
                    catch (android.content.ActivityNotFoundException unavailable) {
                        android.widget.Toast.makeText(this, "Open https://maisysen.github.io/Mnet/ in a browser.", android.widget.Toast.LENGTH_LONG).show();
                    }
                })
                .setPositiveButton("Open email app", (d, w) -> {
                    Intent email = new Intent(Intent.ACTION_SENDTO, android.net.Uri.parse("mailto:contact@fintex.au"));
                    try { startActivity(email); }
                    catch (android.content.ActivityNotFoundException unavailable) {
                        android.widget.Toast.makeText(this, "No email app found. Contact contact@fintex.au.", android.widget.Toast.LENGTH_LONG).show();
                    }
                })
                .setNegativeButton("Close", null)
                .create();
        track(dialog, DIALOG_PRIVACY);
        dialog.show();
    }

    // Android clears an error only on hardware key events. A soft keyboard
    // would leave the complaint about the old text over the corrected one.
    private static void clearErrorOnEdit(EditText in) {
        in.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence text, int start, int count, int after) { }
            @Override public void onTextChanged(CharSequence text, int start, int before, int count) { }
            @Override public void afterTextChanged(android.text.Editable text) { if (in.getError() != null) in.setError(null); }
        });
    }

    private EditText field(LinearLayout root, String label, int hint, int id) {
        AppUi.gap(root, 16);
        TextView title = AppUi.text(root, label, 14, AppUi.INK, true);
        EditText e = new EditText(this);
        e.setHint(hint); e.setTextSize(16); e.setTextColor(AppUi.INK);
        e.setHintTextColor(AppUi.MUTED);
        e.setSingleLine(true); e.setMinimumHeight(dp(52));
        AppUi.input(e);
        root.addView(e, new LinearLayout.LayoutParams(-1, -2));
        // The label above the field stays its name for a screen reader once text is entered.
        e.setId(id);
        title.setLabelFor(id);
        return e;
    }

    // One button is Connect and then Disconnect. The second tap of a double tap
    // must not undo the first, and one tap asks Android for VPN permission once.
    private static final long SWITCH_GUARD_MS = 700;
    private long lastSwitchAt = Long.MIN_VALUE / 2;
    private boolean vpnPromptOpen;

    private boolean switchedJustNow() {
        return android.os.SystemClock.uptimeMillis() - lastSwitchAt < SWITCH_GUARD_MS;
    }

    private void onToggle() {
        if (LeaveNetwork.leaving()) return;
        if (connected) {
            if (alwaysOn) return;
            if (switchedJustNow()) return;
            lastSwitchAt = android.os.SystemClock.uptimeMillis();
            startService(new Intent(this, MnetVpnService.class).setAction("disconnect"));
            connected = false;
            refreshActions();
            connectionTitle.setText("Disconnecting");
            connectionHint.setText("Waiting for the network service to stop.");
            return;
        }
        if (!canConnect()) {
            // Nothing to connect to yet. An invite carries all of it.
            inviteOpen = true;
            refreshActions();
            inviteLink.requestFocus();
            return;
        }
        connect();
    }

    // A server and a network are all a connection needs to be tried.
    private boolean ready() {
        return !server.getText().toString().trim().isEmpty() && !network.getText().toString().trim().isEmpty();
    }

    // Saved when the server refused the invite or key of a device that has
    // never joined. Nothing saved is worth trying again then.
    private static final String NEEDS_INVITE_KEY = "needs_invite";

    private boolean joinedOnce() {
        return getSharedPreferences("mnet", MODE_PRIVATE).getBoolean(MnetVpnService.JOINED_KEY, false);
    }

    // The network this device is on, or nothing when it is on none. Details left
    // by a first join that never worked are not a network this device is on.
    private String joinedNetwork() {
        return joinedOnce() || connected ? getSharedPreferences("mnet", MODE_PRIVATE).getString("network", "").trim() : "";
    }

    // Whether the main button should offer Connect: there are details to
    // connect with, and they were not just refused for good.
    private boolean canConnect() {
        return ready() && (joinedOnce() || !getSharedPreferences("mnet", MODE_PRIVATE).getBoolean(NEEDS_INVITE_KEY, false));
    }

    private static final String JOIN_HINT = "Join with an invite to get started.", CONNECT_HINT = "Connect when you are ready.";

    private static void say(TextView view, String words) {
        if (!words.contentEquals(view.getText())) view.setText(words);
    }

    // One primary action at the top: Disconnect, Connect, Join with an invite,
    // or the Continue of the invite field once that is open.
    private void refreshActions() {
        boolean ready = canConnect();
        boolean asking = inviteOpen && !connected && !ready;
        invitePanel.setVisibility(asking ? android.view.View.VISIBLE : android.view.View.GONE);
        toggle.setVisibility(asking ? android.view.View.GONE : android.view.View.VISIBLE);
        say(toggle, connected ? "Disconnect" : ready ? "Connect" : "Join with an invite");
        boolean member = !joinedNetwork().isEmpty();
        int share = member ? android.view.View.VISIBLE : android.view.View.GONE;
        if (shareScreen.getVisibility() != share) shareScreen.setVisibility(share);
        if (leave.getVisibility() != share) leave.setVisibility(share);
        // A device on a network can always reach its details, where Leave this
        // network is, also before the connection has reported anything.
        if (member && detailsAction.getVisibility() != android.view.View.VISIBLE) detailsAction.setVisibility(android.view.View.VISIBLE);
        // The idle sentence follows the button. An explanation of a problem stays.
        String hint = connectionHint.getText().toString();
        if (!connected && (hint.equals(JOIN_HINT) || hint.equals(CONNECT_HINT))) say(connectionHint, ready ? CONNECT_HINT : JOIN_HINT);
    }

    // A clipboard longer than this is not a link, and is not poured into the page.
    private static final int PASTE_LIMIT = 600;

    // Runs only on a tap of Paste. The page never reads the clipboard by itself.
    private void pasteInvite() {
        CharSequence copied = null;
        try {
            android.content.ClipboardManager clipboard = (android.content.ClipboardManager) getSystemService(CLIPBOARD_SERVICE);
            android.content.ClipData clip = clipboard == null ? null : clipboard.getPrimaryClip();
            // Plain text only. A copied file or app shortcut is not opened to look inside.
            if (clip != null && clip.getItemCount() > 0) copied = clip.getItemAt(0).getText();
        } catch (RuntimeException unreadable) {
            // A device policy can refuse the clipboard. That is nothing to paste.
        }
        String text = copied == null ? "" : copied.toString().trim();
        if (text.isEmpty()) {
            inviteLink.setError("Nothing to paste. Copy the invite link first, then tap Paste.");
            inviteLink.requestFocus();
            return;
        }
        try {
            // An invite goes straight to its summary. The link is never put in the field.
            hold(Invite.parse(text));
        } catch (IllegalArgumentException refused) {
            inviteLink.setText(text.length() > PASTE_LIMIT ? text.substring(0, PASTE_LIMIT) : text);
            inviteLink.setSelection(0);
            inviteLink.setError(refused.getMessage());
            inviteLink.requestFocus();
        }
    }

    // An edit this long was pasted, not typed.
    private static final int PASTED_AT_ONCE = 16;

    // The invite the field stands for. The link carries a one-time key, so the
    // field shows what the invite is for and the invite stays in memory only.
    private Invite heldInvite;
    private boolean showingSummary;

    private void hold(Invite invite) {
        showingSummary = true;
        try {
            inviteLink.setText(invite.summary());
        } finally {
            showingSummary = false;
        }
        inviteLink.setSelection(0);
        heldInvite = invite;
    }

    // Reads what is in the invite field. Nothing is saved or started here.
    private void continueWithInvite() {
        Invite invite = heldInvite;
        if (invite == null) {
            try {
                invite = Invite.parse(inviteLink.getText().toString());
            } catch (IllegalArgumentException refused) {
                inviteLink.setError(refused.getMessage());
                inviteLink.requestFocus();
                return;
            }
            hold(invite);
        }
        showInvite(invite);
    }

    // The invite behind the open question, kept in memory to show it again after a rotation.
    private Invite askedInvite;

    // A link this page was opened with and has not asked about yet.
    private String openedLink;
    private boolean inFront;

    // Any app or web page can open this page with a link. Whatever it holds,
    // all it leads to is a question for the person.
    private static String linkIn(Intent intent) {
        if (intent == null || !Intent.ACTION_VIEW.equals(intent.getAction()) || intent.getData() == null) return null;
        // Reopened from Recents with the intent of a visit that is over.
        if ((intent.getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0) return null;
        return intent.getDataString();
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        openedLink = linkIn(intent);
        if (inFront) askAboutOpenedLink();
    }

    private void askAboutOpenedLink() {
        String link = openedLink;
        openedLink = null;
        if (link == null) return;
        Invite invite = null;
        try {
            invite = Invite.parse(link);
        } catch (IllegalArgumentException refused) {
            // Told below, without repeating what the link held.
        }
        showInvite(invite);
    }

    private String joinName() {
        return DeviceName.fit(name.getText().toString());
    }

    private static boolean sameServer(String saved, String invited) {
        return saved.trim().replaceAll("/+$", "").equalsIgnoreCase(invited);
    }

    // Asks about an invite. Reading one changes nothing: only the person's
    // answer does, and the key it carries is never put on screen.
    private void showInvite(Invite invite) {
        if (invite != null && LeaveNetwork.leaving()) {
            // Whether this device is on a network is changing right now.
            if (openDialog != null) openDialog.dismiss();
            tell("Mnet is leaving " + networkBeingLeft() + ". Open the invite again when that is done.");
            return;
        }
        SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
        String joined = joinedNetwork();
        android.app.AlertDialog.Builder ask = new android.app.AlertDialog.Builder(this);
        if (invite == null) {
            ask.setMessage(Invite.REFUSAL).setPositiveButton("OK", null);
        } else if (joined.isEmpty()) {
            ask.setTitle("Join " + invite.network + "?")
                    .setMessage("This link is for the network " + invite.network + " on " + invite.host() + ". "
                            + "This device will join as " + joinName() + ".\n\n"
                            + "Only continue if someone you trust sent you this link.")
                    .setPositiveButton("Join", (d, w) -> useInvite(invite))
                    .setNegativeButton("Not now", null);
        } else if (!joined.equals(invite.network) || !sameServer(prefs.getString("server", ""), invite.server)) {
            // The engine keeps one identity for one network. Nothing is written over it.
            ask.setMessage("This device is already on " + joined + ". A device can be on one network at a time. To move this one, tap "
                            + detailsAction.getText() + ", then Leave this network. After that, open the invite again.")
                    .setPositiveButton("OK", null);
        } else if (connected) {
            ask.setMessage("This device is already on " + joined + ".").setPositiveButton("OK", null);
        } else {
            // The same network again: a new invite is how a used or expired key is replaced.
            ask.setMessage("This device is already set up for " + joined + ".")
                    .setPositiveButton("Connect", (d, w) -> useInvite(invite))
                    .setNegativeButton("Not now", null);
        }
        android.app.AlertDialog dialog = ask.create();
        // One dialog at a time. A link that arrives over an open one takes its
        // place, which answers nothing for the person.
        if (openDialog != null) openDialog.dismiss();
        askedInvite = invite;
        track(dialog, invite == null ? DIALOG_REFUSED : DIALOG_INVITE);
        dialog.show();
    }

    // The person agreed. The details go where typed ones would, and the same
    // disclosure and Android prompt follow. They are saved only after those.
    private void useInvite(Invite invite) {
        if (connected || LeaveNetwork.leaving()) return;
        server.setText(invite.server);
        network.setText(invite.network);
        authKey.setText(invite.key);
        name.setText(joinName());
        inviteLink.setText("");
        inviteOpen = false;
        refreshActions();
        connect();
    }

    // The button at the foot of the manual form. It never disconnects.
    private void onManualConnect() {
        if (connected || LeaveNetwork.leaving()) return;
        if (!ready()) {
            showMissingDetail();
            return;
        }
        connect();
    }

    // Reveals the manual form at the detail it lacks, without saving or starting a service.
    private void showMissingDetail() {
        setSetupOpen(true);
        EditText missing = server.getText().toString().trim().isEmpty() ? server : network;
        missing.requestFocus();
        missing.setError(missing == server ? "Enter your control server URL" : "Enter your network name");
        page.post(() -> {
            android.graphics.Rect bounds = new android.graphics.Rect();
            missing.getDrawingRect(bounds);
            page.offsetDescendantRectToMyCoords(missing, bounds);
            page.scrollTo(0, Math.max(0, bounds.top - dp(72)));
        });
    }

    private static final String NO_DETAILS = "No active connection. Your connection details will appear here.";

    // The network a running leave is removing, for the sentences about it.
    private String networkBeingLeft() {
        String network = getSharedPreferences("mnet", MODE_PRIVATE).getString("network", "").trim();
        return network.isEmpty() ? "this network" : network;
    }

    // A sentence the person only needs to read. It comes back after a rotation.
    private void tell(String message) {
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setMessage(message).setPositiveButton("OK", null).create();
        toldText = message;
        track(dialog, DIALOG_TOLD);
        dialog.show();
    }

    // Leaving stops the connection first. Android Settings, not Mnet, stops an
    // always-on connection, so that has to be turned off there before.
    private boolean heldByAndroid() {
        return alwaysOn && connected;
    }

    private void onLeave() {
        if (LeaveNetwork.leaving() || joinedNetwork().isEmpty()) return;
        if (heldByAndroid()) {
            tell("Android Settings controls this always-on connection. Turn off Always-on VPN for Mnet in Android Settings, then tap Leave this network again.");
            return;
        }
        showLeaveQuestion();
    }

    // Asked once. Nothing is stopped or removed before the answer.
    private void showLeaveQuestion() {
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("Leave " + joinedNetwork() + "?")
                .setMessage("This phone will stop being part of it. To come back you will need a new invite.")
                .setPositiveButton("Leave", (d, w) -> startLeaving())
                .setNegativeButton("Cancel", null)
                .create();
        track(dialog, DIALOG_LEAVE);
        dialog.show();
    }

    private void startLeaving() {
        if (LeaveNetwork.leaving() || joinedNetwork().isEmpty()) return;
        // The connection can have become always-on while the question was open.
        if (heldByAndroid()) {
            onLeave();
            return;
        }
        if (!LeaveNetwork.start(this)) return;
        showLeaving();
    }

    // The page while a leave runs. Nothing on it can start or stop a connection.
    private void showLeaving() {
        say(connectionTitle, "Leaving...");
        say(connectionHint, "Removing this phone from " + networkBeingLeft() + ". This can take a few seconds.");
        toggle.setEnabled(false);
        leave.setEnabled(false);
        manualConnect.setEnabled(false);
    }

    // How a leave ended, on the main thread. Also for one that ended while this page was away.
    private void onLeaveEnded(int result) {
        toggle.setEnabled(true);
        leave.setEnabled(true);
        manualConnect.setEnabled(true);
        if (result == LeaveNetwork.LEFT) {
            showFirstRun();
            return;
        }
        // Nothing saved was changed. Show the connection as it is now.
        String network = networkBeingLeft();
        String latest = MnetVpnService.lastStatus();
        if (latest != null) {
            alwaysOn = MnetVpnService.lastAlwaysOn();
            render(latest);
        } else {
            connected = false;
            connectionTitle.setText("Not connected");
            connectionHint.setText(canConnect() ? CONNECT_HINT : JOIN_HINT);
            refreshActions();
        }
        tell(result == LeaveNetwork.NOT_STOPPED
                ? "Mnet could not stop the connection, so this phone has not left " + network + ". If Always-on VPN is on for Mnet in Android Settings, turn it off, then tap Leave this network again."
                : "Mnet could not finish leaving " + network + ", so this phone is still part of it. Tap Leave this network to try again.");
    }

    // The page of a phone that is on no network. The saved details are already
    // gone. What the page still shows of the network goes with them, including
    // anything Android put back into the fields after a rotation.
    private void showFirstRun() {
        connected = false;
        alwaysOn = false;
        awaitingService = false;
        server.setText(getString(R.string.server_default));
        network.setText("");
        authKey.setText("");
        name.setText(DeviceName.fit(android.os.Build.MODEL));
        for (EditText field : new EditText[]{server, network, authKey, name, inviteLink}) field.setError(null);
        inviteLink.setText("");
        inviteOpen = false;
        setSetupOpen(false);
        detailsCard.setVisibility(android.view.View.GONE);
        detailsAction.setVisibility(android.view.View.GONE);
        detailsAction.setText("View connection details");
        status.setText(NO_DETAILS);
        technicalDetail.setText("");
        technicalDetail.setVisibility(android.view.View.GONE);
        openedDetail = null;
        showDevices(false, null);
        deviceRows.removeAllViews();
        listed.clear();
        devicesShown = null;
        devicesEmpty.setVisibility(android.view.View.VISIBLE);
        showBatteryNote(BATTERY_NONE);
        connectionTitle.setText("Not connected");
        connectionHint.setText(JOIN_HINT);
        refreshActions();
        // The button that was tapped is gone. Start again from the one thing to do here.
        toggle.requestFocus();
    }

    // The data disclosure is agreed to once. Android's VPN prompt follows it.
    private void connect() {
        if (LeaveNetwork.leaving()) return;
        if (!getSharedPreferences("mnet", MODE_PRIVATE).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) {
            showVpnDisclosure();
            return;
        }
        connectAfterDisclosure();
    }

    private void showVpnDisclosure() {
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("VPN data disclosure")
                .setMessage("Mnet uses Android's VPN service for encrypted private-network traffic and remote access. " +
                        "It processes private-network traffic and DNS queries. " +
                        "The control service and approved devices on your network receive public device identity and connection metadata to establish and secure connections. " +
                        "Google and Cloudflare STUN receive source IP/port metadata for NAT discovery. " +
                        "DNS names outside .mnet, including queries from other apps, go to the configured resolver or Cloudflare 1.1.1.1, which sees those names and connection metadata. " +
                        "Mnet does not tunnel all internet traffic or use traffic for advertising. " +
                        "Agree continues to Android's separate VPN permission. Not now leaves the VPN off without saving join details.")
                .setPositiveButton("Agree", (d, w) -> {
                    getSharedPreferences("mnet", MODE_PRIVATE).edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, true).apply();
                    connectAfterDisclosure();
                })
                .setNegativeButton("Not now", null)
                .create();
        track(dialog, DIALOG_DISCLOSURE);
        dialog.show();
    }

    private void connectAfterDisclosure() {
        if (switchedJustNow() || vpnPromptOpen) return;
        SharedPreferences.Editor ed = getSharedPreferences("mnet", MODE_PRIVATE).edit();
        ed.putString("server", server.getText().toString().trim());
        ed.putString("network", network.getText().toString().trim());
        ed.putString("authkey", authKey.getText().toString().trim());
        // Show and save the name this device will join with.
        String joinAs = DeviceName.fit(name.getText().toString());
        if (!joinAs.equals(name.getText().toString())) name.setText(joinAs);
        ed.putString("name", joinAs);
        // Sending internet traffic through another device does not exist yet, and
        // the VPN service refuses to start while a value is saved for it.
        ed.putString("exitnode", "");
        ed.remove(NEEDS_INVITE_KEY);
        ed.apply();

        Intent consent = VpnService.prepare(this);
        if (consent != null) {
            vpnPromptOpen = true;
            try {
                startActivityForResult(consent, 1);
            } catch (android.content.ActivityNotFoundException missing) {
                // Some devices, work profiles and restricted users have no such screen.
                vpnPromptOpen = false;
                awaitingService = true;
                connected = false;
                refreshActions();
                connectionTitle.setText("Not connected");
                connectionHint.setText("This device has no Android VPN permission screen for Mnet to open, so it cannot connect here. "
                        + "A work profile or device policy can remove it. Ask whoever manages this device, or use Mnet from your personal profile.");
            }
        } else {
            onActivityResult(1, RESULT_OK, null);
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        if (req == 1) vpnPromptOpen = false;
        if (req == 1 && res == RESULT_OK && getSharedPreferences("mnet", MODE_PRIVATE).getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) {
            lastSwitchAt = android.os.SystemClock.uptimeMillis();
            awaitingService = true;
            connected = true;
            refreshActions();
            connectionTitle.setText("Connecting");
            connectionHint.setText("Joining your private network...");
            status.setText("Joining...");
            startService(new Intent(this, MnetVpnService.class));
            askForNotificationsOnce();
        } else if (req == 1 && res != RESULT_OK) {
            // A refused prompt, and a prompt Android closed because another VPN
            // is locked on, both arrive here. Do not leave the tap unanswered.
            awaitingService = true;
            connected = false;
            refreshActions();
            connectionTitle.setText("Not connected");
            connectionHint.setText("Android VPN permission was not granted, so Mnet stayed disconnected. Tap Connect to try again. "
                    + "If no prompt appeared, another VPN set to always-on in Android Settings may be blocking it.");
        }
    }

    // Android 13+ keeps the VPN status notification and its Disconnect action
    // out of the notification shade until the user allows notifications. The
    // manifest declares the permission; ask once, with the first connect.
    private void askForNotificationsOnce() {
        if (android.os.Build.VERSION.SDK_INT < 33) return;
        SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
        if (prefs.getBoolean(NOTIFICATIONS_ASKED_KEY, false)) return;
        if (checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)
                == android.content.pm.PackageManager.PERMISSION_GRANTED) return;
        prefs.edit().putBoolean(NOTIFICATIONS_ASKED_KEY, true).apply();
        requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS}, 2);
    }

    private static final String NOTIFICATIONS_ASKED_KEY = "notifications_asked";

    // Words for the engine's failure codes (mobile/failure.go), each with the
    // next step. Null for a code this build does not know.
    static String failureText(String code) {
        switch (code) {
            case "server-unreachable": return "Mnet could not reach your network's server. Check this phone's internet connection, then tap Connect.";
            case "timeout": return "The server took too long to answer. Check this phone's internet connection, then tap Connect.";
            case "device-refused": return "The server refused this device. Ask your network administrator to check that it is still allowed, then tap Connect.";
            case "key-rejected": return "The invite or key was not accepted. It may have been used already or have expired. Ask whoever invited you for a new invite link, then open it on this phone.";
            case "network-not-found": return "The server has no network with that name. Check the network name under Advanced: set up manually, then tap Connect.";
            case "approval-denied": return "The request to add this device was declined or removed. Ask your network administrator, then tap Connect to ask again.";
            case "server-busy": return "The server is busy. Wait a minute, then tap Connect.";
            case "server-error": return "The server had a problem. Wait a minute, then tap Connect. If it keeps happening, tell your network administrator.";
            case "request-rejected": return "The server did not accept this device's details. Check the device name under Advanced: set up manually (lowercase letters, numbers and dashes), then tap Connect.";
            default: return null;
        }
    }

    // Codes the VPN service sends with a sentence it wrote for the person.
    private static boolean writtenForThePerson(String code) {
        return "setup".equals(code) || "vpn-refused".equals(code) || "dns-unavailable".equals(code)
                || "approval-timeout".equals(code) || "busy".equals(code);
    }

    private void render(String json) {
        try {
            JSONObject st = new JSONObject(json);
            String state = st.optString("status");
            // The engine and its VPN keep running after this device's key expires.
            // Offer Disconnect, not a Connect that the running service ignores.
            boolean expired = "key-expired".equals(state);
            // "preparing" is the engine's first join step, before "joining".
            boolean starting = "joining".equals(state) || "preparing".equals(state);
            boolean up = "up".equals(state);
            boolean waiting = "waiting-approval".equals(state);
            String raw = st.optString("last_error");
            String code = st.optString("failure");
            // What went wrong, in this app's words. Engine wording is kept apart.
            String problem = "", detail = "";
            if (!raw.isEmpty()) {
                if (writtenForThePerson(code)) {
                    problem = raw;
                } else {
                    detail = VpnPlatform.withoutAddresses(raw);
                    String known = failureText(code);
                    problem = known != null ? known
                            : up || starting || waiting || expired ? "Mnet reported a problem with this connection. If something is not working, disconnect, then connect again."
                            : "Mnet could not connect. Tap Connect to try again. If it keeps failing, show the error details to your network administrator.";
                }
            }
            // One set of words for a state, here and in the heading above.
            String stateWords = up ? "Connected" : starting ? "Connecting" : waiting ? "Approval needed" : expired ? "Access expired" : "Not connected";
            StringBuilder sb = new StringBuilder();
            sb.append("Status: ").append(stateWords).append('\n');
            if (alwaysOn) sb.append("Always-on VPN: Android Settings controls disconnect.\n");
            if (!st.optString("ipv4").isEmpty()) {
                sb.append("This device's Mnet address: ").append(st.optString("ipv4")).append('\n');
            }
            if (!st.optString("approval_url").isEmpty()) {
                sb.append("Approve this device:\n").append(st.optString("approval_url")).append('\n');
            }
            if (!problem.isEmpty()) {
                sb.append("Problem: ").append(problem).append('\n');
            }
            JSONArray peers = st.optJSONArray("peers");
            if (peers != null && peers.length() > 0) {
                sb.append("\nOther devices on your network:\n");
                for (int i = 0; i < peers.length(); i++) {
                    JSONObject p = peers.getJSONObject(i);
                    sb.append(p.optString("name")).append(", ").append(p.optString("ipv4")).append(", ")
                            .append(!p.optBoolean("online") ? "offline" : p.optBoolean("relay") ? "relayed connection" : "direct connection")
                            .append('\n');
                }
            }
            status.setText(sb.toString());
            showDevices(up, peers);
            String detailText = detail.isEmpty() ? "" : "Technical detail for support:\n" + detail;
            technicalDetail.setText(detailText);
            // A status arrives every second while connected. Keep what the person
            // opened for as long as it is the same detail.
            boolean opened = !detailText.isEmpty() && detailText.equals(openedDetail);
            technicalDetail.setVisibility(opened ? android.view.View.VISIBLE : android.view.View.GONE);
            if (!opened) openedDetail = null;
            detailsAction.setText(waiting ? "View approval details" :
                    raw.isEmpty() ? "View connection details" : "View error details");
            detailsAction.setVisibility(android.view.View.VISIBLE);
            connected = up || starting || waiting || expired;
            if (!connected && "key-rejected".equals(code) && !joinedOnce()) {
                SharedPreferences prefs = getSharedPreferences("mnet", MODE_PRIVATE);
                if (!prefs.getBoolean(NEEDS_INVITE_KEY, false)) prefs.edit().putBoolean(NEEDS_INVITE_KEY, true).apply();
            }
            connectionTitle.setText(stateWords);
            connectionHint.setText(alwaysOn && connected ? "Android Settings controls this always-on connection." :
                    expired ? "This device's access to the network has expired. Ask your network administrator to renew it, or disconnect." :
                    up ? "This device is on your private network." :
                    starting ? "Joining your private network..." :
                    waiting ? "Tap View approval details to approve this device." :
                    problem.isEmpty() ? (canConnect() ? CONNECT_HINT : JOIN_HINT) : problem);
            refreshActions();
            toggle.setEnabled(!connected || !alwaysOn);
        } catch (Exception e) {
            // Never print a status this page could not read: it is engine data.
            status.setText("Connection details are not available right now.");
            technicalDetail.setText("");
            technicalDetail.setVisibility(android.view.View.GONE);
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        IntentFilter f = new IntentFilter(MnetVpnService.ACTION_STATUS);
        VpnPlatform.registerPrivateReceiver(this, statusReceiver, f);
        // Nothing is delivered while this page is paused behind another app or a
        // system prompt. Re-read the service's latest status instead of keeping
        // an earlier "Connected" or "Connecting" on screen.
        String latest = MnetVpnService.lastStatus();
        if (latest != null && !awaitingService && !LeaveNetwork.leaving()) {
            alwaysOn = MnetVpnService.lastAlwaysOn();
            render(latest);
        }
        checkBattery();
        // After Android has put the fields back, so a leave that ended while
        // this page was away clears what was restored.
        if (LeaveNetwork.leaving()) showLeaving();
        LeaveNetwork.listen(this::onLeaveEnded);
        // After the status above, so the question fits what the device is doing.
        inFront = true;
        askAboutOpenedLink();
    }

    // Set by a connect this page just sent, or a VPN prompt that was just
    // refused: the cached status is older than what the page now shows, until
    // the service reports again or this page has been away.
    private boolean awaitingService;

    @Override
    protected void onPause() {
        unregisterReceiver(statusReceiver);
        LeaveNetwork.listen(null);
        awaitingService = false;
        inFront = false;
        super.onPause();
    }

    private int dp(int v) {
        return (int) (v * getResources().getDisplayMetrics().density + 0.5f);
    }
}
