package org.echofog.android;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.media.AudioAttributes;
import android.net.Uri;
import android.os.Build;

/**
 * The notification of an incoming call: the contact's name, "accept" and "decline". A lock screen that
 * hides contents shows that somebody calls, not who.
 */
final class RingNotice {
    private static final String CHANNEL = NoticeSounds.RING;
    private static final int ID = 21;

    private RingNotice() {}

    static String title(Context context, Ringer.Ring ring) {
        return ring.name == null ? context.getString(R.string.ring_unknown) : ring.name;
    }

    static void show(Context context, Ringer.Ring ring) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        NotificationChannel channel = new NotificationChannel(
                CHANNEL, context.getString(R.string.channel_ring), NotificationManager.IMPORTANCE_HIGH);
        // the tune of the app, repeating until the call is answered (FLAG_INSISTENT), with a vibration of its own
        channel.setSound(Uri.parse(NoticeSounds.uri(context.getPackageName(), NoticeSounds.RING_RAW)), new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE)
                .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                .build());
        channel.enableVibration(true);
        channel.setVibrationPattern(NoticeSounds.RING_VIBRATION);
        manager.deleteNotificationChannel("ring"); // the channel of earlier builds had the system's ringtone
        manager.createNotificationChannel(channel);
        PendingIntent screen = PendingIntent.getActivity(context, 1,
                RingActivity.intent(context, RingActivity.SHOW, ring.callId), flags());
        PendingIntent accept = PendingIntent.getActivity(context, 2,
                RingActivity.intent(context, RingActivity.ACCEPT, ring.callId), flags());
        PendingIntent decline = PendingIntent.getBroadcast(context, 3,
                new Intent(context, RingReceiver.class).putExtra(RingActivity.CALL, ring.callId), flags());
        Notification hidden = new Notification.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(context.getString(R.string.app_name))
                .setContentText(context.getString(R.string.ring_incoming))
                .build();
        Notification.Builder shown = new Notification.Builder(context, CHANNEL)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(title(context, ring))
                .setContentText(context.getString(R.string.ring_incoming))
                .setCategory(Notification.CATEGORY_CALL)
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setPublicVersion(hidden)
                .setOngoing(true)
                .setTimeoutAfter(Ringer.RING_MS)
                .setContentIntent(screen)
                .addAction(new Notification.Action.Builder(null, context.getString(R.string.ring_decline), decline)
                        .build())
                .addAction(new Notification.Action.Builder(null, context.getString(R.string.ring_accept), accept)
                        .build());
        // over the lock screen only where the system lets the app; elsewhere an ordinary heads-up one
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE || manager.canUseFullScreenIntent()) {
            shown.setFullScreenIntent(screen, true);
        }
        Notification ringing = shown.build();
        ringing.flags |= Notification.FLAG_INSISTENT; // it rings until answered or taken away
        manager.notify(ID, ringing);
    }

    static void cancel(Context context) {
        context.getSystemService(NotificationManager.class).cancel(ID);
    }

    private static int flags() {
        return PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT;
    }
}
