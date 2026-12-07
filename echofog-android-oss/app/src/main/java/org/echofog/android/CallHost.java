package org.echofog.android;

import android.Manifest;
import android.app.Activity;
import android.app.AlertDialog;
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
import java.util.function.Consumer;
import mobile.Mobile;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** The phone's side of CallGate, for the one call of the process. */
final class CallHost implements CallGate.Phone {
    /** The code of the permission question asked for a call. */
    static final int REQUEST_PERMISSIONS = 2;
    static final int REQUEST_CAMERA = 5;
    private static final String TAG = "EchoFog";
    private static final String INCOMING = "\"event\":\"call:incoming\"";
    private static final String ELSEWHERE = "\"event\":\"call:elsewhere\"";
    private static final String ACCEPTED = "{\"event\":\"call:accept\"}";

    private static final CallHost INSTANCE = new CallHost();

    static CallHost get() {
        return INSTANCE;
    }

    private final Handler main = new Handler(Looper.getMainLooper());
    // the core is asked off the main thread
    private final ExecutorService core = Executors.newSingleThreadExecutor();
    private final CoreState.Timer timer = (ms, task) -> {
        main.postDelayed(task, ms);
        return () -> main.removeCallbacks(task);
    };
    private final CallGate gate = new CallGate(this, timer);
    private final Ringer ringer = new Ringer(new Ringer.Bell() {
        @Override
        public void show(Ringer.Ring ring) {
            RingNotice.show(context, ring);
            if (windowVisible()) {
                context.startActivity(RingActivity.intent(context, RingActivity.SHOW, ring.callId));
            }
        }

        @Override
        public void hide() {
            RingNotice.cancel(context);
            Runnable open = ringScreen;
            if (open != null) {
                main.post(open);
            }
        }

        @Override
        public void tellPage() {
            CallHost.this.tellPage(ACCEPTED);
        }
    }, gate, timer);
    private volatile Runnable ringScreen; // closes the ring's screen, if one is open
    private AlertDialog question; // main thread only
    private Context context; // the application's
    private CallAudio audio;
    private Activity window; // the one that shows the page, if any
    private Runnable reload;

    private CallHost() {}

    CallGate gate() {
        return gate;
    }

    Ringer ringer() {
        return ringer;
    }

    /** The application's context: set before the core can say anything. */
    void init(Context application) {
        context = application;
    }

    void ringScreen(Runnable close) {
        ringScreen = close;
    }

    void ringScreenGone(Runnable close) {
        if (ringScreen == close) {
            ringScreen = null;
        }
    }

    /** The app's window is in front again: a call accepted meanwhile can be taken up. */
    void windowShown() {
        tellPage(ACCEPTED);
    }

