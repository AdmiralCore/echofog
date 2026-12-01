package org.echofog.android;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.graphics.Bitmap;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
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
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.util.concurrent.ArrayBlockingQueue;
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
    private boolean askForSettings; // opened from the system's page of the app
    private boolean askedToNotify;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        calls.allowCoreThreadTimeOut(true);
        askForSettings = state == null && Intent.ACTION_APPLICATION_PREFERENCES.equals(getIntent().getAction());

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
                request.deny(); // calls are not in this build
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
        web.loadUrl(Assets.ORIGIN + "/");
    }

    @Override
    protected void onStart() {
        super.onStart();
        CoreHost.get().window(true);
        MessageNotice.cancel(this);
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
        // here, not in onStart: a window that is already started gets the system's intent without it
        if (askForSettings) {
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

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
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
        if (reply != null) {
            reply.ok(Boolean.toString(yes));
        }
    }

    private void askToNotify() {
        if (!askedToNotify && Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            askedToNotify = true; // once for a window, not at every return to it
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 1);
        }
    }

    /** What the page may ask of the host (Bridge); called on the main thread. */
    private void hostRequest(String name, Bridge.Reply reply) {
        switch (name) {
            case "connection":
                reply.ok(Boolean.toString(CoreHost.choice(this).granted()));
                break;
            case "connection.ask":
                askConsent(reply);
                break;
            case "connection.off":
                choose(false, reply);
                break;
            default:
                break;
        }
    }

    @Override
    protected void onStop() {
        CoreHost.get().window(false);
        super.onStop();
    }

    @Override
    protected void onDestroy() {
        if (consent != null) {
            consent.dismiss();
        }
        closePort();
        if (web != null) {
            web.destroy();
        }
        calls.shutdown();
        super.onDestroy();
    }

    private void closePort() {
        if (page != null) {
            CoreHost.get().detach(page);
            page.close();
            page = null;
        }
        portSent = false;
    }

    private void openPort() {
        WebMessagePort[] ends = web.createWebMessageChannel();
        PortPage mine = new PortPage(ends[0]);
        Bridge bridge = new Bridge(CoreHost.get(), calls, this::confirmLink, this::hostRequest);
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
