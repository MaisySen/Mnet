package au.fintex.mnet;

import android.app.Activity;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.net.VpnService;
import android.os.Bundle;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

import org.json.JSONObject;

// MainActivity is the page a person lives on. Before this phone is on a
// network it is Welcome: Continue with Multies, or an invite link. Once it is,
// it is Home: the connection in one line, this person's devices, the team's
// devices shared with this person, by person, and Show my screen now. There is no Connect button: Mnet
// starts the connection itself once it may, and the off switch is in Settings.
// Every problem is one sentence and, where something fixes it, one button.
public class MainActivity extends Activity {

    // What the page shows, worked out from what is saved and what the
    // connection last said (mode()).
    static final int WELCOME = 1, EXPLAIN = 2, PERMISSION = 3, REMOVED = 4, OFF = 5, HOME = 6, LEAVING = 7;

    static final String ACTION_OPEN_INVITE = "au.fintex.mnet.OPEN_INVITE";
    static final String ACTION_MANUAL_JOIN = "au.fintex.mnet.MANUAL_JOIN";
    static final String ACTION_SWITCH_WORKSPACE = "au.fintex.mnet.SWITCH_WORKSPACE";
    static final String ACTION_TURN_ON = "au.fintex.mnet.TURN_ON";

    // The exact sentences of the states the plan names.
    static final String OFFLINE = "You're offline. Mnet will reconnect by itself.";
    static final String CANT_REACH = "Can't reach Multies right now.";
    static final String NEEDS_VPN = "Mnet needs the VPN permission to work.";
    static final String ONLY_THIS_PHONE = "Only this phone so far.";
    static final String EXPLANATION = "Android will ask to set up a VPN. That is how Mnet reaches your team's devices. Nothing else on your phone changes.";
    static final String SWITCHED_OFF = "Mnet is switched off.";
    static final String BUSY = "Mnet is busy. Try again in a moment.";
    // While the control server cannot check Multies it pauses devices (403). Not removed: wait.
    static final String CHECKING = "Mnet is checking with Multies. Your devices will be back in a moment.";
    // The owner's decision 3: everywhere, this button says what it does once.
    static final String SHOW_MY_SCREEN = "Show my screen now";
    static final String SHARED_WITH_ME = "Shared with me";
    static final String NONE_SHARED = "Nothing shared with you yet.";

    private LinearLayout body;
    private PullScroll page;
    private View settingsButton;
    // Spaces that centre a page's content between the top and the buttons at the foot.
    private View spaceAbove, spaceBelow;
    // Welcome
    private LinearLayout welcomeCard, welcomeBrand, welcomeHero, welcomeState, welcomeActions;
    private boolean multiesQuiet;
    private android.widget.FrameLayout welcomeBadge;
    private TextView welcomeTitle, welcomeNote, welcomeBusy;
    private Button continueMultiesButton, haveInviteButton, welcomeRetry;
    private LinearLayout invitePanel;
    private TextView inviteIntro;
    private EditText inviteLink;
    private boolean inviteOpen;
    // The explanation before Android's VPN prompt
    private LinearLayout explainCard, explainActions;
    private TextView explainDetails;
    // One problem, one button
    private LinearLayout problemCard, problemActions;
    private android.widget.FrameLayout problemBadge;
    private TextView problemText;
    private Button problemButton;
    // Home
    private LinearLayout homeCard, statusCard;
    private LinearLayout statusPill;
    private View statusDot, statusChevron;
    private TextView statusTitle, statusHint, refreshNote;
    private android.widget.ImageView statusIcon;
    private Button statusButton;
    private LinearLayout batteryCard;
    private TextView batteryText;
    private LinearLayout devicesSection, myRows, teamRows, emptyCard;
    private TextView myHeading;
    private EditText search;
    private LinearLayout footer, homeActions;
    private Button shareScreen;
    // While someone is viewing this screen: who, and Stop. Above everything.
    private LinearLayout viewingBanner;
    private TextView viewingText;

    private boolean connected;
    private boolean alwaysOn;
    private String lastJson;
    private String problem = "", failureCode = "";
    private boolean paused;
    private String state = "";