    /** The ring the user accepted, as the page takes it, once; "null" when there is none to take now. */
    String accepted() {
        Ringer.Ring ring = windowVisible() ? ringer.taken() : null;
        if (ring == null) {
            return "null";
        }
        try {
            return new JSONObject()
                    .put("callId", ring.callId)
                    .put("coordinator", ring.coordinator)
                    .put("from", ring.from)
                    .put("name", ring.name == null ? JSONObject.NULL : ring.name)
                    .toString();
        } catch (JSONException e) {
            return "null";
        }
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

    /**
     * Where the sound goes: moved to the speaker or back when on says so, and told to reply as the page
     * takes it. Nothing is moved outside a call.
     */
    void route(Boolean on, Consumer<String> reply) {
        main.post(() -> {
            if (audio != null && on != null) {
                audio.speaker(on);
            }
            String now = audio == null ? "" : audio.current();
            reply.accept("{\"route\":\"" + now + "\"}");
        });
    }

    /** An event of the core, from any thread. */
    void event(String json) {
        if (json.contains(INCOMING)) {
            incoming(json);
        } else if (json.contains(ELSEWHERE)) {
            elsewhere(json);
        }
        if (gate.inCall()) {
            main.post(() -> gate.event(json));
        }
    }

    /** An invitation of a contact: it rings while the user stays connected, or looks at the app. */
    private void incoming(String json) {
        core.execute(() -> {
            try {
                JSONObject data = new JSONObject(json).getJSONObject("data");
                String from = data.optString("from");
                String alias = alias("peer_id", from);
                main.post(() -> {
                    if (windowVisible() || CoreHost.choice(context).granted()) {
                        ringer.incoming(data.optString("callId"), data.optString("coordinator"), from, alias);
                    }
                });
            } catch (JSONException e) {
                Log.w(TAG, "an invitation cannot be read");
            }
        });
    }

    /** The user's "decline": the ring stops here, the caller is refused and the account's other devices are told. */
    void refuse(String callId) {
        if (callId == null) {
            return;
        }
        ringer.decline(callId);
        core.execute(() -> {
            try {
                Mobile.call("DeclineCall", new JSONArray().put(callId).toString());
            } catch (Exception e) {
                Log.w(TAG, "a call cannot be declined");
            }
        });
    }

    /** Another device of the account answered or refused the call: stop ringing. Queued behind its invitation. */
    private void elsewhere(String json) {
        core.execute(() -> {
            try {
                String callId = new JSONObject(json).getJSONObject("data").optString("callId");
                main.post(() -> ringer.decline(callId));
            } catch (JSONException e) {
                Log.w(TAG, "an event of a call cannot be read");
            }
        });
    }

    /** The alias of the contact whose field is value, or null. Off the main thread. */
    private String alias(String field, String value) {
        try {
            JSONArray contacts = new JSONArray(Mobile.call("GetContacts", "[]"));
            for (int i = 0; i < contacts.length(); i++) {
                JSONObject c = contacts.getJSONObject(i);
                if (value != null && value.equalsIgnoreCase(c.optString(field))) {
                    String alias = c.optString("alias");
                    String unnamed = Mobile.unnamedContact(alias);
                    return unnamed.isEmpty() ? alias : context.getString(R.string.contact_unnamed, unnamed);
                }
            }
        } catch (Exception e) {
            Log.w(TAG, "the contacts cannot be read: " + e.getClass().getSimpleName());
        }
        return null;
    }

    @Override
    public void askUser(int ticket, String invite) {
        core.execute(() -> {
            String called = invite == null ? null : Bridge.firstString(invite);
            String name = called == null ? null : Ringer.name(alias("pub_key", called), called);
            main.post(() -> ask(ticket, invite != null, name));
        });
    }

    /** The host's own question before a call: the page cannot answer it. */
    private void ask(int ticket, boolean calling, String name) {
        if (question != null) {
            question.dismiss(); // an earlier question, whose answer counts for nothing now
        }
        Activity at = window;
        if (at == null || at.isFinishing() || at.isDestroyed()) {
            gate.userAnswered(ticket, false);
            return;
        }
        String text = !calling ? at.getString(R.string.call_ask_start)
                : name == null ? at.getString(R.string.call_ask_unknown) : at.getString(R.string.call_ask, name);
        AlertDialog asked = new AlertDialog.Builder(at)
                .setMessage(text)
                .setPositiveButton(calling ? R.string.call_do : R.string.call_start,
                        (dialog, which) -> gate.userAnswered(ticket, true))
                .setNegativeButton(R.string.confirm_no, null)
                .setOnDismissListener(dialog -> {
                    if (question == dialog) {
                        question = null;
                    }
                    gate.userAnswered(ticket, false); // a yes came first and counts
                })
                .create();
        question = asked;
        asked.show();
        // a window drawn over the dialog must not get the user's yes
        asked.getButton(AlertDialog.BUTTON_POSITIVE).setFilterTouchesWhenObscured(true);
    }

    @Override
    public void tellPage(String event) {
        CoreHost.get().tell(event);
    }

    @Override
    public boolean windowVisible() {
        return window != null && CoreHost.get().windowVisible();
    }

    @Override
    public boolean cameraAllowed() {
        return context.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED;
    }

    @Override
    public void askCamera() {
        Activity at = window;
        main.post(() -> {
            if (at == null || at.isFinishing() || at.isDestroyed()) {
                gate.cameraAnswered();
                return;
            }
            at.requestPermissions(new String[] {Manifest.permission.CAMERA}, REQUEST_CAMERA);
        });
    }

    @Override
    public void cameraService(boolean on) {
        context.startForegroundService(new Intent(context, CallService.class).putExtra(CallService.CAMERA, on));
    }

    /** The window went behind others. */
    void windowHidden() {
        gate.windowHidden();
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
