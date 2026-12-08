package org.echofog.android;

import android.os.CancellationSignal;
import android.hardware.biometrics.BiometricPrompt;
import android.hardware.biometrics.BiometricManager;
import android.app.KeyguardManager;
import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.MediaStore;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.PermissionRequest;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebChromeClient;
import android.webkit.WebMessage;
import android.webkit.WebMessagePort;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.TextView;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import mobile.Mobile;
import java.util.Locale;
import java.util.concurrent.ArrayBlockingQueue;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;

/**
 * The window: the desktop's interface in a web view, served from the package only, and the message
 * port that is its way to the core (docs/design/android-client.md §2).
 */
public final class MainActivity extends Activity {
    private static final String PORT_MESSAGE = "efbridge-port"; // as in bridge.js

    // a call may take 30 s; a page that floods the bridge is refused, not queued without end
    private final ThreadPoolExecutor calls = new ThreadPoolExecutor(
            4, 4, 30, TimeUnit.SECONDS, new ArrayBlockingQueue<>(64));
    private static final long CRASH_LOOP_MS = 10_000;
    private static long rendererLostAt; // outlives the activity that is made again

    private FrameLayout root;
    private WebView web;
    private PortPage page;
    private boolean portSent;
    private boolean askingAboutLink;
    private AlertDialog consent; // the question about staying connected, while it is shown
    private final ShareIn shares = new ShareIn(); // what another app shared, until the window has sent or dropped it
    private final LinkIntent startLink = new LinkIntent(); // an echofog:// link another app opened, for the window
    private boolean askForSettings; // opened from the system's page of the app
    private boolean askedToNotify;
    private FileHost files; // the choice, copy and keeping of files
    private AccountScreens accounts; // shown instead of the page until there is an account
    private AlertDialog confirming; // the question about a call of the page, while it is shown
    private boolean confirmPending; // a question is being prepared or shown
    private AvatarPick avatar;
    private static final int PICK_AVATAR = 2;
    private static final int REQUEST_VOICE = 3;
    private static final int REQUEST_OWNER = 4711;
    private Bridge.Confirmation ownerAnswer; // the yes of a device link or takeover that waits for the owner of the phone
    private boolean ownerForTakeOver;
    private final Handler mainThread = new Handler(Looper.getMainLooper());
    private VoiceGate voice; // the microphone of a voice message: a press, an indicator, the end in the background
    private TextView voiceBar;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        calls.allowCoreThreadTimeOut(true);
        avatar = new AvatarPick(this::openPicker, getPackageName());
        voice = new VoiceGate(new VoicePhone(), (ms, task) -> {
            mainThread.postDelayed(task, ms);
            return () -> mainThread.removeCallbacks(task);
        }, SystemClock::elapsedRealtime);
        askForSettings = state == null && Intent.ACTION_APPLICATION_PREFERENCES.equals(getIntent().getAction());
        if (state == null && !fromHistory(getIntent())) {
            startLink.offer(getIntent().getAction(), getIntent().getDataString());
            takeShare(getIntent());
        }