    // Sharing: the "is viewing" bar follows it, and a request for control opens
    // the sharing page, where its question appears by itself.
    private final BroadcastReceiver hostReceiver = new BroadcastReceiver() {
        @Override
        public void onReceive(Context ctx, Intent intent) {
            if (HostSessionService.ACTION_CONTROL_ASK.equals(intent.getAction())) {
                startActivity(new Intent(MainActivity.this, HostingActivity.class).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
                return;
            }
            showViewingBanner();
            showCards();
        }
    };

    // Who may use this phone changed: the cards and this phone's row follow.
    private final SharingStore.Listener sharingChanged = view -> {
        if (this.inFront) { showCards(); this.devicesShown = null; if (mode() == HOME) showDevices(); }
    };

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

    private SharedPreferences prefs() {
        return getSharedPreferences("mnet", MODE_PRIVATE);
    }

    @Override
    protected void onCreate(Bundle saved) {
        super.onCreate(saved);
        MultiesClient.followMovedServer(this);
        footer = AppUi.column(this);
        page = new PullScroll(this);
        body = AppUi.screen(this, footer, page);
        page.onRefresh(this::refreshNow);
        buildBanner();

        // Welcome and the state pages keep a quiet way to Settings, top right, away
        // from the main button: Advanced before joining, Sign out on a state page.
        LinearLayout top = AppUi.row(this);
        top.setGravity(android.view.Gravity.END | android.view.Gravity.CENTER_VERTICAL);
        android.widget.ImageButton advanced = AppUi.iconButton(this, R.drawable.ic_sliders, "Advanced settings");
        advanced.setId(R.id.settings_button);
        advanced.setOnClickListener(v -> startActivity(new Intent(this, SettingsActivity.class)));
        top.addView(advanced);
        settingsButton = top;
        body.addView(top, new LinearLayout.LayoutParams(-1, -2));

        spaceAbove = new View(this);
        body.addView(spaceAbove, new LinearLayout.LayoutParams(1, 0, 1));
        buildWelcome();
        buildExplain();
        buildProblem();
        buildHome();
        spaceBelow = new View(this);
        body.addView(spaceBelow, new LinearLayout.LayoutParams(1, 0, 1));

        homeActions = AppUi.column(this);
        footer.addView(homeActions, new LinearLayout.LayoutParams(-1, -2));
        shareScreen = AppUi.button(homeActions, SHOW_MY_SCREEN, AppUi.TONAL);
        shareScreen.setId(R.id.host_session_button);
        AppUi.leadIcon(shareScreen, R.drawable.ic_cast);
        shareScreen.setOnClickListener(v -> shareMyScreen());

        inviteOpen = saved != null && saved.getBoolean(STATE_INVITE_OPEN);
        Kept kept = (Kept) getLastNonConfigurationInstance();
        if (kept != null) {
            if (kept.held != null) hold(kept.held);
            else inviteLink.setText(kept.inviteText);
            keptAsked = kept.asked;
            join = kept.join;
            explainingJoin = kept.explainingJoin;
            addLink = kept.addLink;
            config = kept.config;
            multiesUrl = kept.multiesUrl;
            note = kept.note;
            noteAction = kept.noteAction;
            firstJoinPending = kept.firstJoinPending;
            permissionRefused = kept.permissionRefused;
            batteryDismissed = kept.batteryDismissed;
        }
        if (saved != null) {
            permissionRefused = saved.getBoolean(STATE_PERMISSION_REFUSED, permissionRefused);
            batteryDismissed = saved.getBoolean(STATE_BATTERY_DISMISSED, batteryDismissed);
        }
        // A page put back after rotation still holds the intent that first
        // opened it. Its link was asked about then, and is not asked about again.
        if (saved == null) opened = getIntent();
        refresh();
    }

    // "Sam is viewing" with Stop, fixed above the page while this screen is shared.
    private void buildBanner() {
        viewingBanner = AppUi.row(this);
        viewingBanner.setBackgroundColor(AppUi.ACCENT);
        viewingBanner.setMinimumHeight(dp(60));
        viewingBanner.setPadding(dp(16), dp(6), dp(8), dp(6));
        viewingBanner.addView(AppUi.icon(this, R.drawable.ic_eye, 20, android.graphics.Color.WHITE));
        viewingText = new TextView(this);
        viewingText.setTextColor(android.graphics.Color.WHITE);
        viewingText.setTextSize(15);
        viewingText.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        viewingText.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        LinearLayout.LayoutParams tl = new LinearLayout.LayoutParams(0, -2, 1);
        tl.setMarginStart(dp(10));
        viewingBanner.addView(viewingText, tl);
        Button stop = new Button(this);
        stop.setId(R.id.banner_stop_button);
        stop.setText("Stop");
        stop.setAllCaps(false);
        stop.setTextSize(15);
        stop.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        stop.setTextColor(android.graphics.Color.rgb(0, 88, 176));
        android.graphics.drawable.GradientDrawable white = new android.graphics.drawable.GradientDrawable();
        white.setColor(android.graphics.Color.WHITE);
        white.setCornerRadius(dp(12));
        stop.setBackground(white);
        stop.setMinHeight(dp(48)); stop.setMinimumHeight(dp(48));
        stop.setPadding(dp(18), 0, dp(18), 0);
        stop.setContentDescription("Stop: end this session now");
        stop.setFilterTouchesWhenObscured(true);
        stop.setOnClickListener(v -> stopSession());
        viewingBanner.addView(stop, new LinearLayout.LayoutParams(-2, -2));
        viewingBanner.setVisibility(View.GONE);
        ViewGroup shell = (ViewGroup) page.getParent();
        shell.addView(viewingBanner, 0, new LinearLayout.LayoutParams(-1, -2));
    }

    private void showViewingBanner() {
        String who = HostSessionService.viewing();
        if (who != null) say(viewingText, bannerText(who, HostSessionService.controlAllowed(), HostSessionService.awayUntil(),
                HostSessionService.unattended(), AlwaysUntil.clock(HostSessionService.awayUntil(), java.util.TimeZone.getDefault(),
                        android.text.format.DateFormat.is24HourFormat(this))));
        show(viewingBanner, who != null);
    }

    // "Sam is viewing", "Sam has control", or who is away and until when.
    static String bannerText(String who, boolean control, long awayUntil, boolean unattended, String until) {
        if (awayUntil > 0) return who + " is away. They can come back until " + until + ".";
        String now = control ? who + " has control" : who + " is viewing";
        return unattended ? now + ". " + SharingView.OPENED_WITHOUT_ASKING + "." : now;
    }

    // Stop on the bar: the session ends, also one whose viewer is away, and
    // Always allow pauses. With Always allow on, the sheet says so and offers it back.
    private void stopSession() {
        String who = HostSessionService.viewing();
        startService(new Intent(this, HostSessionService.class).setAction(HostSessionService.ACTION_STOP));
        if (who != null && MultiesClient.enrolled(this) && !SharingStore.view().always.isEmpty()) {
            stoppedWho = who;
            track(HomeCards.stopped(this, who), DIALOG_STOPPED);
        }
    }
    private String stoppedWho;

    // ---- Welcome ------------------------------------------------------------

    // A small picture of what Mnet shows. It is a picture only: never real
    // devices, and TalkBack skips it.
    private void buildPreview(LinearLayout into) {
        LinearLayout card = AppUi.group(into);
        ((LinearLayout.LayoutParams) card.getLayoutParams()).topMargin = dp(28);
        card.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
        String[][] sample = {{"S", "Sam's phone", "teal"}, {"M", "Office laptop", "purple"}, {"P", "Priya's PC", "blue"}};
        for (int i = 0; i < sample.length; i++) {
            if (i > 0) AppUi.line(card);
            LinearLayout r = AppUi.row(this);
            r.setPadding(dp(16), dp(11), dp(16), dp(11));
            TextView av = AppUi.avatar(this, sample[i][0], "colour:" + sample[i][2], 28);
            r.addView(av);
            TextView name = new TextView(this);
            name.setText(sample[i][1]);
            name.setTextSize(15);
            name.setTextColor(AppUi.INK);
            LinearLayout.LayoutParams nl = new LinearLayout.LayoutParams(0, -2, 1);
            nl.setMarginStart(dp(12));
            r.addView(name, nl);
            View d = AppUi.dot(this, AppUi.SUCCESS_DOT);
            r.addView(d, new LinearLayout.LayoutParams(dp(8), dp(8)));
            card.addView(r, new LinearLayout.LayoutParams(-1, -2));
        }
    }

    private void buildWelcome() {
        welcomeCard = AppUi.column(this);
        body.addView(welcomeCard, new LinearLayout.LayoutParams(-1, -2));
        // The app's tile and name stay on Welcome with the invite open too.
        welcomeBrand = AppUi.column(this);
        welcomeCard.addView(welcomeBrand, new LinearLayout.LayoutParams(-1, -2));
        welcomeBrand.setPadding(dp(4), 0, dp(4), 0);
        welcomeBrand.addView(AppUi.mnetMark(this, 64));
        TextView appName = AppUi.text(welcomeBrand, "Mnet", 15, AppUi.MUTED, true);
        ((LinearLayout.LayoutParams) appName.getLayoutParams()).setMargins(0, dp(18), 0, dp(8));
        welcomeHero = AppUi.column(this);
        welcomeCard.addView(welcomeHero, new LinearLayout.LayoutParams(-1, -2));
        welcomeHero.setPadding(dp(4), 0, dp(4), 0);
        welcomeTitle = AppUi.heading(welcomeHero, "Your team's devices, one tap away", 32);
        welcomeTitle.setTypeface(android.graphics.Typeface.create("sans-serif", android.graphics.Typeface.BOLD));
        welcomeTitle.setLineSpacing(0, 1.05f);
        welcomeBusy = AppUi.text(welcomeHero, "", 15, AppUi.MUTED, false);
        welcomeBusy.setId(R.id.welcome_busy);
        welcomeBusy.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        ((LinearLayout.LayoutParams) welcomeBusy.getLayoutParams()).topMargin = dp(12);
        welcomeBusy.setVisibility(View.GONE);
        buildPreview(welcomeHero);

        // A problem on the way in: one picture, one sentence; its button is at the foot.
        welcomeState = AppUi.column(this);
        welcomeState.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        welcomeCard.addView(welcomeState, new LinearLayout.LayoutParams(-1, -2));
        welcomeBadge = AppUi.badge(this, R.drawable.ic_cloud_off, AppUi.TONE_NEUTRAL);
        welcomeState.addView(welcomeBadge);
        welcomeNote = AppUi.text(welcomeState, "", 22, AppUi.INK, true);
        welcomeNote.setId(R.id.welcome_note);
        welcomeNote.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        welcomeNote.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        welcomeState.setVisibility(View.GONE);

        // One field takes the whole invite. It opens when the person asks for it.
        invitePanel = AppUi.card(welcomeCard);
        ((LinearLayout.LayoutParams) invitePanel.getLayoutParams()).topMargin = dp(24);
        invitePanel.setVisibility(View.GONE);
        TextView inviteTitle = AppUi.heading(invitePanel, "Join with an invite link", 20);
        ((LinearLayout.LayoutParams) inviteTitle.getLayoutParams()).bottomMargin = dp(4);
        inviteIntro = AppUi.text(invitePanel, "", 15, AppUi.MUTED, false);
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
        Button paste = AppUi.button(invitePanel, "Paste", AppUi.SECONDARY);
        paste.setId(R.id.invite_paste_button);
        paste.setOnClickListener(v -> pasteInvite());
        Button next = AppUi.button(invitePanel, "Continue", AppUi.PRIMARY);
        next.setId(R.id.invite_continue_button);
        next.setOnClickListener(v -> continueWithInvite());

        // Within reach of a thumb: the main button and the quiet invite link.
        welcomeActions = AppUi.column(this);
        footer.addView(welcomeActions, new LinearLayout.LayoutParams(-1, -2));
        welcomeRetry = AppUi.button(welcomeActions, "Try again", AppUi.PRIMARY);
        welcomeRetry.setId(R.id.welcome_retry_button);
        welcomeRetry.setVisibility(View.GONE);
        welcomeRetry.setOnClickListener(v -> tryAgain());
        continueMultiesButton = AppUi.button(welcomeActions, "Continue with Multies", AppUi.PRIMARY);
        continueMultiesButton.setId(R.id.continue_multies_button);
        continueMultiesButton.setOnClickListener(v -> startSignIn());
        haveInviteButton = AppUi.link(welcomeActions, "Have an invite link?");
        haveInviteButton.setId(R.id.have_invite_button);
        haveInviteButton.setOnClickListener(v -> openInvite());
    }

    private void openInvite() {
        inviteOpen = true;
        refresh();
        inviteLink.requestFocus();
    }

    // ---- The explanation before Android's VPN prompt -----------------------

    // What Google Play asks a VPN app to say, in plain points. Every fact of
    // the full disclosure is here; its exact wording is one tap away.
    static final String[] DISCLOSURE_POINTS = {
            "Only traffic for your team's devices goes through Mnet, encrypted. The rest of your internet is left alone, and nothing is used for advertising.",
            "The Mnet service and your team's devices receive this phone's identity and connection details, including its address on your Wi-Fi, so they can reach it safely.",
            "To find a direct route, Google and Cloudflare see where this phone connects from.",
            "Names outside .mnet, including ones other apps look up, go to your usual resolver or Cloudflare 1.1.1.1, which see those names."};

    private void buildExplain() {
        explainCard = AppUi.column(this);
        explainCard.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        body.addView(explainCard, new LinearLayout.LayoutParams(-1, -2));
        explainCard.addView(AppUi.badge(this, R.drawable.ic_shield, AppUi.TONE_ACCENT));
        TextView title = AppUi.heading(explainCard, "One last step", 24);
        title.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        TextView sentence = AppUi.text(explainCard, EXPLANATION, 17, AppUi.MUTED, false);
        sentence.setId(R.id.explain_text);
        sentence.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        ((LinearLayout.LayoutParams) sentence.getLayoutParams()).topMargin = dp(10);
        LinearLayout points = AppUi.group(explainCard);
        ((LinearLayout.LayoutParams) points.getLayoutParams()).topMargin = dp(24);
        for (int i = 0; i < DISCLOSURE_POINTS.length; i++) {
            if (i > 0) AppUi.line(points);
            LinearLayout p = AppUi.row(this);
            p.setGravity(android.view.Gravity.TOP);
            p.setPadding(dp(16), dp(12), dp(16), dp(12));
            android.widget.ImageView tick = AppUi.icon(this, R.drawable.ic_check, 20, AppUi.ACCENT_TEXT);
            ((LinearLayout.LayoutParams) tick.getLayoutParams()).topMargin = dp(1);
            p.addView(tick);
            TextView t = new TextView(this);
            t.setText(DISCLOSURE_POINTS[i]);
            t.setTextSize(15);
            t.setTextColor(AppUi.INK);
            t.setLineSpacing(dp(2), 1f);
            LinearLayout.LayoutParams tl = new LinearLayout.LayoutParams(0, -2, 1);
            tl.setMarginStart(dp(12));
            p.addView(t, tl);
            points.addView(p, new LinearLayout.LayoutParams(-1, -2));
        }
        Button details = AppUi.link(explainCard, "Details");
        details.setId(R.id.explain_details_button);
        explainDetails = AppUi.text(explainCard, DISCLOSURE_DETAILS, 13, AppUi.MUTED, false);
        explainDetails.setVisibility(View.GONE);
        details.setOnClickListener(v -> {
            boolean open = explainDetails.getVisibility() != View.VISIBLE;
            explainDetails.setVisibility(open ? View.VISIBLE : View.GONE);
            details.setText(open ? "Hide details" : "Details");
        });

        explainActions = AppUi.row(this);
        footer.addView(explainActions, new LinearLayout.LayoutParams(-1, -2));
        LinearLayout notNowSlot = AppUi.column(this), goSlot = AppUi.column(this);
        explainActions.addView(notNowSlot, new LinearLayout.LayoutParams(0, -2, 1));
        LinearLayout.LayoutParams gl = new LinearLayout.LayoutParams(0, -2, 1);
        gl.setMarginStart(dp(12));
        explainActions.addView(goSlot, gl);
        Button notNow = AppUi.button(notNowSlot, "Not now", AppUi.SECONDARY);
        notNow.setId(R.id.explain_not_now_button);
        notNow.setOnClickListener(v -> {
            if (explainingJoin) {
                // An invite or typed details: nothing is saved, and Welcome is back.
                explainingJoin = false;
                join = null;
                refresh();
                return;
            }
            // Nothing starts. The page says what Mnet needs, with the button that asks again.
            permissionRefused = true;
            refresh();
        });
        Button go = AppUi.button(goSlot, "Continue", AppUi.PRIMARY);
        go.setId(R.id.explain_continue_button);
        go.setOnClickListener(v -> {
            prefs().edit().putBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, true).apply();
            if (explainingJoin) {
                // The held details are saved only now, then Android's prompt follows.
                explainingJoin = false;
                connectAfterDisclosure();
                return;
            }
            requestVpn(true);
        });
    }

    static final String DISCLOSURE_DETAILS = "Mnet uses Android's VPN service for encrypted private-network traffic and remote access. " +
            "It processes private-network traffic and DNS queries. " +
            "The control service and approved devices on your network receive public device identity and connection metadata, including this phone's addresses on its own networks such as Wi-Fi, to establish and secure connections. " +
            "Google and Cloudflare STUN receive source IP/port metadata for NAT discovery. " +
            "DNS names outside .mnet, including queries from other apps, go to the configured resolver or Cloudflare 1.1.1.1, which sees those names and connection metadata. " +
            "Mnet does not tunnel all internet traffic or use traffic for advertising.";

    // ---- Problems that stop Mnet before Home --------------------------------

    private void buildProblem() {
        problemCard = AppUi.column(this);
        problemCard.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        body.addView(problemCard, new LinearLayout.LayoutParams(-1, -2));
        problemBadge = AppUi.badge(this, R.drawable.ic_phone, AppUi.TONE_WARN);
        problemCard.addView(problemBadge);
        problemText = AppUi.text(problemCard, "", 22, AppUi.INK, true);
        problemText.setId(R.id.problem_text);
        problemText.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        if (android.os.Build.VERSION.SDK_INT >= 28) problemText.setAccessibilityHeading(true);
        problemText.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        problemActions = AppUi.column(this);
        footer.addView(problemActions, new LinearLayout.LayoutParams(-1, -2));
        problemButton = AppUi.button(problemActions, "", AppUi.PRIMARY);
        problemButton.setId(R.id.problem_button);
        problemButton.setOnClickListener(v -> onProblemButton());
    }

    private void onProblemButton() {
        switch (mode()) {
            case REMOVED: joinAgain(); break;
            case OFF:
                prefs().edit().remove(MultiesClient.OFF_KEY).apply();
                permissionRefused = false;
                if (!prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) refresh();
                else requestVpn(true);
                break;
            case PERMISSION:
                permissionRefused = false;
                if (!prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) refresh();
                else requestVpn(true);
                break;
            default: break;
        }
    }

    // ---- Home ---------------------------------------------------------------

