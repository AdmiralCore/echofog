package org.echofog.android;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.RemoteInput;
import android.content.Context;
import android.content.Intent;
import android.graphics.drawable.Icon;
import android.media.AudioAttributes;
import android.net.Uri;
import android.os.Build;

/**
 * One notification per chat, with "Read". Unless the user chose names and text it says "New message"
 * and nothing else: no sender, no chat, no text, on the lock screen or off it. With them it holds the
 * last lines and "Reply", and its public version for the lock screen still says "New message". A
 * stranger's request has a channel of its own without sound or vibration.
 */
final class MessageNotice {
    // one notification of each kind, whatever number came
    private static final int MESSAGE_ID = 2;
    private static final int REQUEST_ID = 3;
    private static final int MENTION_ID = 4;

    private static final ChatNotices CHATS = new ChatNotices();

    private MessageNotice() {}

    /** A message of a chat; false when the event names no chat. */
    static boolean chat(Context context, String event) {
        java.util.Map<String, String> fields = ChatNotices.parse(event);
        if (fields != null) {
            ChatNotices.say(fields, context.getString(R.string.contact_unnamed), context.getString(R.string.album_label));
        }
        ChatNotices.Chat chat = fields == null ? null : CHATS.add(fields);
        if (chat == null) {
            return false;
        }
        post(context, chat, 0);
        return true;
    }

    static void forget(Context context, String key) {
        CHATS.forget(key);
        context.getSystemService(NotificationManager.class).cancel(ChatNotices.idOf(key));
    }

    /** The notification after a reply from it: with the reply, or saying that it waits for the start. */
    static void answered(Context context, String key, String text, boolean sent) {
        ChatNotices.Chat chat = CHATS.answered(key, text);
        if (chat == null || !sent) {
            // the process was started for this action and holds nothing of the chat, or the core is not up
            NotificationManager manager = context.getSystemService(NotificationManager.class);
            if (sent) {
                manager.cancel(ChatNotices.idOf(key));
                return;
            }
            NotificationChannel channel = messages(context);
            manager.createNotificationChannel(channel);
            manager.notify(ChatNotices.idOf(key), new Notification.Builder(context, channel.getId())
                    .setSmallIcon(R.drawable.ic_stat)
                    .setContentTitle(context.getString(R.string.app_name))
                    .setContentText(context.getString(R.string.notice_send_later))
                    .setOnlyAlertOnce(true)
                    .setAutoCancel(true)
                    .build());
            return;
        }
        post(context, chat, Notification.FLAG_ONLY_ALERT_ONCE);
    }

