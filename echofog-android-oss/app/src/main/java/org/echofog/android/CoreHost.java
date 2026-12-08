package org.echofog.android;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.os.Handler;
import android.os.Looper;
import android.os.PowerManager;
import android.util.Log;
import java.io.File;
import java.net.InetAddress;
import mobile.Callbacks;
import mobile.Mobile;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * The one core of the process: the service or the scheduled job starts it, the page calls it through
 * the bridge. Nothing here writes arguments, results or events to the system log.
 */
final class CoreHost implements Bridge.Core {
    private static final String TAG = "EchoFog";
    private static final long START_WAIT_SECONDS = 35; // the binding gives its start 30 s
    private static final long NETWORK_SETTLE_MS = 1500;

    private static final CoreHost INSTANCE = new CoreHost();

    static CoreHost get() {
        return INSTANCE;
    }

    /** Told whether the node came up; the message of a failure holds no secret. */
    interface StartListener {
        void started(String error);
    }

    private final CoreLifecycle life = new CoreLifecycle(this::startCore);
    private final Handler main = new Handler(Looper.getMainLooper());
    // a change of state is queued behind the start of the core, so the main thread never waits
    private final CoreState state = new CoreState(
            next -> life.then(() -> Mobile.background(next)),
            (ms, task) -> {
                main.postDelayed(task, ms);
                return () -> main.removeCallbacks(task);
            });
    private volatile Context context; // the application's, set before the first start
    private volatile LanHost lan;
    private volatile Bridge.Page page;
    private boolean watching; // guarded by this
    private final Runnable networkSettled =
            () -> new Thread(this::networkChanged, "echofog-network").start();

    private CoreHost() {}

    static String dataDir(Context context) {
        return new File(context.getApplicationContext().getFilesDir(), "core").getAbsolutePath();
    }

    /**
     * Whether the account was made. When that cannot be told it counts as made: then nothing offers
     * to make one, and the start of the core says what is wrong.
     */
    static boolean accountExists(Context context) {
        try {
            return Mobile.hasAccount(dataDir(context));
        } catch (Exception e) {
            Log.w(TAG, "the account cannot be looked up: " + e.getClass().getSimpleName());
            return true;
        }
    }

    /** The user's answer about staying connected, kept in the app's private preferences. */
    static ConnectionChoice choice(Context context) {
        SharedPreferences kept = context.getApplicationContext().getSharedPreferences("host", Context.MODE_PRIVATE);
        return new ConnectionChoice(key -> kept.getString(key, null),
                (key, value) -> kept.edit().putString(key, value).apply());
    }

    /**
     * Tells the core of changes of the network and of power saving, for as long as the process lives: with the
     * service or without it. A change of the network is passed on once it has settled.
     */
    private synchronized void watchNetwork() {
        if (watching) {
            return;
        }
        watching = true;
        watchPower();
        context.getSystemService(ConnectivityManager.class)
                .registerDefaultNetworkCallback(new ConnectivityManager.NetworkCallback() {
                    private void settle() {
                        main.removeCallbacks(networkSettled);
                        main.postDelayed(networkSettled, NETWORK_SETTLE_MS);
                    }

                    @Override
                    public void onAvailable(Network network) {
                        settle();
                    }

                    @Override
                    public void onLost(Network network) {
                        settle();
                    }

                    @Override
                    public void onLinkPropertiesChanged(Network network, LinkProperties properties) {
                        settle();
                    }
                });
    }