    private void buildHome() {
        homeCard = AppUi.column(this);
        body.addView(homeCard, new LinearLayout.LayoutParams(-1, -2));
        // The top bar: the connection as a pill (tap to switch workspace), refresh and Settings.
        LinearLayout bar = AppUi.row(this);
        homeCard.addView(bar, new LinearLayout.LayoutParams(-1, -2));
        android.widget.FrameLayout pillSlot = new android.widget.FrameLayout(this);
        bar.addView(pillSlot, new LinearLayout.LayoutParams(0, -2, 1));
        statusPill = AppUi.row(this);
        android.graphics.drawable.GradientDrawable pillBg = new android.graphics.drawable.GradientDrawable();
        pillBg.setColor(AppUi.SURFACE);
        pillBg.setCornerRadius(dp(24));
        if (AppUi.dark) pillBg.setStroke(1, android.graphics.Color.argb(10, 255, 255, 255));
        statusPill.setBackground(pillBg);
        statusPill.setElevation(AppUi.dark ? 0 : dp(1));
        statusPill.setMinimumHeight(dp(48));
        statusPill.setPadding(dp(14), dp(6), dp(10), dp(6));
        pillSlot.addView(statusPill, new android.widget.FrameLayout.LayoutParams(-2, -2));
        statusDot = AppUi.dot(this, AppUi.offlineGrey());
        LinearLayout.LayoutParams dotSize = new LinearLayout.LayoutParams(dp(10), dp(10));
        dotSize.setMarginEnd(dp(10));
        statusPill.addView(statusDot, dotSize);
        statusTitle = new TextView(this);
        statusTitle.setId(R.id.status_title);
        statusTitle.setTextSize(16);
        statusTitle.setTextColor(AppUi.INK);
        statusTitle.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        if (android.os.Build.VERSION.SDK_INT >= 28) statusTitle.setAccessibilityHeading(true);
        // The connection changes by itself. A screen reader says the new state.
        statusTitle.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        statusPill.addView(statusTitle, new LinearLayout.LayoutParams(-2, -2, 0));
        statusChevron = AppUi.icon(this, R.drawable.ic_chevron_down, 18, AppUi.MUTED);
        ((LinearLayout.LayoutParams) statusChevron.getLayoutParams()).setMarginStart(dp(8));
        statusPill.addView(statusChevron);
        statusPill.setOnClickListener(v -> askToSwitchWorkspace());
        android.widget.ImageButton refresh = AppUi.iconButton(this, R.drawable.ic_refresh, "Refresh");
        refresh.setId(R.id.refresh_button);
        refresh.setOnClickListener(v -> refreshNow());
        bar.addView(refresh);
        android.widget.ImageButton settings = AppUi.iconButton(this, R.drawable.ic_settings, "Settings");
        settings.setId(R.id.home_settings_button);
        settings.setOnClickListener(v -> startActivity(new Intent(this, SettingsActivity.class)));
        bar.addView(settings);

        // What is wrong, if anything, and the one button that fixes it.
        statusCard = AppUi.card(homeCard);
        ((LinearLayout.LayoutParams) statusCard.getLayoutParams()).topMargin = dp(12);
        LinearLayout hintLine = AppUi.row(this);
        hintLine.setGravity(android.view.Gravity.CENTER_VERTICAL);
        statusCard.addView(hintLine, new LinearLayout.LayoutParams(-1, -2));
        statusIcon = AppUi.icon(this, R.drawable.ic_info, 24, AppUi.INK);
        hintLine.addView(statusIcon);
        statusHint = new TextView(this);
        statusHint.setId(R.id.status_hint);
        statusHint.setTextSize(15);
        statusHint.setTextColor(AppUi.INK);
        statusHint.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        statusHint.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        LinearLayout.LayoutParams hl = new LinearLayout.LayoutParams(0, -2, 1);
        hl.setMarginStart(dp(14));
        hintLine.addView(statusHint, hl);
        statusButton = AppUi.button(statusCard, "", AppUi.SECONDARY);
        statusButton.setId(R.id.status_button);
        statusButton.setOnClickListener(v -> onStatusButton());
        refreshNote = AppUi.text(homeCard, "Refreshing\u2026", 13, AppUi.MUTED, false);
        refreshNote.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        refreshNote.setVisibility(View.GONE);

        batteryCard = AppUi.card(homeCard);
        ((LinearLayout.LayoutParams) batteryCard.getLayoutParams()).topMargin = dp(12);
        LinearLayout batteryLine = AppUi.row(this);
        batteryLine.setGravity(android.view.Gravity.TOP);
        batteryCard.addView(batteryLine, new LinearLayout.LayoutParams(-1, -2));
        batteryLine.addView(AppUi.icon(this, R.drawable.ic_battery, 24, AppUi.WARNING));
        batteryText = new TextView(this);
        batteryText.setTextSize(14);
        batteryText.setTextColor(AppUi.INK);
        LinearLayout.LayoutParams bl = new LinearLayout.LayoutParams(0, -2, 1);
        bl.setMarginStart(dp(14));
        batteryLine.addView(batteryText, bl);
        Button batterySettings = AppUi.button(batteryCard, "Open battery settings", AppUi.SECONDARY);
        batterySettings.setOnClickListener(v -> openBatterySettings());
        Button batteryDismiss = AppUi.link(batteryCard, "Not now");
        batteryDismiss.setOnClickListener(v -> {
            batteryDismissed = true;
            forgetInterruptedRun();
            refresh();
        });
        batteryCard.setVisibility(View.GONE);

        cards = AppUi.column(this);
        cards.setId(R.id.home_cards);
        homeCard.addView(cards, new LinearLayout.LayoutParams(-1, -2));

        devicesSection = AppUi.column(this);
        homeCard.addView(devicesSection, new LinearLayout.LayoutParams(-1, -2));
        search = new EditText(this);
        search.setId(R.id.device_search);
        search.setHint("Search devices");
        search.setSingleLine(true);
        search.setInputType(android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        AppUi.input(search);
        search.setContentDescription("Search devices");
        android.graphics.drawable.Drawable lens = getDrawable(R.drawable.ic_search).mutate();
        lens.setTint(AppUi.MUTED);
        lens.setBounds(0, 0, dp(20), dp(20));
        search.setCompoundDrawablesRelative(lens, null, null, null);
        search.setCompoundDrawablePadding(dp(10));
        LinearLayout.LayoutParams searchSize = new LinearLayout.LayoutParams(-1, -2);
        searchSize.topMargin = dp(16);
        devicesSection.addView(search, searchSize);
        search.setVisibility(View.GONE);
        search.addTextChangedListener(new android.text.TextWatcher() {
            @Override public void beforeTextChanged(CharSequence t, int s, int c, int a) { }
            @Override public void onTextChanged(CharSequence t, int s, int b, int c) { }
            @Override public void afterTextChanged(android.text.Editable t) { showDevices(); }
        });

        myHeading = AppUi.section(devicesSection, "My devices");
        myRows = AppUi.group(devicesSection);
        myRows.setId(R.id.my_devices);
        teamRows = AppUi.column(this);
        teamRows.setId(R.id.team_devices);
        devicesSection.addView(teamRows, new LinearLayout.LayoutParams(-1, -2));

        // Only this phone so far: a picture of what to do, and Add a device.
        emptyCard = AppUi.column(this);
        devicesSection.addView(emptyCard, new LinearLayout.LayoutParams(-1, -2));
        LinearLayout box = AppUi.group(emptyCard);
        ((LinearLayout.LayoutParams) box.getLayoutParams()).topMargin = dp(12);
        box.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        box.setPadding(dp(16), dp(26), dp(16), dp(22));
        LinearLayout picture = AppUi.row(this);
        picture.setGravity(android.view.Gravity.CENTER);
        picture.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
        picture.addView(iconBox(R.drawable.ic_phone, 48, AppUi.FILL, AppUi.MUTED));
        View plus = iconBox(R.drawable.ic_plus, 28, AppUi.ACCENT_SOFT, AppUi.ACCENT_TEXT);
        ((android.graphics.drawable.GradientDrawable) plus.getBackground()).setCornerRadius(dp(14));
        LinearLayout.LayoutParams pl = new LinearLayout.LayoutParams(dp(28), dp(28));
        pl.setMargins(dp(8), 0, dp(8), 0);
        picture.addView(plus, pl);
        picture.addView(iconBox(R.drawable.ic_laptop, 48, AppUi.FILL, AppUi.MUTED));
        box.addView(picture, new LinearLayout.LayoutParams(-2, -2));
        TextView only = AppUi.text(box, ONLY_THIS_PHONE, 17, AppUi.INK, true);
        only.setId(R.id.empty_text);
        only.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
        ((LinearLayout.LayoutParams) only.getLayoutParams()).topMargin = dp(14);
        Button add = AppUi.button(box, "Add a device", AppUi.TONAL);
        add.setId(R.id.add_device_button);
        AppUi.leadIcon(add, R.drawable.ic_qr);
        LinearLayout.LayoutParams al = (LinearLayout.LayoutParams) add.getLayoutParams();
        al.width = ViewGroup.LayoutParams.WRAP_CONTENT;
        al.gravity = android.view.Gravity.CENTER_HORIZONTAL;
        add.setOnClickListener(v -> addADevice());

        // Nothing shared with this person yet: say so, and where it will appear.
        noneShared = AppUi.column(this);
        noneShared.setId(R.id.none_shared);
        devicesSection.addView(noneShared, new LinearLayout.LayoutParams(-1, -2));
        AppUi.section(noneShared, SHARED_WITH_ME);
        LinearLayout none = AppUi.group(noneShared);
        LinearLayout noneRow = AppUi.row(this);
        noneRow.setPadding(dp(16), dp(14), dp(16), dp(14));
        none.addView(noneRow, new LinearLayout.LayoutParams(-1, -2));
        noneRow.addView(iconBox(R.drawable.ic_people, 40, AppUi.FILL, AppUi.MUTED));
        LinearLayout noneWords = AppUi.column(this);
        LinearLayout.LayoutParams nw = new LinearLayout.LayoutParams(0, -2, 1);
        nw.setMarginStart(dp(14));
        noneRow.addView(noneWords, nw);
        AppUi.text(noneWords, NONE_SHARED, 16, AppUi.INK, true);
        AppUi.text(noneWords, "When someone shares a device, it appears here.", 14, AppUi.MUTED, false);
        noneShared.setVisibility(View.GONE);
    }
    private LinearLayout cards, noneShared;

    // The cards at the top of Home: Always allow paused or sharing stopped, and notices.
    // Status arrives every second: cards that would read the same are left as they are.
    private String cardsShown;
    private void showCards() {
        if (cards == null) return;
        boolean shown = mode() == HOME && MultiesClient.enrolled(this);
        String signature = shown ? SharingStore.raw() + '|' + HostSessionService.isHosting() + '|' + canWiden() + '|' + (MnetVpnService.currentNode() != null)
                + '|' + HomeCards.controlNoticesClosed(this) + '|' + Updates.signature(this) : "";
        if (signature.equals(cardsShown)) return;
        cardsShown = signature;
        cards.removeAllViews();
        if (!shown) return;
        Updates.card(this, cards, this::showCards);
        SharingView v = SharingStore.view();
        if (!v.known()) return;
        HomeCards.guard(this, cards, v, canWiden());
        HomeCards.controlNotices(this, cards, v, this::showCards);
        HomeCards.notices(this, cards, v, this::track);
    }

    // Giving more needs Multies; taking away works offline.
    private boolean canWiden() {
        return Connection.online(this) && "up".equals(state) && SharingStore.lastError() == null;
    }

    // An icon in a soft rounded square, decorative.
    private View iconBox(int res, int sizeDp, int fill, int tint) {
        android.widget.FrameLayout f = new android.widget.FrameLayout(this);
        android.graphics.drawable.GradientDrawable g = new android.graphics.drawable.GradientDrawable();
        g.setColor(fill);
        g.setCornerRadius(dp(Math.max(8, sizeDp / 4)));
        f.setBackground(g);
        int inner = Math.max(16, sizeDp / 2);
        f.addView(AppUi.icon(this, res, inner, tint), new android.widget.FrameLayout.LayoutParams(dp(inner), dp(inner), android.view.Gravity.CENTER));
        f.setLayoutParams(new LinearLayout.LayoutParams(dp(sizeDp), dp(sizeDp)));
        f.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        return f;
    }

    private void onStatusButton() {
        if ("waiting-approval".equals(state)) {
            startActivity(new Intent(this, SettingsActivity.class).putExtra(SettingsActivity.EXTRA_DETAILS, true));
            return;
        }
        // Try again after a connection that ended with a reason. Sending internet
        // traffic through another device does not exist: a value an older version
        // saved for it is let go here, as the service's refusal promises.
        prefs().edit().putString("exitnode", "").apply();
        MnetVpnService.forgetStatus();
        lastJson = null;
        problem = "";
        failureCode = "";
        requestVpn(true);
    }

    // ---- Which page --------------------------------------------------------

    private boolean switchedOff() { return prefs().getBoolean(MultiesClient.OFF_KEY, false); }
    private boolean removed() { return prefs().getBoolean(MultiesClient.REMOVED_KEY, false); }

    int mode() {
        if (LeaveNetwork.leaving()) return LEAVING;
        // Details for an invite or manual setup wait in memory while the explanation is read.
        if (joinedNetwork().isEmpty()) return explainingJoin && join != null ? EXPLAIN : WELCOME;
        if (removed()) return REMOVED;
        if (switchedOff()) return OFF;
        if (!prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) return permissionRefused ? PERMISSION : EXPLAIN;
        if (permissionRefused) return PERMISSION;
        return HOME;
    }

    private static void show(View v, boolean shown) {
        int want = shown ? View.VISIBLE : View.GONE;
        if (v.getVisibility() != want) v.setVisibility(want);
    }

    private static void say(TextView view, String words) {
        if (!words.contentEquals(view.getText())) view.setText(words);
    }

    // Puts the page in step with what is saved and what the connection said.
    private void refresh() {
        int mode = mode();
        boolean welcome = mode == WELCOME;
        boolean statePage = mode == REMOVED || mode == OFF || mode == PERMISSION;
        boolean home = mode == HOME || mode == LEAVING;
        show(welcomeCard, welcome);
        show(welcomeActions, welcome);
        show(explainCard, mode == EXPLAIN);
        show(explainActions, mode == EXPLAIN);
        show(problemCard, statePage);
        show(problemActions, statePage);
        show(homeCard, home);
        show(devicesSection, mode == HOME);
        show(homeActions, mode == HOME);
        // Welcome, the explanation and the state pages sit in the middle, buttons at the foot.
        show(spaceAbove, !home);
        show(spaceBelow, !home);
        show(settingsButton, welcome || statePage);
        if (welcome) showWelcome();
        switch (mode) {
            case REMOVED:
                AppUi.setBadge(problemBadge, R.drawable.ic_phone, AppUi.TONE_WARN);
                say(problemText, "This phone was removed from " + workspaceName() + ".");
                say(problemButton, "Join again");
                break;
            case OFF:
                AppUi.setBadge(problemBadge, R.drawable.ic_power, AppUi.TONE_NEUTRAL);
                say(problemText, SWITCHED_OFF);
                say(problemButton, "Turn on");
                break;
            case PERMISSION:
                AppUi.setBadge(problemBadge, R.drawable.ic_shield, AppUi.TONE_WARN);
                say(problemText, permissionNote != null ? permissionNote : NEEDS_VPN);
                say(problemButton, "Allow");
                show(problemButton, permissionNote == null);
                show(problemActions, permissionNote == null);
                break;
            case LEAVING:
                AppUi.dotColor(statusDot, AppUi.offlineGrey());
                say(statusTitle, "Leaving\u2026");
                say(statusHint, "Removing this phone from " + workspaceName() + ". This can take a few seconds.");
                show(statusCard, true);
                show(statusButton, false);
                show(statusChevron, false);
                break;
            case HOME:
                showStatus();
                showDevices();
                showCards();
                break;
            default:
                break;
        }
        if (mode != PERMISSION) show(problemButton, true);
        if (mode != HOME && cards != null) { cards.removeAllViews(); cardsShown = ""; }
        showBattery(mode == HOME);
        showViewingBanner();
    }

    // ---- Welcome states ----------------------------------------------------

    // The sign-in config: not asked yet, asked, on, off, or could not be read.
    private static final int CONFIG_UNKNOWN = 0, CONFIG_ASKING = 1, CONFIG_ON = 2, CONFIG_OFF = 3, CONFIG_FAILED = 4;
    private int config = CONFIG_UNKNOWN;
    private String multiesUrl;
    // A sentence under the welcome title, and what its Try again does.
    private String note;
    private static final int RETRY_NONE = 0, RETRY_SIGN_IN = 1, RETRY_FINISH = 2, RETRY_ADD = 3, RETRY_CONFIG = 4;
    private int noteAction;
    private boolean busy;
    // A sign-in that is waiting for the next step (config, then the browser).
    private boolean signInWanted;

    private void showWelcome() {
        boolean inviteFirst = config == CONFIG_OFF;
        boolean problem = note != null && !note.isEmpty() && !busy;
        // A problem on the way in is a page of its own: one picture, one sentence, one button.
        show(welcomeBrand, !problem);
        show(welcomeHero, !problem && !(inviteOpen || inviteFirst));
        show(welcomeState, problem);
        if (problem) {
            int icon = OFFLINE.equals(note) ? R.drawable.ic_wifi_off
                    : note.startsWith("You no longer have access") ? R.drawable.ic_people
                    : addLinkProblem ? R.drawable.ic_qr
                    : CANT_REACH.equals(note) || BUSY.equals(note) ? R.drawable.ic_cloud_off : R.drawable.ic_info;
            int tone = icon == R.drawable.ic_people || icon == R.drawable.ic_qr ? AppUi.TONE_WARN : AppUi.TONE_NEUTRAL;
            AppUi.setBadge(welcomeBadge, icon, tone);
        }
        // When Multies sign-in is not offered, the invite is the way in, so the page is never a dead end.
        show(continueMultiesButton, !inviteFirst && !(problem && noteAction != RETRY_SIGN_IN && noteAction != RETRY_NONE));
        show(haveInviteButton, !inviteFirst && !inviteOpen);
        // A refused first invite keeps the invite open under the sentence that says why.
        show(invitePanel, inviteFirst || inviteOpen);
        say(inviteIntro, inviteFirst ? "Paste the invite link you were sent." : "Paste the link an admin sent you.");
        // With the invite open, Multies is the other way in, not the main button.
        boolean quiet = inviteOpen;
        if (quiet != multiesQuiet) {
            multiesQuiet = quiet;
            AppUi.style(continueMultiesButton, quiet ? AppUi.SECONDARY : AppUi.PRIMARY);
        }
        continueMultiesButton.setEnabled(!busy);
        welcomeRetry.setEnabled(!busy);
        say(welcomeNote, problem ? note : "");
        // A state is one short sentence, shown large. A longer explanation reads better smaller.
        float noteSize = problem && note.length() > 70 ? 18 : 22;
        if (welcomeNote.getTextSize() != noteSize * getResources().getDisplayMetrics().scaledDensity) welcomeNote.setTextSize(noteSize);
        say(welcomeBusy, busy ? busyNote : "");
        show(welcomeBusy, busy);
        show(welcomeRetry, problem && noteAction != RETRY_NONE && noteAction != RETRY_SIGN_IN);
        // After a refusal for a known workspace, the same button reads as what it does.
        say(continueMultiesButton, noteAction == RETRY_SIGN_IN && note != null && note.startsWith("You no longer have access")
                ? "Choose another workspace" : "Continue with Multies");
    }

    // The add-a-device code was the problem: its picture is the code's.
    private boolean addLinkProblem;

    private String busyNote = "";

    private void setBusy(boolean on, String words) {
        busy = on;
        busyNote = on ? words : "";
        refresh();
    }

    private void setNote(String words, int action) {
        note = words;
        noteAction = action;
        refresh();
    }

    private void askConfig() {
        if (config == CONFIG_ASKING) return;
        config = CONFIG_ASKING;
        String control = MultiesClient.control(this);
        MultiesClient.run(() -> mobile.Mobile.multiesConfig(control), (json, kind, sentence) -> {
            if (isFinishing() || isDestroyed()) return;
            if (json != null) {
                try {
                    JSONObject c = new JSONObject(json);
                    multiesUrl = c.optString("multies_url");
                    config = c.optBoolean("enabled") && !multiesUrl.isEmpty() ? CONFIG_ON : CONFIG_OFF;
                } catch (org.json.JSONException unreadable) {
                    config = CONFIG_FAILED;
                }
            } else {
                config = CONFIG_FAILED;
            }
            if (signInWanted) {
                signInWanted = false;
                if (config == CONFIG_ON) {
                    openMulties();
                    return;
                }
                setBusy(false, "");
                if (config == CONFIG_FAILED) {
                    setNote("busy".equals(kind) ? BUSY : unreachable(kind), RETRY_CONFIG);
                    return;
                }
            }
            refresh();
        });
    }

    // Continue with Multies: the config first if it is not known, then the browser.
    private void startSignIn() {
        if (busy || mode() != WELCOME) return;
        note = null;
        noteAction = RETRY_NONE;
        if (config == CONFIG_ON) {
            openMulties();
            return;
        }
        signInWanted = true;
        // The control server may be asleep and take a minute to wake. That is not a problem to show.
        setBusy(true, "Connecting\u2026");
        if (config != CONFIG_ASKING) askConfig();
    }

    private void openMulties() {
        setBusy(true, "Connecting\u2026");
        String dir = MultiesClient.stateDir(this), control = MultiesClient.control(this), url = multiesUrl, label = MultiesClient.deviceLabel(this);
        MultiesClient.run(() -> mobile.Mobile.multiesBeginSignIn(dir, control, url, label), (link, kind, sentence) -> {
            if (isFinishing() || isDestroyed()) return;
            setBusy(false, "");
            if (link == null) {
                if ("already-joined".equals(kind)) setNote("This phone is already set up. Open Settings and sign out first.", RETRY_NONE);
                else setNote(CANT_REACH, RETRY_CONFIG);
                return;
            }
            Intent browser = new Intent(Intent.ACTION_VIEW, android.net.Uri.parse(link)).addCategory(Intent.CATEGORY_BROWSABLE);
            try {
                startActivity(browser);
            } catch (android.content.ActivityNotFoundException none) {
                setNote("This phone has no web browser to open Multies in.", RETRY_NONE);
            }
        });
    }

    private void tryAgain() {
        if (busy) return;
        switch (noteAction) {
            case RETRY_CONFIG: case RETRY_SIGN_IN: startSignIn(); break;
            case RETRY_FINISH: finishSignInAgain(); break;
            case RETRY_ADD: if (addLink != null) addThisPhone(addLink); else startSignIn(); break;
            default: break;
        }
    }

    // No reply at all: offline when the phone has no connection, else Multies cannot be reached.
    private String unreachable(String kind) {
        return "unreachable".equals(kind) && !Connection.online(this) ? OFFLINE : CANT_REACH;
    }

    // The browser came back to mnet://multies/callback.
    private void onSignInAnswer(String link) {
        if (mode() != WELCOME) return;
        note = null;
        noteAction = RETRY_NONE;
        setBusy(true, "Connecting\u2026");
        String dir = MultiesClient.stateDir(this);
        MultiesClient.run(() -> mobile.Mobile.multiesCompleteSignIn(dir, link), this::onEnrolled);
    }

    private void finishSignInAgain() {
        setBusy(true, "Connecting\u2026");
        String dir = MultiesClient.stateDir(this);
        MultiesClient.run(() -> {
            if (!mobile.Mobile.multiesPendingSignIn(dir)) throw new Exception("no-attempt");
            return mobile.Mobile.multiesRetrySignIn(dir);
        }, (json, kind, sentence) -> {
            if (json == null && "no-attempt".equals(kind)) {
                // Nothing to finish any more: start again from Multies.
                setBusy(false, "");
                startSignIn();
                return;
            }
            onEnrolled(json, kind, sentence);
        });
    }

    // Where every enrollment ends, with its result or why it failed.
    private void onEnrolled(String json, String kind, String sentence) {
        if (isFinishing() || isDestroyed()) return;
        busy = false;
        busyNote = "";
        if (json != null) {
            try {
                MultiesClient.remember(this, json);
                if (multiesUrl != null && !multiesUrl.isEmpty()) prefs().edit().putString(MultiesClient.MULTIES_URL_KEY, multiesUrl).apply();
            } catch (org.json.JSONException unreadable) {
                setNote(CANT_REACH, RETRY_SIGN_IN);
                return;
            }
            addLink = null;
            note = null;
            noteAction = RETRY_NONE;
            prefs().edit().remove(LAST_WORKSPACE_KEY).apply();
            permissionRefused = false;
            afterJoin();
            return;
        }
        boolean adding = addLink != null;
        addLinkProblem = adding && "refused".equals(kind);
        switch (kind) {
            case "declined":
                // Sign-in cancelled: back on Welcome, nothing lost.
                setNote(null, RETRY_NONE);
                break;
            case "unreachable":
                setNote(unreachable(kind), adding ? RETRY_ADD : RETRY_FINISH);
                break;
            case "multies-unreachable":
                setNote(CANT_REACH, adding ? RETRY_ADD : RETRY_FINISH);
                break;
            case "busy":
                setNote(BUSY, adding ? RETRY_ADD : RETRY_FINISH);
                break;
            case "refused": {
                addLink = null;
                String last = adding ? "" : prefs().getString(LAST_WORKSPACE_KEY, "");
                prefs().edit().remove(LAST_WORKSPACE_KEY).apply();
                if (!last.isEmpty()) setNote("You no longer have access to " + last + ".", RETRY_SIGN_IN);
                else if (!sentence.isEmpty()) setNote(sentence, RETRY_SIGN_IN);
                else setNote(adding ? "This code no longer works. Make a new one in Multies." : "Multies did not let this phone join.", RETRY_SIGN_IN);
                break;
            }
            case "expired":
                setNote("That sign-in took too long. Continue with Multies to try again.", RETRY_SIGN_IN);
                break;
            case "not-enabled":
                config = CONFIG_OFF;
                setNote(null, RETRY_NONE);
                break;
            case "already-joined":
                setNote("This phone is already set up. Open Settings and sign out first.", RETRY_NONE);
                break;
            default:
                // An answer that was not for this phone, or was already used: nothing changed.
                addLink = null;
                setNote(null, RETRY_NONE);
                break;
        }
    }

    // This phone has a network now. The explanation comes once, then Android's prompt.
    private void afterJoin() {
        connected = false;
        refresh();
        if (mode() == HOME) requestVpn(true);
    }

    // ---- Add this phone with a code from Multies ----------------------------

    // The link of a Multies QR code, kept in memory while its question is open.
    private String addLink;

    private void askAboutAdd(String link) {
        if (MultiesLink.addCode(link) == null) {
            tell("That link can't add this phone to a workspace. Open it again from Multies.");
            return;
        }
        if (mode() != WELCOME) {
            tell("This phone is already in " + workspaceName() + ". To add it to another workspace, sign out in Settings first.");
            return;
        }
        addLink = link;
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("Add this phone to a Multies workspace?")
                .setMessage("It will join as " + MultiesClient.deviceLabel(this) + ". Only continue if you opened this from Multies yourself.")
                .setPositiveButton("Add", (d, w) -> addThisPhone(link))
                .setNegativeButton("Not now", (d, w) -> addLink = null)
                .create();
        dialog.setOnCancelListener(d -> addLink = null);
        if (openDialog != null) openDialog.dismiss();
        track(dialog, DIALOG_ADD);
        dialog.show();
    }

    private void addThisPhone(String link) {
        if (busy) return;
        addLink = link;
        note = null;
        noteAction = RETRY_NONE;
        setBusy(true, "Connecting\u2026");
        String dir = MultiesClient.stateDir(this), control = MultiesClient.control(this), label = MultiesClient.deviceLabel(this);
        MultiesClient.run(() -> mobile.Mobile.multiesAddDevice(dir, control, link, label), this::onEnrolled);
    }

    // ---- Leaving and coming back --------------------------------------------

    // Remembered across a leave, for "You no longer have access to NAME."
    static final String LAST_WORKSPACE_KEY = "last_workspace";
    // What to do once the leave started here has ended.
    private static final int AFTER_NOTHING = 0, AFTER_SIGN_IN = 1;
    private int afterLeave;

    private String workspaceName() {
        String ws = prefs().getString(MultiesClient.WORKSPACE_KEY, "").trim();
        if (!ws.isEmpty()) return ws;
        String network = prefs().getString("network", "").trim();
        return network.isEmpty() ? "your workspace" : network;
    }

    // Join again (removed) and Switch workspace: leave, then Continue with Multies.
    private void leaveThenSignIn() {
        if (LeaveNetwork.leaving()) return;
        if (alwaysOn && MnetVpnService.alive()) {
            tell("Android Settings controls this always-on connection. Turn off Always-on VPN for Mnet in Android Settings, then try again.");
            return;
        }
        afterLeave = AFTER_SIGN_IN;
        if (!LeaveNetwork.start(this)) return;
        refresh();
    }

    // Join again: "You no longer have access to NAME." names this workspace once, if Multies refuses.
    private void joinAgain() {
        if (LeaveNetwork.leaving()) return;
        prefs().edit().putString(LAST_WORKSPACE_KEY, workspaceName()).apply();
        leaveThenSignIn();
    }

    private void askToSwitchWorkspace() {
        if (!MultiesClient.enrolled(this) || mode() != HOME) return;
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle("Switch workspace?")
                .setMessage("This phone will leave " + workspaceName() + ". You can then choose another workspace in Multies.")
                .setPositiveButton("Switch", (d, w) -> leaveThenSignIn())
                .setNegativeButton("Cancel", null)
                .create();
        if (openDialog != null) openDialog.dismiss();
        track(dialog, DIALOG_SWITCH);
        dialog.show();
    }

    private void onLeaveEnded(int result) {
        int then = afterLeave;
        afterLeave = AFTER_NOTHING;
        if (result == LeaveNetwork.LEFT) {
            connected = false;
            alwaysOn = false;
            lastJson = null;
            problem = "";
            failureCode = "";
            firstJoinPending = false;
            permissionRefused = false;
            clearDevices();
            refresh();
            if (then == AFTER_SIGN_IN) startSignIn();
            return;
        }
        String latest = MnetVpnService.lastStatus();
        if (latest != null) {
            alwaysOn = MnetVpnService.lastAlwaysOn();
            render(latest);
        } else {
            refresh();
        }
        tell(result == LeaveNetwork.NOT_STOPPED
                ? "Mnet could not stop the connection, so this phone is still in " + workspaceName() + ". If Always-on VPN is on for Mnet in Android Settings, turn it off, then try again."
                : "Mnet could not finish removing this phone from " + workspaceName() + ". Try again.");
    }

    // ---- Connecting ---------------------------------------------------------

    // Join details from an invite or the manual form, held until the person agrees.
    private PendingJoin join;
    // Saved by a first join that has not reported back yet.
    private boolean firstJoinPending;
    private boolean permissionRefused;
    // A sentence for a VPN prompt Android could not show.
    private String permissionNote;
    private boolean vpnPromptOpen;
    // Set by a connect this page just sent: the cached status is older.
    private boolean awaitingService;
    private static final long SWITCH_GUARD_MS = 700;
    private long lastSwitchAt = Long.MIN_VALUE / 2;

    private boolean switchedJustNow() {
        return android.os.SystemClock.uptimeMillis() - lastSwitchAt < SWITCH_GUARD_MS;
    }

    private boolean joinedOnce() {
        return prefs().getBoolean(MnetVpnService.JOINED_KEY, false);
    }

    // The network this device is on, or nothing when it is on none. Details left
    // by a first join that never worked are not a network this device is on.
    private String joinedNetwork() {
        return joinedOnce() || connected || firstJoinPending ? prefs().getString("network", "").trim() : "";
    }

    // Saved when the server refused the invite or key of a device that has
    // never joined. Nothing saved is worth trying again then.
    private static final String NEEDS_INVITE_KEY = "needs_invite";

    // The invite or manual path: the data disclosure once, then Android's prompt.
    private void connect() {
        if (LeaveNetwork.leaving()) return;
        if (!prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false)) {
            showVpnDisclosure();
            return;
        }
        connectAfterDisclosure();
    }

