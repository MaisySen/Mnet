package au.fintex.mnet;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.graphics.Typeface;
import android.os.Bundle;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

// Settings: this phone's name and workspace, the off switch, notifications,
// and under Advanced the invite link, manual setup and the technical details
// the main screens leave out. Privacy and support, and Sign out, at the end.
public class SettingsActivity extends Activity {

    static final String EXTRA_DETAILS = "open_details";

    private TextView deviceNameValue, workspaceValue, powerHint, notificationsText, leavingNote, title;
    private View switchWorkspace, signOut, inviteButton, setupToggle, detailsToggle, advancedButton;
    private Button manualConnect;
    private android.widget.Switch power, notifications, screenVideo;
    private LinearLayout mainPage, advancedPage, signOutGroup;
    private LinearLayout setupCard, detailsCard, batteryInDetails;
    private EditText server, network, authKey, name;
    private TextView status, technicalDetail;
    private boolean alwaysOn;
    private boolean updatingSwitch;

    private final BroadcastReceiver statusReceiver = new BroadcastReceiver() {
        @Override
        public void onReceive(Context ctx, Intent intent) {
            if (intent.getStringExtra(MnetVpnService.EXTRA_STATUS) == null || LeaveNetwork.leaving()) return;
            alwaysOn = intent.getBooleanExtra(MnetVpnService.EXTRA_ALWAYS_ON, false);
            refresh();
        }
    };

