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

    /** What one action does with the core; it throws when it was not done. */
    interface Core {
        /** Whether the core runs: what fails while it does will fail again. */
        boolean running();

        void reply(String kind, String chat, String channel, String thread, String text) throws Exception;

        void markRead(String kind, String chat, String channel, String msg) throws Exception;
    }

    enum Done {
        SENT,
        /** The core does not run yet: kept until it does. */
        LATER,
        /** The core runs and refused (no right to write, a chat that is gone): not kept, the user is told. */
        FAILED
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

    /** Does the action now; keeps it only when the core does not run. */
    Done run(Action action, Core core) {
        try {
            action.run(core);
            return Done.SENT;
        } catch (Exception e) {
            if (core.running()) {
                return Done.FAILED;
            }
            add(action);
            if (core.running()) {
                flush(core); // it came up in between, and its own flush may be over
            }
            return Done.LATER;
        }
    }

    synchronized void add(Action a) {
        String line = String.join(",", a.reply ? "r" : "m", pack(a.kind), pack(a.chat), pack(a.channel), pack(a.at), pack(a.text));
        String before = kept.read();
        kept.write(before == null || before.isEmpty() ? line : before + "\n" + line);
    }

    /**
     * Does what waits, in its order. What fails while the core runs is dropped and returned, so that the
     * user is told; otherwise it stays for the next start.
     */
    synchronized List<Action> flush(Core core) {
        List<Action> refused = new ArrayList<>();
        String all = kept.read();
        if (all == null || all.isEmpty()) {
            return refused;
        }
        List<String> left = new ArrayList<>();
        for (String line : all.split("\n")) {
            String[] f = line.split(",", -1);
            if (f.length != 6) {
                continue;
            }
            Action action = new Action("r".equals(f[0]), unpack(f[1]), unpack(f[2]), unpack(f[3]), unpack(f[4]), unpack(f[5]));
            try {
                action.run(core);
            } catch (Exception e) {
                if (core.running()) {
                    refused.add(action);
                } else {
                    left.add(line);
                }
            }
        }
        kept.write(String.join("\n", left));
        return refused;
    }

    private static String pack(String s) {
        return Base64.getEncoder().encodeToString((s == null ? "" : s).getBytes(StandardCharsets.UTF_8));
    }

    private static String unpack(String s) {
        return new String(Base64.getDecoder().decode(s), StandardCharsets.UTF_8);
    }
}