    /** The core refused a reply: its words stay in the notification, so that they are not lost. */
    static void notSent(Context context, String key, String text) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        NotificationChannel channel = messages(context);
        manager.createNotificationChannel(channel);
        manager.notify(ChatNotices.idOf(key), new Notification.Builder(context, channel.getId())
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(context.getString(R.string.notice_not_sent))
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setPublicVersion(new Notification.Builder(context, channel.getId())
                        .setSmallIcon(R.drawable.ic_stat)
                        .setContentTitle(context.getString(R.string.notice_not_sent))
                        .build())
                .setOnlyAlertOnce(true)
                .setAutoCancel(true)
                .build());
    }

    private static NotificationChannel messages(Context context) {
        return sounding(context, NoticeSounds.MESSAGES, R.string.channel_messages,
                NotificationManager.IMPORTANCE_DEFAULT, NoticeSounds.MESSAGE_RAW);
    }

    private static void post(Context context, ChatNotices.Chat chat, int flags) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        NotificationChannel channel = chat.mention
                ? sounding(context, NoticeSounds.MENTIONS, R.string.channel_mentions,
                        NotificationManager.IMPORTANCE_HIGH, NoticeSounds.MENTION_RAW)
                : messages(context);
        manager.createNotificationChannel(channel);
        int id = chat.notificationId();
        PendingIntent open = PendingIntent.getActivity(context, id, new Intent(context, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE);
        String plain = context.getString(chat.mention ? R.string.new_mention : R.string.new_message);
        Notification.Builder out = new Notification.Builder(context, channel.getId())
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(context.getString(R.string.app_name))
                .setContentText(plain)
                .setCategory(Notification.CATEGORY_MESSAGE)
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setContentIntent(open)
                .setAutoCancel(true)
                .setOnlyAlertOnce(true)
                .setNumber(chat.count)
                .addAction(action(context, chat, NoticeReceiver.ACTION_READ, R.string.notice_read).build());
        if (chat.name != null) {
            Notification.MessagingStyle style = new Notification.MessagingStyle(context.getString(R.string.notice_me))
                    .setConversationTitle(chat.name);
            for (ChatNotices.Line line : chat.lines) {
                style.addMessage(line.text == null ? plain : line.text, System.currentTimeMillis(), line.author);
            }
            out.setStyle(style)
                    .setContentTitle(chat.name)
                    .setPublicVersion(new Notification.Builder(context, channel.getId())
                            .setSmallIcon(R.drawable.ic_stat)
                            .setContentTitle(context.getString(R.string.app_name))
                            .setContentText(plain)
                            .build())
                    .addAction(action(context, chat, NoticeReceiver.ACTION_REPLY, R.string.notice_reply)
                            .addRemoteInput(new RemoteInput.Builder(NoticeReceiver.TEXT)
                                    .setLabel(context.getString(R.string.notice_reply)).build())
                            .build());
        }
        manager.notify(id, out.build());
    }

    private static Notification.Action.Builder action(Context context, ChatNotices.Chat chat, String action, int label) {
        boolean reply = NoticeReceiver.ACTION_REPLY.equals(action);
        Intent intent = new Intent(context, NoticeReceiver.class)
                .setAction(action)
                .putExtra("kind", chat.kind)
                .putExtra("chat", chat.id)
                .putExtra("channel", chat.channel)
                .putExtra("thread", chat.thread)
                .putExtra("msg", chat.msg);
        // the system writes the typed reply into the intent, so that one must be mutable (it names its receiver)
        int mutability = !reply ? PendingIntent.FLAG_IMMUTABLE
                : Build.VERSION.SDK_INT >= 31 ? PendingIntent.FLAG_MUTABLE : 0;
        return new Notification.Action.Builder(Icon.createWithResource(context, R.drawable.ic_stat),
                context.getString(label),
                PendingIntent.getBroadcast(context, chat.notificationId(), intent,
                        mutability | PendingIntent.FLAG_UPDATE_CURRENT));
    }

    static void message(Context context) {
        show(context, MESSAGE_ID, sounding(context, NoticeSounds.MESSAGES, R.string.channel_messages,
                NotificationManager.IMPORTANCE_DEFAULT, NoticeSounds.MESSAGE_RAW), R.string.new_message);
    }

    /** The user is named in a chat that may be silenced: it sounds, and still says nothing of who or what. */
    static void mention(Context context) {
        show(context, MENTION_ID, sounding(context, NoticeSounds.MENTIONS, R.string.channel_mentions,
                NotificationManager.IMPORTANCE_HIGH, NoticeSounds.MENTION_RAW), R.string.new_mention);
    }

    static void request(Context context) {
        NotificationChannel quiet = new NotificationChannel("requests",
                context.getString(R.string.channel_requests), NotificationManager.IMPORTANCE_LOW);
        quiet.setSound(null, null);
        quiet.enableVibration(false);
        show(context, REQUEST_ID, quiet, R.string.new_request);
    }

    /** A channel with its own sound from res/raw: the user changes it in the system's settings. */
    private static NotificationChannel sounding(Context context, String id, int name, int importance, String raw) {
        NotificationChannel channel = new NotificationChannel(id, context.getString(name), importance);
        channel.setSound(Uri.parse(NoticeSounds.uri(context.getPackageName(), raw)), new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_NOTIFICATION)
                .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                .build());
        return channel;
    }

    private static void show(Context context, int id, NotificationChannel channel, int text) {
        NotificationManager manager = context.getSystemService(NotificationManager.class);
        for (String old : NoticeSounds.OLD) {
            manager.deleteNotificationChannel(old); // the channels of earlier builds had the system's sound
        }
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
