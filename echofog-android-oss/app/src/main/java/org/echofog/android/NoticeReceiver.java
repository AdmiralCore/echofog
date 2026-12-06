package org.echofog.android;

import android.app.RemoteInput;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.os.Bundle;
import mobile.Mobile;

/** "Reply" and "Read" of a notification of a chat: done in the core without opening the window. */
public class NoticeReceiver extends BroadcastReceiver {
    static final String ACTION_REPLY = "org.echofog.android.REPLY";
    static final String ACTION_READ = "org.echofog.android.READ";
    static final String TEXT = "text";

    static final NoticeQueue.Core CORE = new NoticeQueue.Core() {
        @Override
        public boolean running() {
            return CoreHost.get().running();
        }

        @Override
        public void reply(String kind, String chat, String channel, String thread, String text) throws Exception {
            Mobile.notifyReply(kind, chat, channel, thread, text);
        }

        @Override
        public void markRead(String kind, String chat, String channel, String msg) throws Exception {
            Mobile.notifyMarkRead(kind, chat, channel, msg);
        }
    };

    /** Sends what waited for the start; what the core refuses is said in its chat's notification. */
    static void flush(Context context) {
        for (NoticeQueue.Action refused : queue(context).flush(CORE)) {
            if (refused.reply) {
                MessageNotice.notSent(context, refused.kind + "|" + refused.chat + "|" + refused.channel, refused.text);
            }
        }
    }

    /** One for the process: two over the same preferences would lose or repeat an answer. */
    static synchronized NoticeQueue queue(Context context) {
        SharedPreferences kept = context.getApplicationContext().getSharedPreferences("notice-queue", Context.MODE_PRIVATE);
        return SHARED != null ? SHARED : (SHARED = new NoticeQueue(new NoticeQueue.Kept() {
            @Override
            public String read() {
                return kept.getString("queue", "");
            }

            @Override
            public void write(String value) {
                kept.edit().putString("queue", value).commit(); // on a thread of its own: not to be lost
            }
        }));
    }

    private static volatile NoticeQueue SHARED;

    @Override
    public void onReceive(Context context, Intent intent) {
        Context app = context.getApplicationContext();
        boolean reply = ACTION_REPLY.equals(intent.getAction());
        if (!reply && !ACTION_READ.equals(intent.getAction())) {
            return;
        }
        String kind = intent.getStringExtra("kind");
        String chat = intent.getStringExtra("chat");
        String channel = intent.getStringExtra("channel");
        String at = intent.getStringExtra(reply ? "thread" : "msg");
        Bundle typed = reply ? RemoteInput.getResultsFromIntent(intent) : null;
        CharSequence text = typed == null ? null : typed.getCharSequence(TEXT);
        if (kind == null || chat == null || (reply && (text == null || text.toString().trim().isEmpty()))) {
            return;
        }
        String key = kind + "|" + chat + "|" + channel;
        NoticeQueue.Action action = new NoticeQueue.Action(reply, kind, chat, channel, at, reply ? text.toString() : "");
        PendingResult done = goAsync();
        new Thread(() -> {
            try {
                NoticeQueue.Done result = queue(app).run(action, CORE);
                if (!reply) {
                    if (result != NoticeQueue.Done.FAILED) {
                        MessageNotice.forget(app, key);
                    }
                } else if (result == NoticeQueue.Done.FAILED) {
                    MessageNotice.notSent(app, key, action.text);
                } else {
                    MessageNotice.answered(app, key, action.text, result == NoticeQueue.Done.SENT);
                }
            } finally {
                done.finish();
            }
        }, "echofog-notice").start();
    }
}
