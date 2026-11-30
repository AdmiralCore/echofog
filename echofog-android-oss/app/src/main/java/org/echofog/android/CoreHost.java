package org.echofog.android;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.os.PowerManager;
import android.util.Log;
import java.io.File;
import java.net.InetAddress;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;
import mobile.Callbacks;
import mobile.Mobile;
import org.json.JSONObject;

/**
 * The one core of the process: the service starts it, the page calls it through the bridge. Nothing
 * here writes arguments, results or events to the system log.
 */
final class CoreHost implements Bridge.Core {
    private static final String TAG = "EchoFog";
    private static final long START_WAIT_SECONDS = 35; // the binding gives its start 30 s

    private static final CoreHost INSTANCE = new CoreHost();

    static CoreHost get() {
        return INSTANCE;
    }

    /** Told whether the node came up; the message of a failure holds no secret. */
    interface StartListener {
        void started(String error);
    }

    private CompletableFuture<Void> started;
    private volatile Bridge.Page page;

    private CoreHost() {}

    synchronized void start(Context context, StartListener listener) {
        if (started != null && !started.isCompletedExceptionally()) {
            return;
        }
        CompletableFuture<Void> mine = new CompletableFuture<>();
        started = mine;
        Context app = context.getApplicationContext();
        new Thread(() -> {
            try {
                Mobile.start(config(app), callbacks(app), new KeystoreSecretStore());
                mine.complete(null);
                listener.started(null);
            } catch (Exception e) {
                Log.e(TAG, "the core did not start: " + e.getClass().getSimpleName());
                mine.completeExceptionally(e);
                listener.started(String.valueOf(e.getMessage()));
            }
        }, "echofog-start").start();
    }

    /** A call waits for the start: the page asks its first questions while the node comes up. */
    @Override
    public String call(String method, String args) throws Exception {
        CompletableFuture<Void> start;
        synchronized (this) {
            start = started;
        }
        if (start == null) {
            throw new IllegalStateException("not started");
        }
        try {
            start.get(START_WAIT_SECONDS, TimeUnit.SECONDS);
        } catch (ExecutionException e) {
            throw new Exception("the core did not start: " + e.getCause().getMessage());
        } catch (TimeoutException e) {
            throw new Exception("the core did not start in time");
        }
        return Mobile.call(method, args);
    }

    void attach(Bridge.Page next) {
        page = next;
    }

    void detach(Bridge.Page old) {
        if (page == old) {
            page = null;
        }
    }

    void networkChanged() {
        try {
            Mobile.networkChanged();
        } catch (Exception e) {
            Log.w(TAG, "network change not applied: " + e.getClass().getSimpleName());
        }
    }

    synchronized void stop() {
        started = null;
        try {
            Mobile.stop();
        } catch (Exception e) {
            Log.w(TAG, "stop failed: " + e.getClass().getSimpleName());
        }
    }

    private static String config(Context context) throws Exception {
        PowerManager power = context.getSystemService(PowerManager.class);
        ConnectivityManager net = context.getSystemService(ConnectivityManager.class);
        return new JSONObject()
                .put("data_dir", new File(context.getFilesDir(), "core").getAbsolutePath())
                .put("platform", "android")
                .put("low_power", power.isPowerSaveMode())
                .put("metered", net.isActiveNetworkMetered())
                .toString();
    }

    private Callbacks callbacks(Context context) {
        ConnectivityManager net = context.getSystemService(ConnectivityManager.class);
        return new Callbacks() {
            @Override
            public void protect(long fd) {
                // the app runs no VpnService: there is no tunnel a socket could loop into
            }

            @Override
            public String localAddrs() {
                Network active = net.getActiveNetwork();
                LinkProperties props = active == null ? null : net.getLinkProperties(active);
                if (props == null) {
                    return "";
                }
                StringBuilder out = new StringBuilder();
                for (LinkAddress link : props.getLinkAddresses()) {
                    InetAddress a = link.getAddress();
                    if (a.isLoopbackAddress() || a.isLinkLocalAddress()) {
                        continue;
                    }
                    String text = a.getHostAddress();
                    if (text != null) {
                        out.append(text.split("%", 2)[0]).append('\n');
                    }
                }
                return out.toString();
            }

            @Override
            public void onEvent(String json) {
                Bridge.Page to = page;
                if (to != null) {
                    to.post(Bridge.event(json));
                }
            }
        };
    }
}