    // An invite or manual setup reads the same explanation as a Multies join
    // before Android's prompt. Nothing is saved until Continue.
    private boolean explainingJoin;

    private void showVpnDisclosure() {
        explainingJoin = true;
        refresh();
        page.scrollTo(0, 0);
    }

    // Saves the held join details, which the person has now agreed to use.
    private void connectAfterDisclosure() {
        if (switchedJustNow() || vpnPromptOpen) return;
        PendingJoin j = join;
        if (j != null) {
            SharedPreferences.Editor ed = prefs().edit();
            ed.putString("server", j.server.trim());
            ed.putString("network", j.network.trim());
            ed.putString("authkey", j.key.trim());
            ed.putString("name", DeviceName.fit(j.name));
            // Sending internet traffic through another device does not exist yet, and
            // the VPN service refuses to start while a value is saved for it.
            ed.putString("exitnode", "");
            ed.remove(NEEDS_INVITE_KEY);
            // An invite network is not a Multies workspace.
            for (String key : new String[]{MultiesClient.MULTIES_KEY, MultiesClient.WORKSPACE_KEY, MultiesClient.OWNER_KEY,
                    MultiesClient.LABEL_KEY, MultiesClient.REMOVED_KEY, MultiesClient.OFF_KEY}) ed.remove(key);
            ed.apply();
            join = null;
            firstJoinPending = true;
        }
        requestVpn(true);
    }