        WebView.setWebContentsDebuggingEnabled(
                (getApplicationInfo().flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0);
        web = new WebView(this);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true); // the interface keeps its theme and language there
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        s.setGeolocationEnabled(false);
        s.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        web.setWebViewClient(new Client());
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public void onPermissionRequest(PermissionRequest request) {
                // the microphone, to the app's own page: for a voice message on its own path (a press, an
                // indicator, once), else for a call; nothing else, to nobody else
                CallGate.Grant answer = new CallGate.Grant() {
                    @Override
                    public void grant(String[] resources) {
                        request.grant(resources);
                    }

                    @Override
                    public void deny() {
                        request.deny();
                    }
                };
                String origin = String.valueOf(request.getOrigin());
                if (java.util.Arrays.asList(request.getResources()).contains("android.webkit.resource.VIDEO_CAPTURE")) {
                    CallHost.get().gate().camera(origin, request.getResources(), answer); // the camera of a call, alone
                } else if (!voice.microphone(origin, request.getResources(), answer)) {
                    CallHost.get().gate().microphone(origin, request.getResources(), answer);
                }
            }
        });

        CallHost.get().attach(this, () -> {
            if (web != null) {
                web.reload();
            }
        });

        root = new FrameLayout(this);
        root.addView(web);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            // from Android 15 a window draws under the system bars: keep the page clear of them
            root.setOnApplyWindowInsetsListener((View v, WindowInsets insets) -> {
                Insets in = insets.getInsets(WindowInsets.Type.systemBars()
                        | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                v.setPadding(in.left, in.top, in.right, in.bottom);
                return WindowInsets.CONSUMED;
            });
        }
        setContentView(root);
        if (CoreHost.accountExists(this)) {
            web.loadUrl(Assets.ORIGIN + "/");
        } else {
            // the page is loaded only once there is an account: until then it has nothing to ask
            web.setVisibility(View.GONE);
            accounts = new AccountScreens(this, root, this::onAccountMade);
        }
    }

    /** The account was just made on the app's own screens: now the app starts. */
    private void onAccountMade() {
        accounts = null;
        web.setVisibility(View.VISIBLE);
        web.loadUrl(Assets.ORIGIN + "/");
        connect();
    }

    @Override
    public void onBackPressed() {
        if (accounts != null && accounts.back()) {
            return;
        }
        WebView shown = accounts == null && portSent ? web : null;
        Back.press(shown == null ? null : (script, answer) -> shown.evaluateJavascript(script, answer::got), this::leave);
    }

    /** Back with nothing left to close; the answer of the page may come after the window is gone. */
    @SuppressWarnings("deprecation")
    private void leave() {
        if (!isFinishing() && !isDestroyed()) {
            super.onBackPressed();
        }
    }

    @Override
    protected void onStart() {
        super.onStart();
        CoreHost.get().window(true);
        MessageNotice.cancel(this);
        if (accounts != null) {
            accounts.leaveIfMade(); // another window of this process may have made the account
            return;
        }
        connect();
    }

    private void connect() {
        // the window's own start of the core: without the consent there is no service that would
        CoreHost.get().start(this, error -> {}); // the page says why a core did not start
        FetchJob.schedule(this);
        applyConnection();
        if (CoreHost.choice(this).unanswered()) {
            askConsent(null);
        } else {
            askToNotify();
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        CallHost.get().windowShown();
        // here, not in onStart: a window that is already started gets the system's intent without it
        if (askForSettings && accounts == null) {
            askForSettings = false;
            askConsent(null);
        }
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        if (Intent.ACTION_APPLICATION_PREFERENCES.equals(intent.getAction())) {
            askForSettings = true; // onResume follows
        }
        setIntent(intent);
        if (!fromHistory(intent) && takeShare(intent) && page != null) {
            // the window is open (and unlocked, or it has no listener and takes the share at its start)
            page.post(Bridge.event("{\"event\":\"share:in\",\"data\":null}"));
        }
        if (!fromHistory(intent) && startLink.offer(intent.getAction(), intent.getDataString()) && page != null) {
            // the window is open: it takes the link now and drops the host's copy (bridge.js)
            page.post(Bridge.event("{\"event\":\"link:open\",\"data\":\"" + LinkIntent.of(intent.getAction(), intent.getDataString()) + "\"}"));
        }
    }

    /** Keeps what another app shared (ACTION_SEND / SEND_MULTIPLE): the text and the addresses of its content. */
    @SuppressWarnings({"deprecation", "unchecked"})
    private boolean takeShare(Intent intent) {
        String action = intent.getAction();
        if (!ShareIn.SEND.equals(action) && !ShareIn.SEND_MULTIPLE.equals(action)) {
            return false;
        }
        java.util.List<String> uris = new java.util.ArrayList<>();
        try {
            if (ShareIn.SEND.equals(action)) {
                Object one = intent.getParcelableExtra(Intent.EXTRA_STREAM);
                if (one instanceof Uri) {
                    uris.add(one.toString());
                }
            } else {
                java.util.ArrayList<Uri> many = intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
                if (many != null) {
                    for (Uri u : many) {
                        uris.add(u == null ? null : u.toString());
                    }
                }
            }
        } catch (RuntimeException e) {
            // an extra of a kind this app cannot read: nothing of it is taken
        }
        CharSequence text = intent.getCharSequenceExtra(Intent.EXTRA_TEXT);
        return shares.offer(action, text == null ? null : text.toString(), uris);
    }

    /** An activity brought back from the recents list gets its old intent again: that link was asked about already. */
    private static boolean fromHistory(Intent intent) {
        return (intent.getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0;
    }

    /** The service runs exactly while the user agrees to stay connected. */
    private void applyConnection() {
        Intent service = new Intent(this, CoreService.class);
        if (!CoreHost.choice(this).granted()) {
            stopService(service);
            return;
        }
        // also when the window comes back after the service was stopped by the system
        try {
            startForegroundService(service);
        } catch (IllegalStateException e) {
            // Android 12+ refuses when the system does not count the window as in front (a window
            // made again after its web view died): the next time it is shown asks again
        }
    }

    private FileHost files() {
        if (files == null) {
            files = new FileHost(this, calls, CoreHost.get());
        }
        return files;
    }

    @Override
    protected void onActivityResult(int request, int code, Intent data) {
        if (request == REQUEST_OWNER) {
            ownerAnswered(code == RESULT_OK);
            return;
        }
        if (files != null && files.onResult(request, code, data)) {
            return;
        }
        if (request != PICK_AVATAR) {
            super.onActivityResult(request, code, data);
            return;
        }
        Uri picked = code == RESULT_OK && data != null ? data.getData() : null;
        AvatarPick pick = avatar;
        try {
            calls.execute(() -> pick.picked(picked == null ? null : picked.toString(),
                    () -> getContentResolver().openInputStream(picked)));
        } catch (RejectedExecutionException e) {
            pick.picked(null, null);
        }
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        if (code == REQUEST_VOICE) {
            voice.micAnswered();
            return;
        }
        if (code == CallHost.REQUEST_CAMERA) {
            CallHost.get().gate().cameraAnswered();
            return;
        }
        if (code == CallHost.REQUEST_PERMISSIONS) {
            CallHost.get().gate().micAnswered();
            if (CoreHost.choice(this).granted()) {
                applyConnection(); // the question may have allowed notifying too
            }
            return;
        }
        // the system dropped the service's notification, posted while notifying was not allowed:
        // starting the running service again shows it
        if (results.length == 1 && results[0] == PackageManager.PERMISSION_GRANTED) {
            applyConnection();
        }
    }

    /** The question about staying connected; reply, if any, gets the answer. */
    private void askConsent(Bridge.Reply reply) {
        if (consent != null || isFinishing()) {
            if (reply != null) {
                reply.ok(Boolean.toString(CoreHost.choice(this).granted()));
            }
            return;
        }
        consent = new AlertDialog.Builder(this)
                .setMessage(R.string.consent_question)
                .setPositiveButton(R.string.consent_yes, (dialog, which) -> choose(true, reply))
                .setNegativeButton(R.string.consent_no, (dialog, which) -> choose(false, reply))
                .setCancelable(false)
                .setOnDismissListener(dialog -> consent = null)
                .show();
    }

    private void choose(boolean yes, Bridge.Reply reply) {
        CoreHost.choice(this).answer(yes);
        applyConnection();
        askToNotify(); // after the question of the app, not on top of it
        if (yes) {
            askToStayAwake();
        }
        if (reply != null) {
            reply.ok(Boolean.toString(yes));
        }
    }

    /** The system's own request to leave the battery saver, once after a yes. */
    private void askToStayAwake() {
        android.os.PowerManager power = (android.os.PowerManager) getSystemService(POWER_SERVICE);
        boolean exempt = power != null && power.isIgnoringBatteryOptimizations(getPackageName());
        ConnectionChoice choice = CoreHost.choice(this);
        if (!choice.batteryDue(exempt)) {
            return;
        }
        choice.batteryAsked();
        try {
            startActivity(new Intent(android.provider.Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                    Uri.parse("package:" + getPackageName())));
        } catch (ActivityNotFoundException | SecurityException ignored) {
            // a device without the request: the service still runs
        }
    }

    private void askToNotify() {
        if (!askedToNotify && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            askedToNotify = true; // once for a window, not at every return to it
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 1);
        }
    }

    /** The gate's answer about a call of the page, with a text for a refusal. */
    private CallGate.Waiter waiter(Bridge.Confirmation answer) {
        return new CallGate.Waiter() {
            @Override
            public void ok() {
                answer.yes();
            }

            @Override
            public void no(CallGate.Refusal why) {
                answer.no(getString(why == CallGate.Refusal.NO_MIC ? R.string.call_no_mic
                        : why == CallGate.Refusal.HIDDEN ? R.string.call_hidden
                        : why == CallGate.Refusal.DECLINED ? R.string.call_declined : R.string.call_failed));
            }
        };
    }

    /** The system's picker of one picture: the app gets that file and no access to the others. */
    private boolean openPicker() {
        Intent pick = Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                ? new Intent(MediaStore.ACTION_PICK_IMAGES)
                : new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE);
        pick.setType("image/*");
        try {
            startActivityForResult(pick, PICK_AVATAR);
            return true;
        } catch (ActivityNotFoundException e) {
            return false;
        }
    }

    /** What the page may ask of the host (Bridge); called on the main thread. */
    private void hostRequest(String name, Bridge.Reply reply) {
        switch (name) {
            case "connection":
                reply.ok(Boolean.toString(CoreHost.choice(this).granted()));
                break;
            case "app.settings":
                // where the user allows a camera that was refused: the system's page of this app
                try {
                    startActivity(new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                            Uri.parse("package:" + getPackageName())));
                } catch (ActivityNotFoundException e) {
                    // a device without it: the user finds the page in the system's settings
                }
                reply.ok("null");
                break;
            case "connection.ask":
                askConsent(reply);
                break;
            case "connection.off":
                choose(false, reply);
                break;
            case "call.speaker":
            case "call.earpiece":
                CallHost.get().route("call.speaker".equals(name), reply::ok);
                break;
            case "call.route":
                CallHost.get().route(null, reply::ok);
                break;
            case "call.accepted":
                reply.ok(CallHost.get().accepted());
                break;
            case "avatar.pick":
                avatar.request(reply);
                break;
            case "voice.arm":
                voice.arm(reply);
                break;
            case "voice.done":
                voice.done(reply);
                break;
            case "share.start":
                reply.ok(shares.summary()); // text and count only; kept until the window drops it
                break;
            case "share.drop":
                shares.drop();
                reply.ok("null");
                break;
            case "link.start":
                reply.ok("\"" + startLink.take() + "\""); // plain ASCII without quotes (LinkIntent), or ""
                break;
            default:
                break;
        }
    }

    @Override
    protected void onStop() {
        voice.background(); // a recording does not go on behind another app
        CallHost.get().windowHidden(); // nor does the camera of a call
        CoreHost.get().window(false);
        super.onStop();
    }

    @Override
    protected void onDestroy() {
        if (consent != null) {
            consent.dismiss();
        }
        if (confirming != null) {
            confirming.dismiss(); // its listener refuses the call
        }
        if (accounts != null) {
            accounts.close();
        }
        if (files != null) {
            files.close();
        }
        closePort();
        CallHost.get().detach(this);
        if (web != null) {
            web.destroy();
        }
        calls.shutdown();
        super.onDestroy();
    }

    /** A finger on the window is what lets a voice message start: the page cannot make one. */
    @Override
    public boolean dispatchTouchEvent(MotionEvent event) {
        int action = event.getActionMasked();
        if (action == MotionEvent.ACTION_DOWN) {
            voice.touch(true);
        } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
            voice.touch(false);
        }
        return super.dispatchTouchEvent(event);
    }

    /** What the voice gate does on the phone. */
    private final class VoicePhone implements VoiceGate.Phone {
        @Override
        public boolean micAllowed() {
            return checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED;
        }

        @Override
        public void askMic() {
            requestPermissions(new String[] {Manifest.permission.RECORD_AUDIO}, REQUEST_VOICE);
        }

        @Override
        public void indicator(boolean on) {
            if (on && voiceBar == null && root != null) {
                voiceBar = new TextView(MainActivity.this);
                voiceBar.setText(R.string.voice_recording);
                voiceBar.setTextColor(Color.WHITE);
                voiceBar.setBackgroundColor(0xFFC62828);
                voiceBar.setGravity(Gravity.CENTER);
                voiceBar.setPadding(16, 8, 16, 8);
                voiceBar.setClickable(false);
                root.addView(voiceBar, new FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT,
                        FrameLayout.LayoutParams.WRAP_CONTENT, Gravity.TOP));
                voiceBar.bringToFront();
            } else if (!on && voiceBar != null) {
                root.removeView(voiceBar);
                voiceBar = null;
            }
        }

        @Override
        public void tellPage(String event) {
            CoreHost.get().tell(event);
        }

        @Override
        public void dropPage() {
            if (web != null) {
                web.reload();
            }
        }
    }

    private void closePort() {
        if (voice != null) {
            voice.pageGone();
        }
        if (avatar != null) {
            avatar.drop();
        }
        if (page != null) {
            CoreHost.get().detach(page);
            page.close();
            page = null;
            CallHost.get().gate().pageGone(); // the media of a call lives in the page that is gone
        }
        portSent = false;
    }

    private void openPort() {
        WebMessagePort[] ends = web.createWebMessageChannel();
        PortPage mine = new PortPage(ends[0]);
        Bridge bridge = new Bridge(CoreHost.get(), calls, this::confirmLink, new Bridge.Host() {
            @Override
            public void request(String name, Bridge.Reply reply) {
                hostRequest(name, reply);
            }

            @Override
            public void proveOwner(Bridge.Confirmation answer) {
                MainActivity.this.proveOwner(answer, false);
            }

            @Override
            public void proveTakeOver(Bridge.Confirmation answer) {
                MainActivity.this.proveOwner(answer, true);
            }

            @Override
            public void confirm(String method, String args, Bridge.Confirmation answer) {
                confirmCall(method, args, answer);
            }

            @Override
            public void pickFile(boolean group, String id, Bridge.Pick pick) {
                files().pick(group, id, pick);
            }

            @Override
            public void pickShared(boolean group, String id, Bridge.Pick pick) {
                files().pickShared(shares, group, id, pick);
            }

            @Override
            public void pickFiles(boolean group, String id, Bridge.PickMany pick) {
                files().pickMany(group, id, pick);
            }

            @Override
            public void confirmAlbum(boolean group, String id, int count, Bridge.Confirmation answer) {
                files().confirmAlbum(group, id, count, answer);
            }

            @Override
            public void saveText(String name, String text, Bridge.Pick pick) {
                files().saveText(name, text, pick);
            }

            @Override
            public void saveFile(String id, Bridge.Pick pick) {
                files().save(id, pick);
            }

            @Override
            public void saveExport(String kind, Bridge.Pick pick) {
                files().saveExport(kind, pick);
            }

            @Override
            public void saveAccount(String passwordLiteral, Bridge.Pick pick) {
                files().saveAccount(passwordLiteral, pick);
            }

            @Override
            public void pickAccount(Bridge.Pick pick) {
                files().pickAccount(pick);
            }

            @Override
            public void callInvite(String args, Bridge.Confirmation answer) {
                CallHost.get().gate().invite(args, waiter(answer));
            }

            @Override
            public void callInvited(String callId) {
                CallHost.get().gate().invited(callId);
            }

            @Override
            public void callJoin(String callId, Bridge.Confirmation answer) {
                CallHost.get().gate().join(callId, waiter(answer));
            }

            @Override
            public void callJoined(boolean ok) {
                CallHost.get().gate().joined(ok);
            }

            @Override
            public void callLeft() {
                CallHost.get().gate().left();
            }
        });
        ends[0].setWebMessageCallback(new WebMessagePort.WebMessageCallback() {
            @Override
            public void onMessage(WebMessagePort port, WebMessage message) {
                bridge.onMessage(message.getData(), mine);
            }
        });
        // delivered to the main frame only, and only while it is on the app's origin
        web.postWebMessage(new WebMessage(PORT_MESSAGE, new WebMessagePort[] {ends[1]}), Uri.parse(Assets.ORIGIN));
        page = mine;
        CoreHost.get().attach(mine);
    }

    /** The page's end of the port. Answers and events come from other threads. */
    private final class PortPage implements Bridge.Page {
        private final WebMessagePort port;
        private boolean closed; // touched on the main thread only

        PortPage(WebMessagePort port) {
            this.port = port;
        }

        @Override
        public void post(String message) {
            runOnUiThread(() -> {
                if (!closed) {
                    port.postMessage(new WebMessage(message));
                }
            });
        }

        void close() {
            closed = true;
            port.close();
        }
    }

    /**
     * Asks about a call of the page that changes how the app reaches the network; called on the
     * main thread. The words are the host's, and what they name is what the core reads in the
     * call's string: the page cannot choose what the user agrees to.
     */
    /**
     * Asks the system who holds the phone before a new device gets the account, or before this one takes it over. The
     * yes goes to the core with a proof.
     */
    private void proveOwner(Bridge.Confirmation answer, boolean takeOver) {
        mainThread.post(() -> {
            String refused = getString(R.string.link_owner_refused);
            if (ownerAnswer != null || isFinishing()) {
                answer.no(refused);
                return;
            }
            KeyguardManager lock = (KeyguardManager) getSystemService(KEYGUARD_SERVICE);
            LinkOwner.Way way = LinkOwner.way(lock != null && lock.isDeviceSecure(), Build.VERSION.SDK_INT);
            if (takeOver && way == LinkOwner.Way.NO_LOCK) {
                answer.no(getString(R.string.take_over_no_lock));
                return;
            }
            ownerAnswer = answer;
            ownerForTakeOver = takeOver;
            String why = getString(takeOver ? R.string.take_over_why : R.string.link_owner_why);
            String title = getString(R.string.link_owner_title);
            switch (way) {
                case NO_LOCK:
                    new AlertDialog.Builder(this)
                            .setMessage(R.string.link_owner_no_lock)
                            .setPositiveButton(R.string.link_owner_continue, (d, w) -> ownerAnswered(true))
                            .setNegativeButton(android.R.string.cancel, (d, w) -> ownerAnswered(false))
                            .setOnCancelListener(d -> ownerAnswered(false))
                            .show();
                    break;
                case PROMPT:
                    new BiometricPrompt.Builder(this)
                            .setTitle(title)
                            .setSubtitle(why)
                            .setAllowedAuthenticators(BiometricManager.Authenticators.BIOMETRIC_STRONG
                                    | BiometricManager.Authenticators.DEVICE_CREDENTIAL)
                            .build()
                            .authenticate(new CancellationSignal(), getMainExecutor(),
                                    new BiometricPrompt.AuthenticationCallback() {
                                        @Override
                                        public void onAuthenticationSucceeded(BiometricPrompt.AuthenticationResult result) {
                                            ownerAnswered(true);
                                        }

                                        @Override
                                        public void onAuthenticationError(int code, CharSequence text) {
                                            ownerAnswered(false);
                                        }
                                    });
                    break;
                default:
                    Intent ask = lock.createConfirmDeviceCredentialIntent(title, why);
                    if (ask == null) {
                        ownerAnswered(false);
                        return;
                    }
                    startActivityForResult(ask, REQUEST_OWNER);
            }
        });
    }

    private void ownerAnswered(boolean proved) {
        Bridge.Confirmation answer = ownerAnswer;
        ownerAnswer = null;
        if (answer == null) {
            return;
        }
        if (proved) {
            // one proof, one yes: the core does nothing without it
            if (ownerForTakeOver) {
                Mobile.takeOverApprove();
            } else {
                Mobile.linkApprove();
            }
            answer.yes();
        } else {
            answer.no(getString(R.string.link_owner_refused));
        }
    }

    private void confirmCall(String method, String args, Bridge.Confirmation answer) {
        if ("RemoveGroupMember".equals(method)) { // its last argument is a switch, not a string
            if (confirmPending || isFinishing()) {
                answer.no(getString(R.string.confirm_cancelled));
                return;
            }
            confirmPending = true;
            ask(removal(args), answer);
            return;
        }
        if ("SetAllowContactFromSpaces".equals(method)) { // a switch: only turning it on is asked about
            if (confirmPending || isFinishing() || !switchedOn(args)) {
                answer.no(getString(R.string.confirm_cancelled));
                return;
            }
            confirmPending = true;
            ask(getString(R.string.confirm_from_spaces), answer);
            return;
        }
        // a contact comes with its name; the host asks about the link (the first string) and never shows the name.
        // A transfer of ownership is asked about the new owner, the second string.
        // and of an addition from a space about the member, the second one as well
        boolean transfer = "TransferGroupOwnership".equals(method);
        boolean second = transfer || "AddContactFromSpace".equals(method);
        boolean two = second || "AddContactByKey".equals(method) || "AcceptMessageRequest".equals(method);
        String value = "RevokeContactLink".equals(method)
                ? (noArguments(args) ? "" : null)
                : string(args, two ? 2 : 1, second ? 1 : 0);
        // one question at a time: a script cannot pile dialogs up
        if (value == null || confirmPending || isFinishing()) {
            answer.no(getString(R.string.confirm_cancelled));
            return;
        }
        confirmPending = true;
        if (!"AddBootstrapNode".equals(method) && !"AddContactByKey".equals(method) && !"JoinInvite".equals(method)
                && !"JoinGroup".equals(method)) {
            ask(question(method, value), answer);
            return;
        }
        try {
            calls.execute(() -> {
                String described = null;
                String refused = null;
                try {
                    described = Mobile.describeCall(method, value);
                } catch (Exception e) {
                    // the core's text for a bad line or link
                    refused = CoreText.shown(e.getMessage(), "ru".equals(getString(R.string.language)),
                            getString(R.string.core_refused));
                }
                final String told = described;
                final String why = refused;
                runOnUiThread(() -> {
                    if (why != null) {
                        confirmPending = false;
                        answer.no(why);
                    } else {
                        ask(question(method, value, told), answer);
                    }
                });
            });
        } catch (RejectedExecutionException e) {
            confirmPending = false;
            answer.no(getString(R.string.confirm_cancelled));
        }
    }

    /** Shows the question; null refuses the call. */
    private void ask(String question, Bridge.Confirmation answer) {
        if (question == null || isFinishing() || isDestroyed()) {
            confirmPending = false;
            answer.no(getString(R.string.confirm_cancelled));
            return;
        }
        AlertDialog asked = new AlertDialog.Builder(this)
                .setMessage(question)
                .setPositiveButton(R.string.confirm_yes, (dialog, which) -> answer.yes())
                .setNegativeButton(R.string.confirm_no, null)
                .setOnDismissListener(dialog -> {
                    confirming = null;
                    confirmPending = false;
                    answer.no(getString(R.string.confirm_cancelled)); // a yes came first and counts
                })
                .create();
        confirming = asked;
        asked.show();
        // a window drawn over the dialog must not get the user's yes
        asked.getButton(AlertDialog.BUTTON_POSITIVE).setFilterTouchesWhenObscured(true);
    }

    private static boolean noArguments(String args) {
        try {
            return new JSONArray(args).length() == 0;
        } catch (JSONException e) {
            return false;
        }
    }

    /** The string at index of a confirmed call that takes count strings, or null. */
    private static String string(String args, int count, int index) {
        try {
            JSONArray list = new JSONArray(args);
            if (list.length() != count) {
                return null;
            }
            for (int i = 0; i < count; i++) {
                if (!(list.get(i) instanceof String)) {
                    return null;
                }
            }
            return list.getString(index);
        } catch (JSONException e) {
            return null;
        }
    }

    /** The question about a call that needs no look at the core, or null for what says nothing. */
    private String question(String method, String value) {
        if ("RemoveBootstrapNode".equals(method)) {
            return getString(R.string.confirm_entry_remove);
        }
        if ("AcceptMessageRequest".equals(method) || "AddContactFromSpace".equals(method)) {
            // the value is the node ID of somebody new; the host shows the same eight digits the screens do
            return value.matches("[0-9a-f]{64}") ? getString(R.string.confirm_contact, value.substring(0, 8)) : null;
        }
        if ("RevokeContactLink".equals(method)) {
            return getString(R.string.confirm_link_revoke);
        }
        if ("TransferGroupOwnership".equals(method)) {
            return value.matches("[0-9a-f]{64}") ? getString(R.string.confirm_owner, value.substring(0, 8)) : null;
        }
        if ("LeaveGroup".equals(method)) {
            String space = shortSpace(value);
            return space == null ? null : getString(R.string.confirm_leave, space);
        }
        if (!"SetCountry".equals(method)) {
            return null;
        }
        String country = value.trim();
        if (country.isEmpty()) {
            return getString(R.string.confirm_country_auto);
        }
        if ("none".equalsIgnoreCase(country)) {
            return getString(R.string.confirm_country_none);
        }
        return country.matches("[A-Za-z]{2}")
                ? getString(R.string.confirm_country, country.toUpperCase(Locale.ROOT)) : null;
    }

    private static boolean switchedOn(String args) {
        try {
            JSONArray list = new JSONArray(args);
            return list.length() == 1 && Boolean.TRUE.equals(list.get(0));
        } catch (JSONException e) {
            return false;
        }
    }

    /** The question about removing a member, [space, member, ban], or null for what says nothing. */
    private String removal(String args) {
        try {
            JSONArray list = new JSONArray(args);
            if (list.length() != 3 || !(list.get(0) instanceof String) || !(list.get(1) instanceof String)
                    || !(list.get(2) instanceof Boolean)) {
                return null;
            }
            String space = shortSpace(list.getString(0));
            String member = list.getString(1);
            if (space == null || !member.matches("[0-9a-f]{64}")) {
                return null;
            }
            int text = list.getBoolean(2) ? R.string.confirm_ban : R.string.confirm_remove;
            return getString(text, member.substring(0, 8), space);
        } catch (JSONException e) {
            return null;
        }
    }

    /** The digits of a space ID the questions show, after the prefix every such ID has; null for no space ID. */
    private static String shortSpace(String id) {
        String digits = id.startsWith("fog_grp2_") ? id.substring("fog_grp2_".length()) : id;
        return digits.matches("[0-9a-f]{8,}") ? digits.substring(0, 8) : null;
    }

    /** The question about an entry node or a contact, from the core's description of the string. */
    private String question(String method, String value, String described) {
        try {
            JSONObject d = new JSONObject(described);
            String node = d.getString("node");
            if ("JoinGroup".equals(method)) {
                return getString(R.string.confirm_space, node);
            }
            if ("AddContactByKey".equals(method) || "JoinInvite".equals(method)) {
                // the link of a node without a listener is an invitation by its form: to the user
                // both kinds add a contact
                return getString(R.string.confirm_contact, node);
            }
            String address = d.optString("address");
            String text = address.isEmpty()
                    ? getString(R.string.confirm_entry_no_address, node)
                    : getString(R.string.confirm_entry, node, address);
            return d.optBoolean("replaces") ? text + "\n\n" + getString(R.string.confirm_replaces) : text;
        } catch (JSONException e) {
            return null;
        }
    }

    private void confirmLink(String url) {
        runOnUiThread(() -> {
            // one question at a time: a script cannot pile dialogs up
            if (askingAboutLink || isFinishing()) {
                return;
            }
            askingAboutLink = true;
            new AlertDialog.Builder(this)
                .setTitle(R.string.open_link)
                .setMessage(url)
                .setNegativeButton(android.R.string.cancel, null)
                .setPositiveButton(R.string.open, (dialog, which) -> {
                    try {
                        startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(url))
                                .addCategory(Intent.CATEGORY_BROWSABLE));
                    } catch (ActivityNotFoundException ignored) {
                        // no browser on the device
                    }
                })
                .setOnDismissListener(dialog -> askingAboutLink = false)
                .show();
        });
    }

    private final class Client extends WebViewClient {
        /**
         * Every load of the page is answered from the package or refused. This and the page's
         * content policy do not cover WebRTC.
         */
        @Override
        public WebResourceResponse shouldInterceptRequest(WebView view, WebResourceRequest request) {
            Uri u = request.getUrl();
            String asset = Assets.pathFor(u.getScheme(), u.getHost(), u.getPath());
            if (asset != null && "GET".equals(request.getMethod())) {
                try {
                    return new WebResourceResponse(Assets.mimeFor(asset), "utf-8", getAssets().open(asset));
                } catch (IOException ignored) {
                    // not in the package
                }
            }
            WebResourceResponse refused = new WebResourceResponse("text/plain", "utf-8",
                    new ByteArrayInputStream(new byte[0]));
            refused.setStatusCodeAndReasonPhrase(404, "Not Found");
            return refused;
        }

        @Override
        public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
            Uri u = request.getUrl();
            if ("https".equals(u.getScheme()) && Assets.HOST.equals(u.getHost())) {
                return false;
            }
            if (request.isForMainFrame() && request.hasGesture() && Bridge.isWebLink(u.toString())) {
                confirmLink(u.toString());
            }
            return true;
        }

        /**
         * The page's process is gone (the system took its memory, or it crashed). Unanswered, this
         * ends the whole app and the core with it: the window is made again instead.
         */
        @Override
        public boolean onRenderProcessGone(WebView view, RenderProcessGoneDetail detail) {
            closePort();
            root.removeView(view);
            view.destroy();
            web = null;
            long now = SystemClock.elapsedRealtime();
            boolean loop = rendererLostAt != 0 && now - rendererLostAt < CRASH_LOOP_MS;
            rendererLostAt = now;
            if (loop) {
                finish(); // the core stays in its service
            } else {
                recreate();
            }
            return true;
        }

        @Override
        public void onPageStarted(WebView view, String url, Bitmap favicon) {
            closePort(); // a new document has no port yet
        }

        @Override
        public void onPageFinished(WebView view, String url) {
            if (!portSent && url != null && url.startsWith(Assets.ORIGIN + "/")) {
                portSent = true;
                openPort();
            }
        }
    }
}