    private SharedPreferences prefs() {
        return getSharedPreferences("mnet", MODE_PRIVATE);
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        LinearLayout root = AppUi.screen(this);
        // Back, and the page's name.
        LinearLayout bar = AppUi.row(this);
        root.addView(bar, new LinearLayout.LayoutParams(-1, -2));
        android.widget.ImageButton back = AppUi.iconButton(this, R.drawable.ic_back, "Back");
        back.setId(R.id.back_button);
        back.setOnClickListener(v -> onBackPressed());
        bar.addView(back);
        title = new TextView(this);
        title.setText("Settings");
        title.setTextSize(24);
        title.setTextColor(AppUi.INK);
        title.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        if (android.os.Build.VERSION.SDK_INT >= 28) title.setAccessibilityHeading(true);
        LinearLayout.LayoutParams tl = new LinearLayout.LayoutParams(0, -2, 1);
        tl.setMarginStart(dp(12));
        bar.addView(title, tl);
        bar.setPadding(0, 0, 0, dp(4));

        mainPage = AppUi.column(this);
        root.addView(mainPage, new LinearLayout.LayoutParams(-1, -2));
        AppUi.section(mainPage, "This phone");
        LinearLayout phone = AppUi.group(mainPage);
        AppUi.Row nameRow = AppUi.listRow(phone, R.drawable.ic_phone, "Device name", " ", false);
        deviceNameValue = nameRow.sub;
        deviceNameValue.setId(R.id.settings_device_name);
        nameRow.view.setFocusable(true);
        // In a Multies workspace the name is this phone's to change, here or in Multies.
        nameRow.view.setOnClickListener(v -> { if (member() && MultiesClient.enrolled(this) && !LeaveNetwork.leaving()) showRename(null); });
        deviceNameRow = nameRow.view;
        AppUi.Row wsRow = AppUi.listRow(phone, R.drawable.ic_people, "Workspace", " ", true);
        workspaceValue = wsRow.sub;
        workspaceValue.setId(R.id.settings_workspace);
        switchWorkspace = wsRow.view;
        switchWorkspace.setId(R.id.switch_workspace_button);
        AppUi.clickable(switchWorkspace, () -> {
            if (!member() || !MultiesClient.enrolled(this) || LeaveNetwork.leaving()) return;
            startActivity(new Intent(this, MainActivity.class).setAction(MainActivity.ACTION_SWITCH_WORKSPACE)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        });

        AppUi.section(mainPage, "Mnet");
        LinearLayout onOff = AppUi.group(mainPage);
        AppUi.Row powerRow = AppUi.listRow(onOff, R.drawable.ic_power, "Mnet", " ", false);
        powerHint = powerRow.sub;
        power = new android.widget.Switch(this);
        power.setId(R.id.power_switch);
        AppUi.styleSwitch(power);
        // TalkBack says what the switch does, then whether it is on.
        power.setContentDescription("Connect to your team's devices");
        power.setMinimumHeight(dp(48));
        power.setMinimumWidth(dp(48));
        powerRow.end.addView(power, new LinearLayout.LayoutParams(-2, -2));
        power.setOnCheckedChangeListener((button, on) -> {
            if (!updatingSwitch) setOn(on);
        });
        AppUi.Row notesRow = AppUi.listRow(onOff, R.drawable.ic_bell, "Notifications", " ", false);
        notificationsText = notesRow.sub;
        notifications = new android.widget.Switch(this);
        notifications.setId(R.id.notifications_button);
        AppUi.styleSwitch(notifications);
        notifications.setContentDescription("Notifications");
        notifications.setMinimumHeight(dp(48));
        notifications.setMinimumWidth(dp(48));
        notesRow.end.addView(notifications, new LinearLayout.LayoutParams(-2, -2));
        notifications.setOnCheckedChangeListener((button, on) -> {
            if (!updatingSwitch) onNotifications();
        });

        LinearLayout more = AppUi.group(mainPage);
        ((LinearLayout.LayoutParams) more.getLayoutParams()).topMargin = dp(12);
        AppUi.Row advancedRow = AppUi.listRow(more, R.drawable.ic_sliders, "Advanced", "Invite link, manual setup, technical details", true);
        advancedButton = advancedRow.view;
        advancedButton.setId(R.id.advanced_button);
        advancedButton.setContentDescription("Advanced. Invite link, manual setup, technical details");
        AppUi.clickable(advancedButton, () -> setPage(true));
        AppUi.Row privacyRow = AppUi.listRow(more, R.drawable.ic_shield, "Privacy and support", null, true);
        privacyRow.view.setId(R.id.privacy_support_button);
        privacyRow.view.setContentDescription("Privacy and support");
        AppUi.clickable(privacyRow.view, this::showPrivacySupport);

        if (Updates.here(this)) {
            updateRow = AppUi.listRow(more, R.drawable.ic_refresh, "Updates", Updates.settingsText(this), false);
            AppUi.clickable(updateRow.view, () -> {
                Updates.Offer offer = Updates.offer(this);
                if (offer != null) Updates.install(this, offer, this::showUpdate);
                else Updates.check(this, true, this::showUpdate);
                showUpdate();
            });
            showUpdate();
        }

        signOutGroup = AppUi.group(mainPage);
        ((LinearLayout.LayoutParams) signOutGroup.getLayoutParams()).topMargin = dp(12);
        AppUi.Row out = AppUi.listRow(signOutGroup, R.drawable.ic_signout, "Sign out", null, false);
        ((android.graphics.drawable.GradientDrawable) out.iconBox.getBackground()).setColor(AppUi.DANGER_SOFT);
        out.icon.setImageTintList(android.content.res.ColorStateList.valueOf(AppUi.DANGER));
        out.title.setTextColor(AppUi.DANGER);
        signOut = out.view;
        signOut.setId(R.id.leave_network_button);
        signOut.setContentDescription("Sign out");
        AppUi.clickable(signOut, this::onSignOut);
        leavingNote = AppUi.text(mainPage, "", 14, AppUi.MUTED, false);
        leavingNote.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        leavingNote.setVisibility(View.GONE);
        TextView version = AppUi.text(mainPage, versionText(), 13, AppUi.MUTED, false);
        ((LinearLayout.LayoutParams) version.getLayoutParams()).setMargins(dp(4), dp(16), dp(4), 0);

        // Advanced: only needed if an admin asks. The invite link, the manual form and the technical details.
        advancedPage = AppUi.column(this);
        root.addView(advancedPage, new LinearLayout.LayoutParams(-1, -2));
        advancedPage.setVisibility(View.GONE);
        TextView lead = AppUi.text(advancedPage, "Only needed if an admin asks you to.", 15, AppUi.MUTED, false);
        ((LinearLayout.LayoutParams) lead.getLayoutParams()).setMargins(dp(4), dp(12), dp(4), dp(12));
        LinearLayout tools = AppUi.group(advancedPage);
        AppUi.Row inviteRow = AppUi.listRow(tools, R.drawable.ic_link, "Invite link", "Join with a link from an admin", true);
        inviteButton = inviteRow.view;
        inviteButton.setId(R.id.invite_link_button);
        inviteButton.setContentDescription("Invite link. Join with a link from an admin");
        AppUi.clickable(inviteButton, this::openInviteLink);
        AppUi.Row manualRow = AppUi.listRow(tools, R.drawable.ic_pencil, "Manual setup", "Server, network and join key", true);
        setupToggle = manualRow.view;
        setupToggle.setId(R.id.manual_setup_button);
        setupToggle.setContentDescription("Manual setup. Server, network and join key");
        AppUi.clickable(setupToggle, () -> setSetupOpen(setupCard.getVisibility() != View.VISIBLE));
        AppUi.Row techRow = AppUi.listRow(tools, R.drawable.ic_info, "Technical details", "Address, key and connection", true);
        detailsToggle = techRow.view;
        detailsToggle.setId(R.id.technical_details_button);
        detailsToggle.setContentDescription("Technical details. Address, key and connection");
        AppUi.clickable(detailsToggle, () -> setDetailsOpen(detailsCard.getVisibility() != View.VISIBLE));
        setupCard = AppUi.card(advancedPage);
        ((LinearLayout.LayoutParams) setupCard.getLayoutParams()).topMargin = dp(12);
        setupCard.setVisibility(View.GONE);
        buildManualSetup();
        detailsCard = AppUi.card(advancedPage);
        ((LinearLayout.LayoutParams) detailsCard.getLayoutParams()).topMargin = dp(12);
        detailsCard.setVisibility(View.GONE);
        buildDetails();
        // How this phone's screen goes to someone viewing it. On by default; off,
        // viewers get pictures, for a viewer whose screen stays black.
        AppUi.section(advancedPage, "Sharing this phone");
        LinearLayout sharing = AppUi.group(advancedPage);
        AppUi.Row videoRow = AppUi.listRow(sharing, R.drawable.ic_cast, "Send screen as video", "Sharper and smoother. Turn off if a viewer sees a black screen.", false);
        screenVideo = new android.widget.Switch(this);
        screenVideo.setId(R.id.screen_video_switch);
        AppUi.styleSwitch(screenVideo);
        screenVideo.setContentDescription("Send screen as video");
        screenVideo.setMinimumHeight(dp(48));
        screenVideo.setMinimumWidth(dp(48));
        videoRow.end.addView(screenVideo, new LinearLayout.LayoutParams(-2, -2));
        screenVideo.setChecked(HostSessionService.sendsVideo(this));
        screenVideo.setOnCheckedChangeListener((button, on) -> prefs().edit().putBoolean(HostSessionService.VIDEO_KEY, on).apply());

        if (saved != null && saved.getBoolean(STATE_ADVANCED)) setPage(true);
        if (saved != null && saved.getBoolean(STATE_SETUP_OPEN)) setSetupOpen(true);
        if ((saved != null && saved.getBoolean(STATE_DETAILS_OPEN)) || (saved == null && getIntent().getBooleanExtra(EXTRA_DETAILS, false))) setDetailsOpen(true);
        Kept kept = (Kept) getLastNonConfigurationInstance();
        if (kept != null && kept.authKey != null) authKey.setText(kept.authKey);
        alwaysOn = MnetVpnService.lastAlwaysOn();
        refresh();
    }

    private static final String STATE_ADVANCED = "advanced_open";

    // The main page, or Advanced. Back from Advanced is the main page again.
    private void setPage(boolean advanced) {
        mainPage.setVisibility(advanced ? View.GONE : View.VISIBLE);
        advancedPage.setVisibility(advanced ? View.VISIBLE : View.GONE);
        title.setText(advanced ? "Advanced" : "Settings");
    }

    @Override
    public void onBackPressed() {
        if (advancedPage.getVisibility() == View.VISIBLE) {
            setPage(false);
            return;
        }
        super.onBackPressed();
    }

    private AppUi.Row updateRow;

    private void showUpdate() {
        if (updateRow == null) return;
        String text = Updates.settingsText(this);
        updateRow.sub.setText(text);
        updateRow.view.setContentDescription("Updates. " + text);
    }

    private String versionText() {
        try {
            android.content.pm.PackageInfo info = getPackageManager().getPackageInfo(getPackageName(), 0);
            if (info.versionName == null) return "Mnet";
            return "Mnet " + info.versionName + " (" + (android.os.Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode) + ")";
        } catch (Exception unknown) {
            return "Mnet";
        }
    }

    // ---- What this phone is -------------------------------------------------

    private boolean member() {
        return !prefs().getString("network", "").trim().isEmpty()
                && (prefs().getBoolean(MnetVpnService.JOINED_KEY, false) || MnetVpnService.alive());
    }

    private String workspaceName() {
        String ws = prefs().getString(MultiesClient.WORKSPACE_KEY, "").trim();
        if (!ws.isEmpty()) return ws;
        String n = prefs().getString("network", "").trim();
        return n.isEmpty() ? "your workspace" : n;
    }

    private boolean connected() {
        String latest = MnetVpnService.lastStatus();
        if (latest == null) return MnetVpnService.alive();
        try {
            String s = new JSONObject(latest).optString("status");
            return "up".equals(s) || "joining".equals(s) || "preparing".equals(s) || "waiting-approval".equals(s) || "key-expired".equals(s);
        } catch (Exception unreadable) {
            return MnetVpnService.alive();
        }
    }

    private void refresh() {
        boolean member = member();
        boolean leaving = LeaveNetwork.leaving();
        String label = prefs().getString(MultiesClient.LABEL_KEY, "");
        if (label.isEmpty()) label = member ? prefs().getString("name", "") : MultiesClient.deviceLabel(this);
        deviceNameValue.setText(label);
        // Renamed here only in a Multies workspace; elsewhere the row only says the name.
        boolean renamable = member && MultiesClient.enrolled(this) && !leaving;
        deviceNameRow.setClickable(renamable);
        deviceNameRow.setContentDescription("Device name, " + label + (renamable ? ". Change" : ""));
        workspaceValue.setText(member ? workspaceName() : "Not in a workspace yet");
        switchWorkspace.setContentDescription("Workspace, " + workspaceValue.getText());
        // Only a Multies workspace can be switched; the chevron says the row does something.
        boolean switchable = member && MultiesClient.enrolled(this) && !leaving;
        switchWorkspace.setClickable(switchable);
        ((ViewGroup) switchWorkspace).getChildAt(((ViewGroup) switchWorkspace).getChildCount() - 1).setVisibility(switchable ? View.VISIBLE : View.INVISIBLE);
        boolean off = prefs().getBoolean(MultiesClient.OFF_KEY, false);
        updatingSwitch = true;
        power.setChecked(member && !off);
        updatingSwitch = false;
        // Android Settings, not Mnet, stops an always-on connection.
        boolean held = alwaysOn && connected();
        power.setEnabled(member && !leaving && !held);
        powerHint.setText(!member ? "Turns on once this phone is in a workspace."
                : held ? "Android Settings controls this always-on connection."
                : off ? "Mnet is off. Turn it on to reach your team's devices." : "On. Reconnects by itself.");
        showNotifications();
        inviteButton.setEnabled(!leaving);
        signOutGroup.setVisibility(member ? View.VISIBLE : View.GONE);
        signOut.setEnabled(!leaving);
        manualConnect.setEnabled(!leaving);
        leavingNote.setVisibility(leaving ? View.VISIBLE : View.GONE);
        if (leaving) leavingNote.setText("Removing this phone from " + workspaceName() + ". This can take a few seconds.");
        showDetails();
    }

    // ---- Off switch ---------------------------------------------------------

    private void setOn(boolean on) {
        if (!member()) return;
        if (on) {
            prefs().edit().remove(MultiesClient.OFF_KEY).apply();
            // The home page starts it, asking Android first if it must.
            startActivity(new Intent(this, MainActivity.class).setAction(MainActivity.ACTION_TURN_ON)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        } else {
            if (alwaysOn && connected()) {
                refresh();
                return;
            }
            prefs().edit().putBoolean(MultiesClient.OFF_KEY, true).apply();
            if (MnetVpnService.alive()) startService(new Intent(this, MnetVpnService.class).setAction("disconnect"));
        }
        refresh();
    }

    // ---- Notifications ------------------------------------------------------

    private static final String NOTIFICATIONS_ASKED_KEY = "notifications_asked";

    private boolean notificationsOn() {
        android.app.NotificationManager nm = (android.app.NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (android.os.Build.VERSION.SDK_INT >= 33
                && checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) != android.content.pm.PackageManager.PERMISSION_GRANTED) return false;
        return nm == null || nm.areNotificationsEnabled();
    }

    private boolean mayAsk() {
        return android.os.Build.VERSION.SDK_INT >= 33 && !prefs().getBoolean(NOTIFICATIONS_ASKED_KEY, false);
    }

    private void showNotifications() {
        boolean on = notificationsOn();
        notificationsText.setText(on ? "Screen requests and shares"
                : "Off. Mnet cannot tell you when someone asks to view your screen.");
        updatingSwitch = true;
        notifications.setChecked(on);
        updatingSwitch = false;
    }

    private void onNotifications() {
        if (!notificationsOn() && mayAsk()) {
            prefs().edit().putBoolean(NOTIFICATIONS_ASKED_KEY, true).apply();
            requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS}, 2);
            return;
        }
        Intent settings = android.os.Build.VERSION.SDK_INT >= 26
                ? new Intent(android.provider.Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(android.provider.Settings.EXTRA_APP_PACKAGE, getPackageName())
                : new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS, android.net.Uri.parse("package:" + getPackageName()));
        try {
            startActivity(settings);
        } catch (android.content.ActivityNotFoundException missing) {
            tell("Open Android Settings, then Apps, then Mnet, then Notifications.");
        }
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        refresh();
    }