    // asked: the person just did something that means "connect", so Android's
    // prompt may open. Otherwise a missing permission is shown, not prompted.
    private void requestVpn(boolean asked) {
        if (LeaveNetwork.leaving() || vpnPromptOpen) return;
        Intent consent;
        try {
            consent = VpnService.prepare(this);
        } catch (RuntimeException unavailable) {
            consent = null;
        }
        if (consent == null) {
            onActivityResult(1, RESULT_OK, null);
            return;
        }
        if (!asked) {
            permissionRefused = true;
            refresh();
            return;
        }
        vpnPromptOpen = true;
        try {
            startActivityForResult(consent, 1);
        } catch (android.content.ActivityNotFoundException missing) {
            // Some devices, work profiles and restricted users have no such screen.
            vpnPromptOpen = false;
            awaitingService = true;
            permissionRefused = true;
            permissionNote = "This device has no Android VPN permission screen for Mnet to open, so it cannot connect here. "
                    + "A work profile or device policy can remove it. Ask whoever manages this device, or use Mnet from your personal profile.";
            refresh();
        }
    }

    @Override
    protected void onActivityResult(int req, int res, Intent data) {
        if (UserCheck.onResult(this, req, res) || HomeCards.onActivityResult(this, req, res, data)) {
            showCards();
            return;
        }
        if (req != 1) return;
        vpnPromptOpen = false;
        if (res == RESULT_OK && prefs().getBoolean(MnetVpnService.VPN_DISCLOSURE_KEY, false) && !LeaveNetwork.leaving()) {
            lastSwitchAt = android.os.SystemClock.uptimeMillis();
            awaitingService = true;
            permissionRefused = false;
            permissionNote = null;
            connected = true;
            state = "joining";
            problem = "";
            failureCode = "";
            prefs().edit().remove(MultiesClient.OFF_KEY).apply();
            startService(new Intent(this, MnetVpnService.class));
            refresh();
        } else if (res != RESULT_OK) {
            // A refused prompt, and a prompt Android closed because another VPN
            // is locked on, both arrive here.
            awaitingService = true;
            permissionRefused = true;
            refresh();
        }
    }

    // Starts the connection by itself when it may: on a network, allowed, not
    // switched off, not stopped for a reason the person has to see first.
    private void keepRunning() {
        if (mode() != HOME || MnetVpnService.alive() || awaitingService || vpnPromptOpen) return;
        if (!problem.isEmpty()) return;
        String latest = MnetVpnService.lastStatus();
        if (latest != null && endedWithReason(latest)) return;
        requestVpn(false);
    }

    private static boolean endedWithReason(String json) {
        try {
            JSONObject st = new JSONObject(json);
            // A pause is waited out, not a reason the person has to see first.
            if ("paused".equals(st.optString("failure"))) return false;
            return "down".equals(st.optString("status")) && !st.optString("last_error").isEmpty();
        } catch (Exception unreadable) {
            return false;
        }
    }

    // ---- What the connection says -------------------------------------------

    // Words for the engine's failure codes (mobile/failure.go), each with the
    // next step. Null for a code this build does not know.
    static String failureText(String code) {
        switch (code) {
            // Shown on the main screens, so in their words: no server, key, relay, peer or address.
            case "server-unreachable": return "Mnet could not reach your network. Check this phone's internet connection, then tap Try again.";
            case "timeout": return "Your network took too long to answer. Check this phone's internet connection, then tap Try again.";
            case "device-refused": return "Your network refused this phone. Ask whoever runs it to check that it is still allowed, then tap Try again.";
            case "key-rejected": return "The invite was not accepted. It may have been used already or have expired. Ask whoever invited you for a new invite link, then open it on this phone.";
            case "network-not-found": return "There is no network with that name. Check the network name in Settings, under Advanced, then tap Try again.";
            case "approval-denied": return "The request to add this phone was declined or removed. Ask whoever runs your network, then tap Try again to ask again.";
            case "server-busy": return "Your network is busy. Wait a minute, then tap Try again.";
            case "server-error": return "Your network had a problem. Wait a minute, then tap Try again. If it keeps happening, tell whoever runs it.";
            case "request-rejected": return "Your network did not accept this phone's details. Check the device name in Settings, under Advanced (lowercase letters, numbers and dashes), then tap Try again.";
            default: return null;
        }
    }

    // Codes the VPN service sends with a sentence it wrote for the person.
    static boolean writtenForThePerson(String code) {
        return "setup".equals(code) || "vpn-refused".equals(code) || "dns-unavailable".equals(code)
                || "approval-timeout".equals(code) || "busy".equals(code);
    }

