package org.echofog.android;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Base64;
import java.util.List;

/**
 * Answers and "read" marks given from a notification while the core did not run: kept in the app's
 * private preferences until it does, so that no text is lost.
 */
final class NoticeQueue {
    /** Where the queue is kept. */
    interface Kept {
        String read();

        void write(String value);
    }

    /** What one action does with the core; it throws while the core cannot. */
    interface Core {
        void reply(String kind, String chat, String channel, String thread, String text) throws Exception;

        void markRead(String kind, String chat, String channel, String msg) throws Exception;
    }

    static final class Action {
        final boolean reply;
        final String kind;
        final String chat;
        final String channel;
        /** The thread of a reply, the message read up to for a mark. */
        final String at;
        final String text;

        Action(boolean reply, String kind, String chat, String channel, String at, String text) {
            this.reply = reply;
            this.kind = kind;
            this.chat = chat;
            this.channel = channel;
            this.at = at;
            this.text = text;
        }

        void run(Core core) throws Exception {
            if (reply) {
                core.reply(kind, chat, channel, at, text);
            } else {
                core.markRead(kind, chat, channel, at);
            }
        }
    }

    private final Kept kept;

    NoticeQueue(Kept kept) {
        this.kept = kept;
    }

    /** Does the action now; keeps it when the core cannot. Returns whether it was done. */
    boolean run(Action action, Core core) {
        try {
            action.run(core);
            return true;
        } catch (Exception e) {
            add(action);
            return false;
        }
    }

    synchronized void add(Action a) {
        String line = String.join(",", a.reply ? "r" : "m", pack(a.kind), pack(a.chat), pack(a.channel), pack(a.at), pack(a.text));
        String before = kept.read();
        kept.write(before == null || before.isEmpty() ? line : before + "\n" + line);
    }

    /** Does what waits, in its order; what fails stays, for the next start. */
    synchronized void flush(Core core) {
        String all = kept.read();
        if (all == null || all.isEmpty()) {
            return;
        }
        List<String> left = new ArrayList<>();
        for (String line : all.split("\n")) {
            String[] f = line.split(",", -1);
            if (f.length != 6) {
                continue;
            }
            try {
                new Action("r".equals(f[0]), unpack(f[1]), unpack(f[2]), unpack(f[3]), unpack(f[4]), unpack(f[5])).run(core);
            } catch (Exception e) {
                left.add(line);
            }
        }
        kept.write(String.join("\n", left));
    }

    private static String pack(String s) {
        return Base64.getEncoder().encodeToString((s == null ? "" : s).getBytes(StandardCharsets.UTF_8));
    }

    private static String unpack(String s) {
        return new String(Base64.getDecoder().decode(s), StandardCharsets.UTF_8);
    }
}