    // ---- Advanced: invite link ---------------------------------------------

    private void openInviteLink() {
        if (member()) {
            tell("This phone is already in " + workspaceName() + ". A device can be on one network at a time. Sign out first, then use the invite link.");
            return;
        }
        startActivity(new Intent(this, MainActivity.class).setAction(MainActivity.ACTION_OPEN_INVITE)
                .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        finish();
    }

    // ---- Advanced: manual setup (unchanged in behaviour) --------------------

    private void buildManualSetup() {
        // Typing a server, a network and a key by hand is for people who run
        // their own network.
        AppUi.text(setupCard, "Use the details from your network administrator.", 14, AppUi.MUTED, false);
        server = field(setupCard, "Control server URL", R.string.server_hint, R.id.server_url);
        server.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_URI);
        network = field(setupCard, "Network name", R.string.network_hint, R.id.network_name);
        authKey = field(setupCard, "Auth key (first time only)", R.string.authkey_hint, R.id.auth_key);
        authKey.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_VARIATION_PASSWORD);
        authKey.setTypeface(Typeface.create("sans-serif", Typeface.NORMAL));
        // A key is never written to the state Android saves. Rotation keeps it in memory.
        authKey.setSaveEnabled(false);
        name = field(setupCard, "This device name", R.string.name_hint, R.id.device_name);
        EditText[] orderedFields = {server, network, authKey, name};
        for (int i = 0; i < orderedFields.length; i++) {
            EditText input = orderedFields[i];
            input.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_NEXT);
            if (i + 1 < orderedFields.length) input.setNextFocusForwardId(orderedFields[i + 1].getId());
        }
        // Keyboard Done finishes editing only. Connection still needs the
        // visible button and the existing disclosure and Android consent.
        name.setImeOptions(android.view.inputmethod.EditorInfo.IME_ACTION_DONE);
        name.setOnEditorActionListener((input, action, event) -> {
            if (action != android.view.inputmethod.EditorInfo.IME_ACTION_DONE) return false;
            android.view.inputmethod.InputMethodManager keyboard =
                    (android.view.inputmethod.InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
            if (keyboard != null) keyboard.hideSoftInputFromWindow(input.getWindowToken(), 0);
            input.clearFocus();
            return true;
        });
        if (android.os.Build.VERSION.SDK_INT >= 26) {
            authKey.setImeOptions(authKey.getImeOptions() | android.view.inputmethod.EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        }
        SharedPreferences prefs = prefs();
        server.setText(prefs.getString("server", getString(R.string.server_default)));
        network.setText(prefs.getString("network", ""));
        authKey.setText(prefs.getString("authkey", ""));
        name.setText(DeviceName.fit(prefs.getString("name", android.os.Build.MODEL)));
        manualConnect = AppUi.button(setupCard, "Connect with these details", true);
        manualConnect.setId(R.id.connect_button);
        manualConnect.setOnClickListener(v -> onManualConnect());
    }

    private void setSetupOpen(boolean open) {
        if (open) setPage(true);
        setupCard.setVisibility(open ? View.VISIBLE : View.GONE);
    }

    // A server and a network are all a connection needs to be tried.
    private boolean ready() {
        return !server.getText().toString().trim().isEmpty() && !network.getText().toString().trim().isEmpty();
    }

    // Nothing is saved here. The home page asks for the disclosure and
    // Android's permission first, as it does for an invite.
    private void onManualConnect() {
        if (LeaveNetwork.leaving()) return;
        if (!ready()) {
            showMissingDetail();
            return;
        }
        if (member()) {
            tell("This phone is already in " + workspaceName() + ". A device can be on one network at a time. Sign out first, then connect with other details.");
            return;
        }
        PendingJoin.hand(new PendingJoin(server.getText().toString().trim(), network.getText().toString().trim(),
                authKey.getText().toString().trim(), DeviceName.fit(name.getText().toString())));
        startActivity(new Intent(this, MainActivity.class).setAction(MainActivity.ACTION_MANUAL_JOIN)
                .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        finish();
    }

    // Names the missing detail without saving or starting anything.
    private void showMissingDetail() {
        setSetupOpen(true);
        EditText missing = server.getText().toString().trim().isEmpty() ? server : network;
        missing.requestFocus();
        missing.setError(missing == server ? "Enter your control server URL" : "Enter your network name");
    }

    private EditText field(LinearLayout root, String label, int hint, int id) {
        AppUi.gap(root, 16);
        TextView title = AppUi.text(root, label, 14, AppUi.INK, true);
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setSingleLine(true);
        e.setMinimumHeight(dp(52));
        AppUi.input(e);
        root.addView(e, new LinearLayout.LayoutParams(-1, -2));
        e.setId(id);
        title.setLabelFor(id);
        // Android clears an error only on hardware key events.
        e.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence t, int s, int c, int a) { }
            @Override public void onTextChanged(CharSequence t, int s, int b, int c) { }
            @Override public void afterTextChanged(android.text.Editable t) { if (e.getError() != null) e.setError(null); }
        });
        return e;
    }

    // ---- Advanced: technical details -----------------------------------------

    private void buildDetails() {
        status = AppUi.text(detailsCard, "", 14, AppUi.MUTED, false);
        status.setId(R.id.technical_status);
        status.setTextIsSelectable(true);
        technicalDetail = AppUi.text(detailsCard, "", 13, AppUi.MUTED, false);
        technicalDetail.setTextIsSelectable(true);
        batteryInDetails = AppUi.column(this);
        detailsCard.addView(batteryInDetails, new LinearLayout.LayoutParams(-1, -2));
        TextView battery = AppUi.text(batteryInDetails, "Battery saving on this phone can stop Mnet in the background, which ends the connection. "
                + MainActivity.batteryAdvice(), 14, AppUi.INK, false);
        battery.setPadding(0, dp(12), 0, 0);
        Button open = AppUi.button(batteryInDetails, "Open battery settings", false);
        open.setOnClickListener(v -> {
            try {
                startActivity(new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                        android.net.Uri.parse("package:" + getPackageName())));
            } catch (android.content.ActivityNotFoundException missing) {
                tell("Mnet could not open that screen on this device. Open Android Settings, then Apps, then Mnet, then Battery.");
            }
        });
        Button viewBtn = AppUi.button(detailsCard, "Enter an address instead", false);
        viewBtn.setId(R.id.view_peer_button);
        viewBtn.setOnClickListener(v -> showPeerDialog(""));
    }

    private void setDetailsOpen(boolean open) {
        if (open) setPage(true);
        detailsCard.setVisibility(open ? View.VISIBLE : View.GONE);
        if (open) showDetails();
    }

    static final String NO_DETAILS = "No active connection. Your connection details will appear here.";

    private void showDetails() {
        if (detailsCard.getVisibility() != View.VISIBLE) return;
        android.os.PowerManager pm = (android.os.PowerManager) getSystemService(POWER_SERVICE);
        batteryInDetails.setVisibility(pm != null && !pm.isIgnoringBatteryOptimizations(getPackageName()) ? View.VISIBLE : View.GONE);
        String json = MnetVpnService.lastStatus();
        if (json == null) {
            status.setText(NO_DETAILS);
            technicalDetail.setVisibility(View.GONE);
            return;
        }
        try {
            String[] text = details(json, alwaysOn);
            status.setText(text[0]);
            technicalDetail.setText(text[1]);
            technicalDetail.setVisibility(text[1].isEmpty() ? View.GONE : View.VISIBLE);
        } catch (Exception unreadable) {
            // Never print a status this page could not read: it is engine data.
            status.setText("Connection details are not available right now.");
            technicalDetail.setVisibility(View.GONE);
        }
    }

    // The status for support, and the engine's own wording without addresses.
    static String[] details(String json, boolean alwaysOn) throws org.json.JSONException {
        JSONObject st = new JSONObject(json);
        String state = st.optString("status");
        boolean up = "up".equals(state), waiting = "waiting-approval".equals(state), expired = "key-expired".equals(state);
        boolean starting = "joining".equals(state) || "preparing".equals(state);
        String raw = st.optString("last_error"), code = st.optString("failure");
        String problem = "", detail = "";
        if (!raw.isEmpty()) {
            if (MainActivity.writtenForThePerson(code)) {
                problem = raw;
            } else {
                detail = VpnPlatform.withoutAddresses(raw);
                String known = MainActivity.failureText(code);
                problem = known != null ? known : "Mnet reported a problem with this connection.";
            }
        }
        String stateWords = up ? "Connected" : starting ? "Connecting" : waiting ? "Approval needed" : expired ? "Access expired" : "Not connected";
        StringBuilder sb = new StringBuilder();
        sb.append("Status: ").append(stateWords).append('\n');
        if (alwaysOn) sb.append("Always-on VPN: Android Settings controls disconnect.\n");
        if (!st.optString("ipv4").isEmpty()) sb.append("This device's Mnet address: ").append(st.optString("ipv4")).append('\n');
        if (!st.optString("network").isEmpty()) sb.append("Network: ").append(st.optString("network")).append('\n');
        if (!st.optString("server").isEmpty()) sb.append("Server: ").append(st.optString("server")).append('\n');
        if (!st.optString("approval_url").isEmpty()) sb.append("Approve this device:\n").append(st.optString("approval_url")).append('\n');
        if (!problem.isEmpty()) sb.append("Problem: ").append(problem).append('\n');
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
        return new String[]{sb.toString(), detail.isEmpty() ? "" : "Technical detail for support:\n" + detail};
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
                if (name.equals(peer.optString("name"))) return MainActivity.networkAddress(peer.optString("ipv4"));
            }
        } catch (Exception unreadable) {
        }
        return null;
    }

    private EditText peerInput;

    private void showPeerDialog(String typedBefore) {
        LinearLayout form = AppUi.column(this);
        int pad = dp(24);
        form.setPadding(pad, dp(8), pad, 0);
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
        form.addView(in);
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("View another device").setView(form)
                .setPositiveButton("Connect", null).setNegativeButton("Cancel", null).create();
        dialog.setOnShowListener(ignored -> dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            // Names are matched without regard to capitals, as people type them.
            String typed = in.getText().toString().trim();
            String lower = typed.toLowerCase(java.util.Locale.ROOT);
            String address = MainActivity.networkAddress(typed);
            Intent view = new Intent(this, ViewerActivity.class);
            if (address == null && deviceName(lower)) {
                view.putExtra("peer_name", lower);
                address = addressOfDevice(lower, MnetVpnService.lastStatus());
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

    // ---- Privacy and support ------------------------------------------------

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
                    Intent policy = new Intent(Intent.ACTION_VIEW, android.net.Uri.parse("https://multies.si/mnet/privacy"));
                    try { startActivity(policy); }
                    catch (android.content.ActivityNotFoundException unavailable) {
                        android.widget.Toast.makeText(this, "Open https://multies.si/mnet/privacy in a browser.", android.widget.Toast.LENGTH_LONG).show();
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

    // ---- Sign out -----------------------------------------------------------

    // Leaving stops the connection first. Android Settings, not Mnet, stops an
    // always-on connection, so that has to be turned off there before.
    private boolean heldByAndroid() {
        return alwaysOn && connected();
    }

    private void onSignOut() {
        if (LeaveNetwork.leaving() || !member()) return;
        if (heldByAndroid()) {
            tell("Android Settings controls this always-on connection. Turn off Always-on VPN for Mnet in Android Settings, then tap Sign out again.");
            return;
        }
        showLeaveQuestion();
    }

    // Asked once. Nothing is stopped or removed before the answer.
    private void showLeaveQuestion() {
        boolean multies = MultiesClient.enrolled(this);
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle(multies ? "Sign out of " + workspaceName() + "?" : "Leave " + workspaceName() + "?")
                .setMessage(multies ? "This phone will be removed from " + workspaceName() + ". To come back, continue with Multies again."
                        : "This phone will stop being part of it. To come back you will need a new invite.")
                .setPositiveButton(multies ? "Sign out" : "Leave", (d, w) -> startLeaving())
                .setNegativeButton("Cancel", null)
                .create();
        track(dialog, DIALOG_LEAVE);
        dialog.show();
        AppUi.sheetDialog(dialog, AppUi.DANGER_BUTTON);
    }

    private void startLeaving() {
        if (LeaveNetwork.leaving() || !member()) return;
        // The connection can have become always-on while the question was open.
        if (heldByAndroid()) {
            onSignOut();
            return;
        }
        if (!LeaveNetwork.start(this)) return;
        refresh();
    }

    // How a leave ended, on the main thread. Also for one that ended while this page was away.
    private void onLeaveEnded(int result) {
        if (result == LeaveNetwork.LEFT) {
            startActivity(new Intent(this, MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
            finish();
            return;
        }
        refresh();
        tell(result == LeaveNetwork.NOT_STOPPED
                ? "Mnet could not stop the connection, so this phone is still in " + workspaceName() + ". If Always-on VPN is on for Mnet in Android Settings, turn it off, then tap Sign out again."
                : "Mnet could not finish signing out, so this phone is still in " + workspaceName() + ". Tap Sign out to try again.");
    }

    // ---- Dialogs that survive a rotation ------------------------------------

    private static final String STATE_SETUP_OPEN = "setup_open", STATE_DETAILS_OPEN = "details_open", STATE_DIALOG = "open_dialog",
            STATE_PEER_TEXT = "peer_text", STATE_TOLD = "told_text";
    private static final String DIALOG_PEER = "peer", DIALOG_PRIVACY = "privacy", DIALOG_LEAVE = "leave", DIALOG_TOLD = "told", DIALOG_RENAME = "rename";
    private static final String STATE_RENAME_TEXT = "rename_text";
    private android.widget.EditText renameInput;
    private View deviceNameRow;

    // Device name: the name people see for this phone (prototype sheet-rename).
    private void showRename(String typed) {
        String current = prefs().getString(MultiesClient.LABEL_KEY, "");
        LinearLayout form = AppUi.column(this);
        int pad = dp(20);
        form.setPadding(pad, dp(8), pad, 0);
        TextView label = AppUi.text(form, "Name people see", 14, AppUi.INK, true);
        renameInput = new android.widget.EditText(this);
        renameInput.setId(R.id.rename_field);
        label.setLabelFor(R.id.rename_field);
        renameInput.setSingleLine(true);
        renameInput.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(40)});
        AppUi.input(renameInput);
        renameInput.setText(typed != null ? typed : current);
        renameInput.setSelection(renameInput.getText().length());
        form.addView(renameInput, new LinearLayout.LayoutParams(-1, -2));
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("Device name")
                .setView(form)
                .setNegativeButton("Cancel", null)
                .setPositiveButton("Save", null)
                .create();
        track(dialog, DIALOG_RENAME);
        dialog.show();
        AppUi.sheetDialog(dialog, AppUi.PRIMARY);
        dialog.getButton(android.app.AlertDialog.BUTTON_POSITIVE).setOnClickListener(v -> {
            String name = renameInput.getText().toString().replaceAll("\\p{Cntrl}", "").trim();
            if (name.isEmpty()) { renameInput.setError("Enter a name for this phone."); return; }
            v.setEnabled(false);
            SharingStore.run(this, sharing -> sharing.rename(name), error -> {
                if (isFinishing() || isDestroyed()) return;
                v.setEnabled(true);
                if (error != null) { renameInput.setError(error); return; }
                prefs().edit().putString(MultiesClient.LABEL_KEY, name).apply();
                dialog.dismiss();
                refresh();
            });
        });
    }
    private android.app.AlertDialog openDialog;
    private String openDialogKind, toldText;

    private static final class Kept {
        String authKey;
    }

    @Override
    public Object onRetainNonConfigurationInstance() {
        Kept kept = new Kept();
        kept.authKey = authKey.getText().toString();
        return kept;
    }

    private void track(android.app.AlertDialog dialog, String kind) {
        if (openDialog != null && openDialog != dialog) openDialog.dismiss();
        openDialog = dialog;
        openDialogKind = kind;
        dialog.setOnDismissListener(closed -> {
            if (openDialog == dialog) { openDialog = null; openDialogKind = null; }
        });
    }

    private void tell(String message) {
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setMessage(message).setPositiveButton("OK", null).create();
        toldText = message;
        track(dialog, DIALOG_TOLD);
        dialog.show();
    }

    @Override
    protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        out.putBoolean(STATE_ADVANCED, advancedPage.getVisibility() == View.VISIBLE);
        out.putBoolean(STATE_SETUP_OPEN, setupCard.getVisibility() == View.VISIBLE);
        out.putBoolean(STATE_DETAILS_OPEN, detailsCard.getVisibility() == View.VISIBLE);
        if (openDialog != null && openDialog.isShowing()) {
            out.putString(STATE_DIALOG, openDialogKind);
            if (DIALOG_PEER.equals(openDialogKind) && peerInput != null) out.putString(STATE_PEER_TEXT, peerInput.getText().toString());
            if (DIALOG_TOLD.equals(openDialogKind)) out.putString(STATE_TOLD, toldText);
            if (DIALOG_RENAME.equals(openDialogKind) && renameInput != null) out.putString(STATE_RENAME_TEXT, renameInput.getText().toString());
        }
    }

    @Override
    protected void onRestoreInstanceState(Bundle saved) {
        super.onRestoreInstanceState(saved);
        String kind = saved.getString(STATE_DIALOG);
        if (DIALOG_PEER.equals(kind)) showPeerDialog(saved.getString(STATE_PEER_TEXT, ""));
        else if (DIALOG_PRIVACY.equals(kind)) showPrivacySupport();
        else if (DIALOG_LEAVE.equals(kind)) { if (!LeaveNetwork.leaving() && member()) showLeaveQuestion(); }
        else if (DIALOG_TOLD.equals(kind)) tell(saved.getString(STATE_TOLD, ""));
        else if (DIALOG_RENAME.equals(kind)) showRename(saved.getString(STATE_RENAME_TEXT));
    }

    @Override
    protected void onResume() {
        super.onResume();
        VpnPlatform.registerPrivateReceiver(this, statusReceiver, new IntentFilter(MnetVpnService.ACTION_STATUS));
        alwaysOn = MnetVpnService.lastAlwaysOn();
        Updates.watch(this::showUpdate);
        showUpdate();
        LeaveNetwork.listen(this::onLeaveEnded);
        refresh();
    }

    @Override
    protected void onPause() {
        Updates.watch(null);
        unregisterReceiver(statusReceiver);
        LeaveNetwork.listen(null);
        super.onPause();
    }

    @Override
    protected void onDestroy() {
        if (openDialog != null) openDialog.dismiss();
        super.onDestroy();
    }

    private int dp(int v) {
        return (int) (v * getResources().getDisplayMetrics().density + 0.5f);
    }
}