    private void render(String json) {
        JSONObject st;
        try {
            st = new JSONObject(json);
        } catch (Exception unreadable) {
            // Never print a status this page could not read: it is engine data.
            return;
        }
        paused = st.optBoolean("paused", false) && MultiesClient.enrolled(this);
        // A pause keeps the last list: the person's place stays where it was.
        if (!paused) lastJson = json;
        state = paused ? "paused" : st.optString("status");
        boolean starting = "joining".equals(state) || "preparing".equals(state);
        boolean up = "up".equals(state);
        boolean waiting = "waiting-approval".equals(state) || paused;
        boolean expired = "key-expired".equals(state);
        String raw = st.optString("last_error");
        failureCode = st.optString("failure");
        // A phone that joined through Multies and is no longer known: it was
        // removed, or the server lost its state. Only Join again brings it back.
        if (MultiesClient.enrolled(this) && (st.optBoolean("removed") || "device-removed".equals(failureCode))) {
            prefs().edit().putBoolean(MultiesClient.REMOVED_KEY, true).apply();
        }
        if ("paused".equals(failureCode) && MultiesClient.enrolled(this)) {
            // The control server cannot check Multies right now (contract L.7). Wait, then start again.
            paused = true;
            state = "paused";
            retryAfterPause();
        }
        problem = "";
        if (!raw.isEmpty() && !up && !starting && !waiting && !expired && !paused) {
            if (writtenForThePerson(failureCode)) problem = raw;
            else {
                String known = failureText(failureCode);
                problem = known != null ? known : "Mnet could not connect. Tap Try again. If it keeps failing, show the details in Settings to your network administrator.";
            }
        }
        connected = up || starting || waiting || expired;
        if (!connected) {
            if ("key-rejected".equals(failureCode) && !joinedOnce() && !prefs().getBoolean(NEEDS_INVITE_KEY, false)) {
                prefs().edit().putBoolean(NEEDS_INVITE_KEY, true).apply();
            }
            if (firstJoinPending && !joinedOnce()) {
                // A first join that did not work: back to the way in, with why.
                firstJoinPending = false;
                note = problem.isEmpty() ? null : problem;
                noteAction = RETRY_NONE;
                inviteOpen = true;
            }
        }
        refresh();
    }

    private void showStatus() {
        boolean online = Connection.online(this);
        boolean up = "up".equals(state);
        boolean starting = state.isEmpty() || "joining".equals(state) || "preparing".equals(state);
        String ws = workspaceName();
        String title, hint = "", button = null;
        int dot, icon = R.drawable.ic_info;
        if (!online) {
            dot = AppUi.offlineGrey();
            title = "Offline \u00b7 " + ws;
            hint = OFFLINE;
            icon = R.drawable.ic_wifi_off;
        } else if (paused) {
            dot = AppUi.WARNING;
            title = "Connecting\u2026";
            hint = CHECKING;
            icon = R.drawable.ic_cloud_off;
        } else if (up) {
            dot = AppUi.SUCCESS_DOT;
            title = "Connected \u00b7 " + ws;
            if (alwaysOn) hint = "Android Settings controls this always-on connection.";
        } else if ("waiting-approval".equals(state)) {
            dot = AppUi.WARNING;
            title = "Approval needed";
            hint = "An administrator needs to approve this phone before it can reach other devices.";
            button = "View approval details";
        } else if ("key-expired".equals(state)) {
            dot = AppUi.WARNING;
            title = "Access expired";
            hint = "This phone's access to the network has expired. Ask your network administrator to renew it.";
        } else if (!problem.isEmpty()) {
            dot = AppUi.offlineGrey();
            title = "Not connected";
            hint = problem;
            button = "Try again";
        } else if (starting || connected || awaitingService || MnetVpnService.alive() || lastJson == null) {
            dot = AppUi.WARNING;
            title = "Connecting\u2026";
        } else {
            // Stopped without a reason, for example by Android. Nothing is running.
            dot = AppUi.offlineGrey();
            title = "Not connected";
            button = "Try again";
        }
        AppUi.dotColor(statusDot, dot);
        say(statusTitle, title);
        say(statusHint, hint);
        statusIcon.setImageResource(icon);
        show(statusCard, !hint.isEmpty() || button != null);
        show(statusHint, !hint.isEmpty());
        show(statusIcon, !hint.isEmpty());
        if (button != null) say(statusButton, button);
        show(statusButton, button != null);
        boolean switchable = MultiesClient.enrolled(this) && up;
        show(statusChevron, switchable);
        statusPill.setClickable(switchable);
        // The whole pill is read as one: "Connected · Fintex. Double-tap to switch workspace."
        statusPill.setContentDescription(switchable ? title + ". Tap to switch workspace." : title);
    }

    // ---- The device list ----------------------------------------------------

    private String devicesShown;
    private final java.util.Map<String, TeamList.Device> listed = new java.util.HashMap<>();
    private long lastViewAt = Long.MIN_VALUE / 2;
    // This phone, as its own row and sheet.
    private TeamList.Device self;

    private void clearDevices() {
        myRows.removeAllViews();
        teamRows.removeAllViews();
        listed.clear();
        devicesShown = null;
        search.setText("");
    }

    // The engine reports every second. A report that says what the list
    // already shows touches no view, so focus and a screen reader's place stay
    // where the person left them.
    private void showDevices() {
        JSONObject st = null;
        try {
            if (lastJson != null) st = new JSONObject(lastJson);
        } catch (Exception unreadable) {
        }
        boolean up = st != null && "up".equals(st.optString("status"));
        boolean workspace = MultiesClient.enrolled(this);
        // In a workspace, a device this person may do nothing with is never listed.
        java.util.List<TeamList.Device> all = up ? TeamList.devices(st, workspace) : new java.util.ArrayList<>();
        show(search, all.size() > TeamList.SEARCH_ABOVE);
        String query = search.getVisibility() == View.VISIBLE ? search.getText().toString().trim() : "";
        String selfOwner = TeamList.selfOwner(st);
        java.util.List<TeamList.Group> groups = TeamList.groups(all, selfOwner, query);
        long now = System.currentTimeMillis();
        String label = selfLabel(st);
        // Offline, this phone is not connected whatever the last status said.
        boolean selfUp = up && Connection.online(this);
        String selfSub = selfUp ? "This phone" + alwaysState() : "This phone \u00b7 not connected";
        StringBuilder signature = new StringBuilder(query).append('\n').append(label).append(selfSub).append(statusUnknown()).append('\n');
        for (TeamList.Group g : groups) {
            signature.append('#').append(g.title).append('\n');
            for (TeamList.Device d : g.devices) signature.append(d.key()).append('|').append(d.label).append('|').append(TeamList.rowText(d, g.mine, now)).append('|').append(d.alwaysForMe).append('\n');
        }
        int own = 0, others = 0;
        for (TeamList.Device d : all) { if (!selfOwner.isEmpty() && selfOwner.equals(d.ownerId)) own++; else others++; }
        // Only this phone so far, and nothing shared with this person yet, each say so.
        show(emptyCard, up && (workspace ? own == 0 && query.isEmpty() : all.isEmpty()));
        show(noneShared, up && workspace && others == 0 && query.isEmpty());
        // The rows stay as they are when they would read the same, but what a
        // row opens (its sheet and Details, such as the route) is the latest report.
        listed.clear();
        for (TeamList.Group g : groups) for (TeamList.Device d : g.devices) listed.put(d.key(), d);
        if (signature.toString().equals(devicesShown)) return;
        devicesShown = signature.toString();
        listed.clear();
        myRows.removeAllViews();
        teamRows.removeAllViews();
        // This phone leads My devices.
        addSelfRow(st, label, selfUp, selfSub);
        for (TeamList.Group g : groups) {
            if (g.mine) {
                for (TeamList.Device d : g.devices) addDeviceRow(myRows, d, now, true);
                continue;
            }
            if (g.devices.isEmpty()) continue;
            boolean person = !"Devices".equals(g.title);
            // What other people shared with this one (the prototype's Shared with me).
            if (teamRows.getChildCount() == 0 || !person) AppUi.section(teamRows, person ? SHARED_WITH_ME : "Devices");
            LinearLayout card = AppUi.group(teamRows);
            if (teamRows.getChildCount() > 2) ((LinearLayout.LayoutParams) card.getLayoutParams()).topMargin = dp(12);
            if (person) personHead(card, g);
            for (TeamList.Device d : g.devices) addDeviceRow(card, d, now, false);
        }
        for (TeamList.Group g : groups) for (TeamList.Device d : g.devices) listed.put(d.key(), d);
    }

    // A person's name and initial at the top of their group, with how many devices.
    private void personHead(LinearLayout card, TeamList.Group g) {
        LinearLayout head = AppUi.row(this);
        head.setTag(PERSON_TAG);
        head.setPadding(dp(16), dp(14), dp(16), dp(4));
        String key = g.devices.isEmpty() ? g.title : g.devices.get(0).ownerId;
        head.addView(AppUi.avatar(this, g.title, key, 28));
        TextView name = new TextView(this);
        name.setText(g.title);
        name.setTextSize(15);
        name.setTextColor(AppUi.INK);
        name.setTypeface(android.graphics.Typeface.create("sans-serif-medium", android.graphics.Typeface.NORMAL));
        if (android.os.Build.VERSION.SDK_INT >= 28) name.setAccessibilityHeading(true);
        LinearLayout.LayoutParams nl = new LinearLayout.LayoutParams(0, -2, 1);
        nl.setMarginStart(dp(10));
        head.addView(name, nl);
        TextView count = new TextView(this);
        int n = g.devices.size();
        count.setText(n == 1 ? "1 device" : n + " devices");
        count.setTextSize(13);
        count.setTextColor(AppUi.MUTED);
        head.addView(count);
        card.addView(head, new LinearLayout.LayoutParams(-1, -2));
    }

    static final String ROW_TAG = "device-row", PERSON_TAG = AppUi.HEAD;

    private String selfLabel(JSONObject st) {
        String label = prefs().getString(MultiesClient.LABEL_KEY, "");
        if (label.isEmpty() && st != null) {
            JSONObject me = st.optJSONObject("self");
            if (me != null) label = me.optString("device_name");
        }
        if (label.isEmpty()) label = prefs().getString("name", "");
        return label;
    }

    // What Always allow is doing on this phone, after "This phone".
    private String alwaysState() {
        if (!MultiesClient.enrolled(this)) return "";
        SharingView v = SharingStore.view();
        if (v.always.isEmpty()) return "";
        return v.paused ? " \u00b7 Always allow paused" : !HostSessionService.isHosting() ? " \u00b7 Sharing stopped"
                : v.onHold() ? " \u00b7 Always allow on hold" : " \u00b7 Always allow on";
    }

    private void addSelfRow(JSONObject st, String label, boolean up, String sub) {
        AppUi.Row r = AppUi.listRow(myRows, R.drawable.ic_phone, label, sub, true);
        r.icon.setTag("phone");
        r.view.setTag(ROW_TAG);
        r.dot.setVisibility(up ? View.VISIBLE : View.GONE);
        AppUi.dotColor(r.dot, AppUi.SUCCESS_DOT);
        if (!up) dim(r);
        String address = st == null ? "" : st.optString("ipv4");
        try {
            self = new TeamList.Device(new JSONObject().put("name", prefs().getString("name", "")).put("device_name", label)
                    .put("ipv4", address).put("online", up).put("platform", "android"));
        } catch (org.json.JSONException impossible) {
            self = null;
        }
        r.view.setContentDescription(label + ", this phone" + (up ? ", connected" : ", not connected") + sub.replace("This phone", "").replace(" \u00b7 ", ", ").replace(", not connected", ""));
        // In a workspace this phone has a page of its own: who can use it, Always allow, history.
        AppUi.clickable(r.view, () -> {
            if (MultiesClient.enrolled(this)) startActivity(new Intent(this, DeviceActivity.class));
            else openSheet(null);
        });
    }

    private static int platformIcon(String platform) {
        switch (TeamList.shape(platform)) {
            case "phone": return R.drawable.ic_phone;
            case "laptop": return R.drawable.ic_laptop;
            default: return R.drawable.ic_devices;
        }
    }

    // Why nobody's state can be known now, or null when it can. While Mnet is
    // offline, paused, or its map ran out, the list is the one last seen.
    private String statusUnknown() {
        if (!Connection.online(this)) return OFFLINE;
        if (paused) return "Mnet is checking with Multies. Try again in a moment.";
        return null;
    }
    static final String STATUS_UNAVAILABLE = "Status unavailable";

    private void dim(AppUi.Row r) {
        if (r.iconBox != null) r.iconBox.setAlpha(0.45f);
        r.title.setAlpha(0.45f);
    }

    private void addDeviceRow(LinearLayout into, TeamList.Device d, long now, boolean own) {
        // While Mnet cannot know, no device is called Online.
        boolean unknown = statusUnknown() != null;
        String seen = unknown ? STATUS_UNAVAILABLE : TeamList.rowText(d, own, now);
        AppUi.Row r = AppUi.listRow(into, platformIcon(d.platform), d.label, seen, true);
        r.icon.setTag(TeamList.shape(d.platform));
        r.view.setTag(ROW_TAG);
        r.dot.setVisibility(d.online && !unknown ? View.VISIBLE : View.GONE);
        AppUi.dotColor(r.dot, AppUi.SUCCESS_DOT);
        // Offline is greyed, and still opens its details.
        if (!d.online && !unknown) dim(r);
        String owner = d.ownerName.isEmpty() ? "" : ", " + d.ownerName;
        r.view.setContentDescription(d.label + owner + ", " + seen.toLowerCase(java.util.Locale.ROOT));
        AppUi.clickable(r.view, () -> openSheet(d.key()));
    }

