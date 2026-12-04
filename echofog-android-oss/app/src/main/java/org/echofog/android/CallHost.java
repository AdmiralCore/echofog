package org.echofog.android;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import mobile.Mobile;
import org.json.JSONObject;

/** The phone's side of CallGate, for the one call of the process. */
final class CallHost implements CallGate.Phone {
    /** The code of the permission question asked for a call. */
    static final int REQUEST_PERMISSIONS = 2;
    private static final String TAG = "EchoFog";

    private static final CallHost INSTANCE = new CallHost();

    static CallHost get() {
        return INSTANCE;
    }

    private final Handler main = new Handler(Looper.getMainLooper());
    // the core is asked off the main thread
    private final ExecutorService core = Executors.newSingleThreadExecutor();
    private final CallGate gate = new CallGate(this, (ms, task) -> {
        main.postDelayed(task, ms);
        return () -> main.removeCallbacks(task);
    });
    private Context context; // the application's
    private CallAudio audio;
    private Activity window; // the one that shows the page, if any
    private Runnable reload;

    private CallHost() {}

    CallGate gate() {
        return gate;
    }

    /** The window that shows the page: it asks the questions and can load the page anew. */
    void attach(Activity shown, Runnable reloadPage) {
        context = shown.getApplicationContext();
        window = shown;
        reload = reloadPage;
    }

    void detach(Activity gone) {
        if (window == gone) {
            window = null;
            reload = null;
        }
    }

    /** Where the sound goes, on the user's word; nothing outside a call. */
    void speaker(boolean on) {
        main.post(() -> {
            if (audio != null) {
                audio.speaker(on);
            }
        });
    }

    /** An event of the core, from any thread. */
    void event(String json) {
        if (gate.inCall()) {
            main.post(() -> gate.event(json));
        }
    }

    @Override
    public boolean windowVisible() {
        return window != null && CoreHost.get().windowVisible();
    }

    @Override
    public boolean micAllowed() {
        return context.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED;
    }

    @Override
    public void askMic() {
        Activity at = window;
        main.post(() -> {
            if (at == null || at.isFinishing() || at.isDestroyed()) {
                gate.micAnswered();
                return;
            }
            List<String> ask = new ArrayList<>();
            ask.add(Manifest.permission.RECORD_AUDIO);
            // for the calls that ring later; the call goes on without it
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU
                    && at.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS)
                            != PackageManager.PERMISSION_GRANTED) {
                ask.add(Manifest.permission.POST_NOTIFICATIONS);
            }
            at.requestPermissions(ask.toArray(new String[0]), REQUEST_PERMISSIONS);
        });
    }

    @Override
    public void askUser(int ticket, String invite) {}

    @Override
    public void tellPage(String event) {}

    @Override
    public void startService() {
        context.startForegroundService(new Intent(context, CallService.class));
    }

    @Override
    public void stopService() {
        context.stopService(new Intent(context, CallService.class));
    }

    @Override
    public void audio(boolean call) {
        main.post(() -> {
            if (audio == null) {
                audio = new CallAudio(context, main);
            }
            if (call) {
                audio.start();
            } else {
                audio.stop();
            }
        });
    }

    @Override
    public void keepCore(boolean call) {
        CoreHost.get().call(call);
    }

    @Override
    public void leaveCore() {
        core.execute(() -> {
            try {
                Mobile.call("LeaveRoom", "[]");
            } catch (Exception e) {
                Log.w(TAG, "the call was not left in the core: " + e.getClass().getSimpleName());
            }
        });
    }

    @Override
    public void dropPage() {
        main.post(() -> {
            if (reload != null) {
                reload.run();
            }
        });
    }

    @Override
    public void checkRoom() {
        core.execute(() -> {
            try {
                if (new JSONObject(Mobile.call("GetCallRoster", "[]")).optString("callId").isEmpty()) {
                    main.post(gate::roomGone);
                }
            } catch (Exception e) {
                Log.w(TAG, "the call cannot be looked up: " + e.getClass().getSimpleName());
            }
        });
    }
}
