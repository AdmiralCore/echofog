package org.echofog.android;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** The "decline" of the incoming call's notification. Not exported. */
public final class RingReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context context, Intent intent) {
        CallHost.get().ringer().decline(intent.getStringExtra(RingActivity.CALL));
        RingNotice.cancel(context); // a notification left behind by a process that has ended
    }
}