    // The sheet for one device: View screen, Copy address, Details. Null is this phone.
    private android.app.Dialog sheet;

    private void openSheet(String key) {
        TeamList.Device d = key == null ? self : listed.get(key);
        if (d == null) return;
        boolean mine = key == null;
        if (sheet != null) sheet.dismiss();
        LinearLayout content = AppUi.column(this);
        View handle = new View(this);
        android.graphics.drawable.GradientDrawable hg = new android.graphics.drawable.GradientDrawable();
        hg.setColor(AppUi.LINE);
        hg.setCornerRadius(dp(3));
        handle.setBackground(hg);
        handle.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        LinearLayout.LayoutParams hl = new LinearLayout.LayoutParams(dp(36), dp(5));
        hl.gravity = android.view.Gravity.CENTER_HORIZONTAL;
        hl.bottomMargin = dp(16);
        content.addView(handle, hl);
        LinearLayout head = AppUi.row(this);
        content.addView(head, new LinearLayout.LayoutParams(-1, -2));
        View box = iconBox(platformIcon(d.platform), 56, AppUi.FILL, AppUi.INK);
        head.addView(box);
        LinearLayout words = AppUi.column(this);
        LinearLayout.LayoutParams wl = new LinearLayout.LayoutParams(0, -2, 1);
        wl.setMarginStart(dp(14));
        head.addView(words, wl);
        TextView title = AppUi.heading(words, d.label, 20);
        LinearLayout subLine = AppUi.row(this);
        words.addView(subLine, new LinearLayout.LayoutParams(-1, -2));
        String unknown = mine ? null : statusUnknown();
        if (d.online && unknown == null) {
            View dot = AppUi.dot(this, AppUi.SUCCESS_DOT);
            LinearLayout.LayoutParams dl = new LinearLayout.LayoutParams(dp(8), dp(8));
            dl.setMarginEnd(dp(6));
            subLine.addView(dot, dl);
        }
        TextView sub = new TextView(this);
        String kind = TeamList.kind(d.platform);
        String who = mine ? "This phone" : !d.ownerName.isEmpty() ? d.ownerName : kind;
        String seenText = unknown != null ? STATUS_UNAVAILABLE : TeamList.seen(d, System.currentTimeMillis());
        sub.setText(who.isEmpty() ? seenText : who + " \u00b7 " + seenText);
        sub.setTextSize(15);
        sub.setTextColor(AppUi.MUTED);
        subLine.addView(sub, new LinearLayout.LayoutParams(0, -2, 1));
        if (!mine) {
            Button view = AppUi.button(content, "View screen", AppUi.PRIMARY);
            view.setId(R.id.sheet_view_button);
            ((LinearLayout.LayoutParams) view.getLayoutParams()).topMargin = dp(20);
            AppUi.leadIcon(view, R.drawable.ic_eye);
            view.setEnabled(d.viewable() && unknown == null);
            view.setContentDescription("View the screen of " + d.label);
            view.setOnClickListener(v -> viewScreen(d.key()));
            // What happens when it is opened, or why it cannot be: the prototype's line under View screen.
            boolean own = !d.ownerId.isEmpty() && d.ownerId.equals(selfOwner());
            String line = unknown != null ? unknown : TeamList.hint(d, own, UserCheck.canConfirm(this));
            TextView why = AppUi.text(content, line, 14, AppUi.MUTED, false);
            why.setId(R.id.sheet_view_reason);
            why.setGravity(android.view.Gravity.CENTER_HORIZONTAL);
            ((LinearLayout.LayoutParams) why.getLayoutParams()).topMargin = dp(8);
            why.setVisibility(line.isEmpty() ? View.GONE : View.VISIBLE);
        }
        LinearLayout rows = AppUi.column(this);
        LinearLayout.LayoutParams rl = new LinearLayout.LayoutParams(-1, -2);
        rl.topMargin = dp(12);
        content.addView(rows, rl);
        AppUi.Row copy = AppUi.listRow(rows, R.drawable.ic_copy, "Copy address", null, false);
        copy.view.setId(R.id.sheet_copy_button);
        copy.view.setPadding(dp(4), dp(10), dp(4), dp(10));
        copy.view.setContentDescription("Copy address");
        AppUi.clickable(copy.view, () -> {
            android.content.ClipboardManager clipboard = (android.content.ClipboardManager) getSystemService(CLIPBOARD_SERVICE);
            if (clipboard != null) clipboard.setPrimaryClip(android.content.ClipData.newPlainText(d.label, d.address));
            android.widget.Toast.makeText(this, "Copied", android.widget.Toast.LENGTH_SHORT).show();
            sheet.dismiss();
        });
        AppUi.Row details = AppUi.listRow(rows, R.drawable.ic_info, "Details", null, true);
        details.view.setId(R.id.sheet_details_button);
        details.view.setPadding(dp(4), dp(10), dp(4), dp(10));
        details.view.setContentDescription("Details");
        AppUi.clickable(details.view, () -> showDetails(d));
        sheet = AppUi.sheet(this, content);
        sheet.show();
    }

    private String selfOwner() {
        try {
            return lastJson == null ? "" : TeamList.selfOwner(new JSONObject(lastJson));
        } catch (Exception unreadable) {
            return "";
        }
    }

    private void viewScreen(String key) {
        // The second tap of a double tap would open a second session.
        long now = android.os.SystemClock.uptimeMillis();
        if (now - lastViewAt < SWITCH_GUARD_MS) return;
        TeamList.Device current = listed.get(key);
        if (current == null || !current.viewable() || statusUnknown() != null) return;
        lastViewAt = now;
        // A device that opens without asking: the person confirms it is them first,
        // and only then may the dial say so to the host.
        if (TeamList.confirmFirst(current, UserCheck.canConfirm(this))) {
            UserCheck.ask(this, "To open " + current.label, () -> openViewer(current, true));
            return;
        }
        openViewer(current, false);
    }

    private void openViewer(TeamList.Device current, boolean verified) {
        if (sheet != null) sheet.dismiss();
        startActivity(new Intent(this, ViewerActivity.class)
                .putExtra("peer_ip", networkAddress(current.address)).putExtra("peer_name", current.name)
                .putExtra(ViewerActivity.EXTRA_OWNER, current.ownerName.isEmpty() ? current.label : current.ownerName)
                .putExtra(ViewerActivity.EXTRA_DEVICE, current.label)
                .putExtra(ViewerActivity.EXTRA_VERIFIED, verified));
    }

    // Under Details, the words the main screens leave out are fine.
    private void showDetails(TeamList.Device d) {
        StringBuilder b = new StringBuilder();
        b.append("Name: ").append(d.label).append('\n');
        if (!d.ownerName.isEmpty()) b.append("Owner: ").append(d.ownerName).append('\n');
        String kind = TeamList.kind(d.platform);
        if (!kind.isEmpty()) b.append("Type: ").append(kind).append('\n');
        b.append("Mnet address: ").append(d.address).append('\n');
        b.append("Network name: ").append(d.name).append('\n');
        b.append("Connection: ").append(!d.online ? "offline" : d.relay ? "relayed through the Mnet server" : "direct").append('\n');
        b.append("Status: ").append(TeamList.seen(d, System.currentTimeMillis()));
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setTitle(d.label).setMessage(b.toString()).setPositiveButton("OK", null).create();
        if (sheet != null) sheet.dismiss();
        dialog.show();
    }

    // Only this phone so far: Multies is where another device is added.
    private void addADevice() {
        // The Multies this phone signed in through. Its Devices page is where another device is added.
        String multies = prefs().getString(MultiesClient.MULTIES_URL_KEY, "");
        if (multies.isEmpty() && multiesUrl != null) multies = multiesUrl;
        if (multies.isEmpty()) multies = "https://multies.si";
        // The Devices page of the Multies app (route /app/devices in Multies' web router).
        String url = MultiesClient.enrolled(this) ? multies + "/app/devices" : prefs().getString("server", "");
        if (url.isEmpty()) return;
        try {
            startActivity(new Intent(Intent.ACTION_VIEW, android.net.Uri.parse(url)).addCategory(Intent.CATEGORY_BROWSABLE));
        } catch (android.content.ActivityNotFoundException none) {
            tell("Open " + url + " on another device to add it.");
        }
    }

    // Pull to refresh: ask the engine for a fresh list now.
    private void refreshNow() {
        if (mode() != HOME) return;
        refreshNote.setVisibility(View.VISIBLE);
        if (MnetVpnService.alive()) startService(new Intent(this, MnetVpnService.class).setAction(MnetVpnService.ACTION_REFRESH));
        else keepRunning();
        later.postDelayed(() -> refreshNote.setVisibility(View.GONE), 1500);
    }

    // ---- Show my screen now -------------------------------------------------

    private static final String NOTIFICATIONS_ASKED_KEY = "notifications_asked";

