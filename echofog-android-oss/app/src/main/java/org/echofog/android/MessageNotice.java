package org.echofog.android;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;

/**
 * "New message", and nothing else: no sender, no chat, no text, on the lock screen or off it. A
 * stranger's request has a channel of its own without sound or vibration.
 */
final class MessageNotice {
    // one notification of each kind, whatever number came
    private static final int MESSAGE_ID = 2;
    private static final int REQUEST_ID = 3;
    private static final int MENTION_ID = 4;

    private MessageNotice() {}

    static void message(Context context) {
        show(context, MESSAGE_ID, new NotificationChannel("messages",
                context.getString(R.string.channel_messages), NotificationManager.IMPORTANCE_DEFAULT),
                R.string.new_message);
    }

    /** The user is named in a chat that may be silenced: it sounds, and still says nothing of who or what. */
    static void mention(Context context) {
        show(context, MENTION_ID, new NotificationChannel("mentions",
                context.getString(R.string.channel_mentions), NotificationManager.IMPORTANCE_HIGH),
                R.string.new_mention);
    }

    static void request(Context context) {
        NotificationChannel quiet = new NotificationChannel("requests",
                context.getString(R.string.channel_requests), NotificationManager.IMPORTANCE_LOW);
        quiet.setSound(null, null);
        quiet.enableVibration(false);
        show(context, REQUEST_ID, quiet, R.string.new_request);
    }

    private static void show(Context context, int id, NotificationChannel channel, int text) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        manager.createNotificationChannel(channel);
        PendingIntent open = PendingIntent.getActivity(context, id, new Intent(context, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE);
        // without the permission to notify, the system drops this quietly
        manager.notify(id, new Notification.Builder(context, channel.getId())
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(context.getString(R.string.app_name))
                .setContentText(context.getString(text))
                .setCategory(Notification.CATEGORY_MESSAGE)
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setContentIntent(open)
                .setAutoCancel(true)
                .setOnlyAlertOnce(true)
                .build());
    }

    static void cancel(Context context) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        manager.cancel(MESSAGE_ID);
        manager.cancel(REQUEST_ID);
        manager.cancel(MENTION_ID);
    }
}