    /** Passes a change of power saving on to the core, behind its start. */
    private void watchPower() {
        PowerManager power = context.getSystemService(PowerManager.class);
        context.registerReceiver(new BroadcastReceiver() {
            @Override
            public void onReceive(Context from, Intent intent) {
                life.then(() -> Mobile.lowPower(power.isPowerSaveMode()));
            }
        }, new IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED));
    }

    private void startCore() throws Exception {
        // an account is made on the app's own screens only: the binding would make one by itself
        if (!accountExists(context)) {
            throw new Exception("there is no account yet");
        }
        String as = state.current();
        Mobile.start(config(context, as), callbacks(context), new KeystoreSecretStore());
        state.coreStarted(as); // once for each start that succeeded
        Mobile.setCountryHint(LinkCountry.ofTelephony(context));
        watchNetwork();
        Context from = context;
        // answers given from a notification while nothing ran; a thread of its own: it waits for sends
        new Thread(() -> {
            try {
                life.await(START_WAIT_SECONDS); // this step ends the start: wait until it is told
                NoticeReceiver.flush(from);
            } catch (Exception ignored) {
                // the next start tries again
            }
        }, "echofog-queued").start();
    }

    /** Whether the core is up. */
    boolean running() {
        try {
            life.await(0);
            return true;
        } catch (Exception e) {
            return false;
        }
    }

    /** The window is in front of the user, or not. */
    void window(boolean visible) {
        state.window(visible);
        LanHost nearby = lan;
        if (nearby != null) {
            nearby.window(); // the core may not run again until the app is back
        }
    }

    /** A call runs, or not. */
    void call(boolean running) {
        state.call(running);
    }

    boolean windowVisible() {
        return state.windowVisible();
    }

    /** The foreground service lives, or not. */
    void service(boolean alive) {
        state.service(alive);
    }

    /** What the scheduled job does with the core. */
    FetchRun.Steps fetchSteps(Context from) {
        return new FetchRun.Steps() {
            @Override
            public boolean accountExists() {
                return CoreHost.accountExists(from);
            }

            @Override
            public boolean windowVisible() {
                // a call keeps the core busy by itself, as a window in front does
                return state.windowVisible() || CallHost.get().gate().inCall();
            }

            @Override
            public void networkChanged() {
                CoreHost.this.networkChanged();
            }

            @Override
            public void startCore() {
                start(from, error -> {}); // awaitCore reports a failure
            }

            @Override
            public void awaitCore() throws Exception {
                life.await(START_WAIT_SECONDS);
            }

            @Override
            public void fetch(int seconds) throws Exception {
                Mobile.fetchOnce(seconds);
            }
        };
    }

    void start(Context from, StartListener listener) {
        context = from.getApplicationContext();
        CallHost.get().init(context);
        life.start().whenComplete((ok, e) -> {
            if (e != null) {
                Log.e(TAG, "the core did not start: " + e.getClass().getSimpleName());
            }
            listener.started(e == null ? null : String.valueOf(e.getMessage()));
        });
    }

    /** A call waits for the start: the page asks its first questions while the node comes up. */
    @Override
    public String call(String method, String args) throws Exception {
        life.await(START_WAIT_SECONDS);
        String out = Mobile.call(method, args);
        if ("ChatMarkRead".equals(method)) {
            readInWindow(args); // the user has the chat open: its notification goes
        }
        return out;
    }

    private void readInWindow(String args) {
        try {
            JSONObject ref = new JSONArray(args).getJSONObject(0);
            MessageNotice.forget(context, ref.getString("kind") + "|" + ref.getString("id") + "|" + ref.optString("channel", ""));
        } catch (JSONException e) {
            Log.w(TAG, "a read mark without a chat");
        }
    }

    /** An event of the host itself for the page, if one is there. */
    void tell(String json) {
        Bridge.Page to = page;
        if (to != null) {
            to.post(Bridge.event(json));
        }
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
            Mobile.setCountryHint(LinkCountry.ofTelephony(context));
            Mobile.networkChanged();
        } catch (Exception e) {
            Log.w(TAG, "network change not applied: " + e.getClass().getSimpleName());
        }
    }

    private static String config(Context context, String background) throws Exception {
        PowerManager power = context.getSystemService(PowerManager.class);
        ConnectivityManager net = context.getSystemService(ConnectivityManager.class);
        return new JSONObject()
                .put("data_dir", dataDir(context))
                .put("platform", "android")
                .put("background", background)
                .put("low_power", power.isPowerSaveMode())
                .put("metered", net.isActiveNetworkMetered())
                .toString();
    }

    private Callbacks callbacks(Context context) {
        ConnectivityManager net = context.getSystemService(ConnectivityManager.class);
        if (lan == null) {
            lan = new LanHost(context, state::windowVisible); // one for the life of the process
        }
        return new Callbacks() {
            @Override
            public String nearbyNetwork() {
                return lan.network();
            }

            @Override
            public void bindNearby(long fd) throws Exception {
                lan.bind((int) fd);
            }

            @Override
            public void nearbyListening(boolean open) {
                lan.listening(open);
            }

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
                CallHost.get().event(json);
                switch (Alerts.of(json, state.windowVisible())) {
                    case MESSAGE:
                        if (!MessageNotice.chat(context, json)) {
                            MessageNotice.message(context);
                        }
                        break;
                    case MENTION:
                        if (!MessageNotice.chat(context, json)) {
                            MessageNotice.mention(context);
                        }
                        break;
                    case REQUEST:
                        MessageNotice.request(context);
                        break;
                    default:
                        break;
                }
                Bridge.Page to = page;
                if (to != null) {
                    to.post(Bridge.event(json));
                }
            }
        };
    }
}