    // Notifications are asked for once, here, where they are first needed: a
    // request to view this screen arrives as one while Mnet is in the background.
    private void shareMyScreen() {
        if (android.os.Build.VERSION.SDK_INT >= 33 && !prefs().getBoolean(NOTIFICATIONS_ASKED_KEY, false)
                && checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) != android.content.pm.PackageManager.PERMISSION_GRANTED) {
            prefs().edit().putBoolean(NOTIFICATIONS_ASKED_KEY, true).apply();
            // The sharing page opens once the person has answered, so the question is not hidden behind it.
            requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS}, NOTIFICATIONS_FOR_SHARING);
            return;
        }
        startActivity(new Intent(this, HostingActivity.class));
    }

    private static final int NOTIFICATIONS_FOR_SHARING = 2;

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code == NOTIFICATIONS_FOR_SHARING) startActivity(new Intent(this, HostingActivity.class));
    }

    // ---- Battery ------------------------------------------------------------

    // One UI and other Android builds end a background app to save battery,
    // and the VPN goes with it. Mnet asks for no exemption. After a run that
    // ended without a stop, one card says so once, with where the setting is.
    private boolean batteryDismissed;
    static final String BATTERY_SHOWN_KEY = "battery_card_shown";

    // Android's own Restricted battery setting for Mnet (Android 9 and later),
    // which stops its background work. "Optimized", the default for every app,
    // is not a restriction: a run that ended there (a Force stop, for one) is
    // not explained as one. Below Android 9 there is no such setting.
    private boolean batteryRestricted() {
        if (android.os.Build.VERSION.SDK_INT < 28) return false;
        android.app.ActivityManager activities = (android.app.ActivityManager) getSystemService(ACTIVITY_SERVICE);
        return activities != null && activities.isBackgroundRestricted();
    }

    static String batteryAdvice() {
        String steps = "To keep the connection running, open Mnet's battery settings and choose Unrestricted.";
        // One UI has a second list that overrides the choice above.
        if ("samsung".equalsIgnoreCase(android.os.Build.MANUFACTURER)) {
            steps += " On a Samsung phone, also open Settings, then Battery, then Background usage limits, and remove Mnet from Sleeping apps and Deep sleeping apps if it is listed.";
        }
        return steps;
    }

    private void showBattery(boolean home) {
        boolean show = home && !batteryDismissed && batteryRestricted() && prefs().getBoolean(MnetVpnService.INTERRUPTED_KEY, false);
        if (show) {
            say(batteryText, "The last connection ended without being switched off in Mnet. Android can close an app in the background to save battery, and battery use is restricted for Mnet on this phone. " + batteryAdvice());
            if (!prefs().getBoolean(BATTERY_SHOWN_KEY, false)) prefs().edit().putBoolean(BATTERY_SHOWN_KEY, true).apply();
        }
        show(batteryCard, show);
    }

    private void forgetInterruptedRun() {
        if (prefs().contains(MnetVpnService.INTERRUPTED_KEY)) prefs().edit().remove(MnetVpnService.INTERRUPTED_KEY).apply();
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
        SharedPreferences prefs = prefs();
        if (!MnetVpnService.alive() && prefs.contains(MnetVpnService.RUN_MARK_KEY)) {
            // No run of this process holds the mark, so no stop of ours cleared it.
            // A mark from before a restart of the phone ended with the phone.
            int boot = VpnPlatform.bootCount(this);
            SharedPreferences.Editor edit = prefs.edit().remove(MnetVpnService.RUN_MARK_KEY);
            if (boot > 0 && prefs.getInt(MnetVpnService.RUN_MARK_KEY, 0) == boot) edit.putBoolean(MnetVpnService.INTERRUPTED_KEY, true);
            edit.apply();
        }
        // Background use is allowed, or the card was shown once already: nothing to advise.
        if (!batteryRestricted() || prefs.getBoolean(BATTERY_SHOWN_KEY, false) && batteryCard.getVisibility() != View.VISIBLE) forgetInterruptedRun();
    }

    // ---- Invite links (unchanged in behaviour) -------------------------------

    // The engine dials only an IPv4 address inside the private network's own
    // range, 100.64.0.0/10. Returns it in plain form, or null.
    static String networkAddress(String typed) {
        if (typed == null || !typed.matches("[0-9]{1,3}(\\.[0-9]{1,3}){3}")) return null;
        String[] part = typed.split("\\.");
        int[] n = new int[4];
        for (int i = 0; i < 4; i++) {
            n[i] = Integer.parseInt(part[i]);
            if (n[i] > 255) return null;
        }
        if (n[0] != 100 || n[1] < 64 || n[1] > 127) return null;
        return n[0] + "." + n[1] + "." + n[2] + "." + n[3];
    }

    private static final String STATE_INVITE_OPEN = "invite_open", STATE_DIALOG = "open_dialog", STATE_TOLD = "told_text";
    private static final String STATE_PERMISSION_REFUSED = "permission_refused", STATE_BATTERY_DISMISSED = "battery_dismissed";
    private static final String DIALOG_TOLD = "told", DIALOG_INVITE = "invite",
            DIALOG_REFUSED = "invite_refused", DIALOG_ADD = "add", DIALOG_SWITCH = "switch", DIALOG_STOPPED = "stopped";
    private static final String STATE_STOPPED_WHO = "stopped_who";
    private String toldText;

    // What must outlive a rotation but must never be written to the state
    // Android saves to disk: an invite and its one-time key, an add link, and
    // what the page is in the middle of. After Android has ended the app this
    // is gone, and the person opens the link again.
    private static final class Kept {
        Invite held, asked;
        String inviteText, addLink, multiesUrl, note;
        PendingJoin join;
        int config, noteAction;
        boolean firstJoinPending, permissionRefused, batteryDismissed, explainingJoin;
    }
    private Invite keptAsked;

    @Override
    public Object onRetainNonConfigurationInstance() {
        Kept kept = new Kept();
        kept.held = heldInvite;
        kept.inviteText = heldInvite == null ? inviteLink.getText().toString() : "";
        if (openDialog != null && openDialog.isShowing() && DIALOG_INVITE.equals(openDialogKind)) kept.asked = askedInvite;
        kept.join = join;
        kept.explainingJoin = explainingJoin && join != null;
        kept.addLink = addLink;
        kept.config = config == CONFIG_ASKING ? CONFIG_UNKNOWN : config;
        kept.multiesUrl = multiesUrl;
        kept.note = note;
        kept.noteAction = noteAction;
        kept.firstJoinPending = firstJoinPending;
        kept.permissionRefused = permissionRefused;
        kept.batteryDismissed = batteryDismissed;
        return kept;
    }

    // The one dialog of this page that is open, if any. Rotation, a fold or a
    // font-size change recreates the page. The dialog in use is shown again.
    private android.app.AlertDialog openDialog;
    private String openDialogKind;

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
        out.putBoolean(STATE_INVITE_OPEN, inviteOpen);
        out.putBoolean(STATE_PERMISSION_REFUSED, permissionRefused);
        out.putBoolean(STATE_BATTERY_DISMISSED, batteryDismissed);
        if (openDialog != null && openDialog.isShowing()) {
            out.putString(STATE_DIALOG, openDialogKind);
            if (DIALOG_TOLD.equals(openDialogKind)) out.putString(STATE_TOLD, toldText);
            if (DIALOG_STOPPED.equals(openDialogKind)) out.putString(STATE_STOPPED_WHO, stoppedWho);
        }
    }

    @Override
    protected void onRestoreInstanceState(Bundle saved) {
        super.onRestoreInstanceState(saved);
        String kind = saved.getString(STATE_DIALOG);
        // Shown again for the person to answer. Never answered for them.
        if (DIALOG_REFUSED.equals(kind)) showInvite(null);
        else if (DIALOG_TOLD.equals(kind)) tell(saved.getString(STATE_TOLD, ""));
        // The invite and the add link are not in the saved state. Without them there is nothing to ask.
        else if (DIALOG_INVITE.equals(kind) && keptAsked != null) showInvite(keptAsked);
        else if (DIALOG_ADD.equals(kind) && addLink != null) askAboutAdd(addLink);
        else if (DIALOG_SWITCH.equals(kind)) askToSwitchWorkspace();
        else if (DIALOG_STOPPED.equals(kind)) { stoppedWho = saved.getString(STATE_STOPPED_WHO); track(HomeCards.stopped(this, stoppedWho), DIALOG_STOPPED); }
        else if (kind != null && kind.startsWith("notme:")) {
            for (SharingView.Notice n : SharingStore.view().shownNotices()) {
                if (("notme:" + n.id).equals(kind)) track(HomeCards.askNotMe(this, n, this::track), kind);
            }
        }
        keptAsked = null;
    }

    @Override
    protected void onDestroy() {
        // Closing with the page is not an answer, and a window must not outlive its page.
        if (openDialog != null) openDialog.dismiss();
        if (sheet != null) sheet.dismiss();
        UserCheck.closed(this);
        later.removeCallbacksAndMessages(null);
        super.onDestroy();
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

    // An intent this page was opened with and has not answered yet.
    private Intent opened;
    private boolean inFront;

    // Any app or web page can open this page with a link. Whatever it holds,
    // all it leads to is a question for the person, or a sign-in this phone started.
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
        opened = intent;
        if (inFront) answerOpened();
    }

    private void answerOpened() {
        Intent intent = opened;
        opened = null;
        if (intent == null) return;
        String action = intent.getAction();
        if (ACTION_OPEN_INVITE.equals(action)) {
            if (mode() == WELCOME) openInvite();
            return;
        }
        if (ACTION_MANUAL_JOIN.equals(action)) {
            PendingJoin typed = PendingJoin.take();
            if (typed != null && mode() == WELCOME) {
                join = typed;
                connect();
            }
            return;
        }
        if (ACTION_SWITCH_WORKSPACE.equals(action)) {
            askToSwitchWorkspace();
            return;
        }
        if (ACTION_TURN_ON.equals(action)) {
            if (mode() == HOME || mode() == PERMISSION) requestVpn(true);
            return;
        }
        String link = linkIn(intent);
        if (link == null) return;
        if (MultiesLink.multies(link)) {
            int kind = MultiesLink.kind(link);
            // Only the answer to a sign-in this phone started is used, and the
            // Go side checks it belongs to that sign-in. Anything else changes nothing.
            if (kind == MultiesLink.CALLBACK) onSignInAnswer(link);
            else if (kind == MultiesLink.ADD) askAboutAdd(link);
            else if (link.startsWith("mnet://multies/add")) askAboutAdd(link);
            return;
        }
        Invite invite = null;
        try {
            invite = Invite.parse(link);
        } catch (IllegalArgumentException refused) {
            // Told below, without repeating what the link held.
        }
        showInvite(invite);
    }

    private String joinName() {
        String typed = prefs().getString("name", "");
        return DeviceName.fit(typed.isEmpty() ? android.os.Build.MODEL : typed);
    }

    private static boolean sameServer(String saved, String invited) {
        return saved.trim().replaceAll("/+$", "").equalsIgnoreCase(invited);
    }

    // Asks about an invite. Reading one changes nothing: only the person's
    // answer does, and the key it carries is never put on screen.
    private void showInvite(Invite invite) {
        if (invite != null && LeaveNetwork.leaving()) {
            if (openDialog != null) openDialog.dismiss();
            tell("Mnet is removing this phone from " + workspaceName() + ". Open the invite again when that is done.");
            return;
        }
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
        } else if (MultiesClient.enrolled(this) || !joined.equals(invite.network) || !sameServer(prefs().getString("server", ""), invite.server)) {
            // The engine keeps one identity for one network. Nothing is written over it.
            ask.setMessage("This device is already in " + workspaceName() + ". A device can be on one network at a time. To move this one, open Settings, then Sign out. After that, open the invite again.")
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

    // The person agreed. The disclosure and Android prompt follow; the details
    // are saved only after those.
    private void useInvite(Invite invite) {
        if (connected || LeaveNetwork.leaving()) return;
        join = new PendingJoin(invite.server, invite.network, invite.key, joinName());
        inviteLink.setText("");
        heldInvite = null;
        inviteOpen = false;
        note = null;
        refresh();
        connect();
    }

    // A sentence the person only needs to read. It comes back after a rotation.
    private void tell(String message) {
        android.app.AlertDialog dialog = new android.app.AlertDialog.Builder(this)
                .setMessage(message).setPositiveButton("OK", null).create();
        toldText = message;
        if (openDialog != null) openDialog.dismiss();
        track(dialog, DIALOG_TOLD);
        dialog.show();
    }

    // ---- Lifecycle ----------------------------------------------------------

    private final Connection.Watch network = new Connection.Watch(this::onNetworkChanged);

    // The phone's own connection came or went: say so, and start again once it is back.
    private void onNetworkChanged() {
        if (!inFront) return;
        refresh();
        if (Connection.online(this) && mode() == HOME && !MnetVpnService.alive() && isNetworkFailure(failureCode)) {
            problem = "";
            MnetVpnService.forgetStatus();
            requestVpn(false);
        }
    }

    // How long a paused phone waits before it asks again. Tests shorten it.
    static volatile long pauseRetryMillis = 30_000;
    private final Runnable afterPause = () -> {
        if (inFront && mode() == HOME && !MnetVpnService.alive()) {
            MnetVpnService.forgetStatus();
            requestVpn(false);
        }
    };

    // Timed steps of this page, on the main thread whether or not the page is in a window.
    private final android.os.Handler later = new android.os.Handler(android.os.Looper.getMainLooper());

    private void retryAfterPause() {
        later.removeCallbacks(afterPause);
        later.postDelayed(afterPause, pauseRetryMillis);
    }

    private static boolean isNetworkFailure(String code) {
        return "server-unreachable".equals(code) || "timeout".equals(code);
    }

    @Override
    protected void onResume() {
        super.onResume();
        IntentFilter f = new IntentFilter(MnetVpnService.ACTION_STATUS);
        VpnPlatform.registerPrivateReceiver(this, statusReceiver, f);
        IntentFilter host = new IntentFilter(HostSessionService.ACTION_STATE);
        host.addAction(HostSessionService.ACTION_CONTROL_ASK);
        host.addAction(HostSessionService.ACTION_SHARING);
        VpnPlatform.registerPrivateReceiver(this, hostReceiver, host);
        // A request for control that came while this page was away.
        if (HostSessionService.controlAsked()) startActivity(new Intent(this, HostingActivity.class).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
        network.start(this);
        Updates.watch(this::showCards);
        Updates.check(this, false, this::showCards);
        showCards(); // Android's question about an update may have been answered
        // Nothing is delivered while this page is paused behind another app or a
        // system prompt. Re-read the service's latest status instead of keeping
        // an earlier "Connected" or "Connecting" on screen.
        String latest = MnetVpnService.lastStatus();
        if (latest != null && !awaitingService && !LeaveNetwork.leaving()) {
            alwaysOn = MnetVpnService.lastAlwaysOn();
            render(latest);
        }
        checkBattery();
        LeaveNetwork.listen(this::onLeaveEnded);
        inFront = true;
        refresh();
        if (mode() == HOME && MultiesClient.enrolled(this)) {
            SharingStore.listen(sharingChanged);
            SharingStore.refresh(this, error -> { if (inFront) showCards(); });
        }
        if (mode() == WELCOME && config == CONFIG_UNKNOWN) askConfig();
        // After the status above, so the answer fits what the device is doing.
        answerOpened();
        keepRunning();
    }

    @Override
    protected void onPause() {
        Updates.watch(null);
        unregisterReceiver(statusReceiver);
        unregisterReceiver(hostReceiver);
        network.stop(this);
        LeaveNetwork.listen(null);
        SharingStore.unlisten(sharingChanged);
        awaitingService = false;
        inFront = false;
        super.onPause();
    }

    private int dp(int v) {
        return (int) (v * getResources().getDisplayMetrics().density + 0.5f);
    }
}
