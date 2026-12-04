package org.echofog.android;

import android.app.Activity;
import android.app.KeyguardManager;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.os.Bundle;
import android.view.Gravity;
import android.view.WindowManager;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * The host's own screen of an incoming call: the name and two buttons, over the lock screen too, where
 * it names nobody. Nothing of the app is shown behind the lock: accepting asks to unlock first. Not
 * exported: only the app's notification (and the system on its behalf) opens it.
 */
public final class RingActivity extends Activity {
    static final String SHOW = "org.echofog.android.RING";
    static final String ACCEPT = "org.echofog.android.ACCEPT";
    static final String CALL = "call";

    private String callId;
    private Runnable closed;
    private boolean accepting; // "accept" was pressed in the notification: taken up once the screen shows

    static Intent intent(Context context, String action, String callId) {
        return new Intent(context, RingActivity.class)
                .setAction(action)
                .putExtra(CALL, callId)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TOP);
    }

    @Override
    @SuppressWarnings("deprecation") // the window flags are the only way before Android 8.1
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
            setShowWhenLocked(true);
            setTurnScreenOn(true);
        } else {
            getWindow().addFlags(WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED
                    | WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON);
        }
        take(getIntent());
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        take(intent);
    }

    private void take(Intent intent) {
        callId = intent.getStringExtra(CALL);
        Ringer.Ring ring = CallHost.get().ringer().ringing();
        if (ring == null || !ring.callId.equals(callId)) {
            finish();
            return;
        }
        if (closed == null) {
            closed = this::finish;
        }
        CallHost.get().ringScreen(closed);
        show(ring);
        accepting = ACCEPT.equals(intent.getAction());
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (accepting) {
            accepting = false;
            accept(); // the system unlocks for a screen that is shown
        }
    }

    private void show(Ringer.Ring ring) {
        boolean locked = getSystemService(KeyguardManager.class).isKeyguardLocked();
        LinearLayout column = new LinearLayout(this);
        column.setOrientation(LinearLayout.VERTICAL);
        column.setGravity(Gravity.CENTER);
        int pad = (int) (24 * getResources().getDisplayMetrics().density);
        column.setPadding(pad, pad, pad, pad);
        TextView name = new TextView(this);
        name.setTextSize(28);
        name.setGravity(Gravity.CENTER);
        name.setText(locked ? getString(R.string.app_name) : RingNotice.title(this, ring));
        TextView what = new TextView(this);
        what.setGravity(Gravity.CENTER);
        what.setPadding(0, pad / 2, 0, pad * 2);
        what.setText(R.string.ring_incoming);
        column.addView(name);
        column.addView(what);
        column.addView(button(R.string.ring_accept, this::accept));
        column.addView(button(R.string.ring_decline, () -> {
            CallHost.get().ringer().decline(callId);
            finish();
        }));
        setContentView(column);
    }

    private Button button(int text, Runnable pressed) {
        Button b = new Button(this);
        b.setText(text);
        b.setFilterTouchesWhenObscured(true); // a window drawn over it must not press it
        b.setOnClickListener(v -> pressed.run());
        return b;
    }

    private void accept() {
        KeyguardManager lock = getSystemService(KeyguardManager.class);
        if (!lock.isKeyguardLocked()) {
            proceed();
            return;
        }
        lock.requestDismissKeyguard(this, new KeyguardManager.KeyguardDismissCallback() {
            @Override
            public void onDismissSucceeded() {
                proceed();
            }
        });
    }

    private void proceed() {
        if (CallHost.get().ringer().accept(callId)) {
            // the call itself starts from the app's window: a microphone service needs one in front
            startActivity(new Intent(this, MainActivity.class)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        }
        finish();
    }

    @Override
    protected void onDestroy() {
        CallHost.get().ringScreenGone(closed);
        super.onDestroy();
    }
}
