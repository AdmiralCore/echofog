package org.echofog.android;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * What the notifications of chats hold: one per chat, with its last lines. The names and the text are
 * there only when the core put them into the event (the user's choice); without them a chat is a
 * count, and its IDs stay inside the app's own intents.
 */
final class ChatNotices {
    static final int LINES = 5;
    /** Ids of the notifications of chats start here; the fixed ones of the app are below. */
    static final int FIRST_ID = 1000;

    static final class Line {
        final String author; // null: the user's own
        final String text;   // null: a message without words (a file, a voice note)

        Line(String author, String text) {
            this.author = author;
            this.text = text;
        }
    }

    static final class Chat {
        String kind = "";
        String id = "";
        String channel = "";
        String thread = "";
        String msg = "";
        /** null: the user did not choose names and text. */
        String name;
        boolean mention;
        int count;
        final List<Line> lines = new ArrayList<>();

        String key() {
            return kind + "|" + id + "|" + channel;
        }

        int notificationId() {
            return idOf(key());
        }

        private void line(Line next) {
            lines.add(next);
            while (lines.size() > LINES) {
                lines.remove(0);
            }
        }
    }

    private final Map<String, Chat> chats = new HashMap<>();

    static int idOf(String key) {
        return FIRST_ID + (key.hashCode() & 0x3fffffff);
    }

    /** Says the labels the core wrote itself (an unnamed contact, an album without a caption) in the phone's words. */
    static void say(Map<String, String> event, String unnamed, String album) {
        word(event, "name", "contact", unnamed);
        word(event, "author", "authorContact", unnamed);
        word(event, "text", "album", album);
    }

    private static void word(Map<String, String> event, String shown, String code, String words) {
        String number = event.get(code);
        if (number != null && event.containsKey(shown)) {
            event.put(shown, String.format(words, number));
        }
    }

    /** The chat of an event of a new message after it; null when the event names no chat. */
    synchronized Chat add(Map<String, String> event) {
        String id = event.get("chat");
        String kind = event.get("chatKind");
        if (id == null || kind == null) {
            return null;
        }
        String channel = event.getOrDefault("channel", "");
        Chat chat = chats.computeIfAbsent(kind + "|" + id + "|" + channel, k -> new Chat());
        chat.kind = kind;
        chat.id = id;
        chat.channel = channel;
        chat.thread = event.getOrDefault("thread", "");
        chat.msg = event.getOrDefault("msg", "");
        chat.name = event.get("name");
        chat.mention |= "true".equals(event.get("loud"));
        chat.count++;
        if (chat.name == null) {
            chat.lines.clear(); // the choice was turned off: nothing of before is shown again
        } else {
            String author = event.get("author");
            chat.line(new Line(author != null ? author : chat.name, event.get("text")));
        }
        return chat;
    }

    /** The user answered from the notification. */
    synchronized Chat answered(String key, String text) {
        Chat chat = chats.get(key);
        if (chat != null && chat.name != null) {
            chat.line(new Line(null, text));
        }
        return chat;
    }

    synchronized void forget(String key) {
        chats.remove(key);
    }

    synchronized void clear() {
        chats.clear();
    }

    /**
     * Reads a flat JSON object of strings, booleans and numbers, as the core's events are. null for
     * anything else, trailing characters included.
     */
    static Map<String, String> parse(String json) {
        if (json == null || !json.startsWith("{") || !json.endsWith("}")) {
            return null;
        }
        Map<String, String> out = new HashMap<>();
        int[] at = {1};
        int end = json.length() - 1;
        while (at[0] < end) {
            String key = string(json, at);
            if (key == null || at[0] >= end || json.charAt(at[0]++) != ':') {
                return null;
            }
            String value;
            if (json.charAt(at[0]) == '"') {
                value = string(json, at);
            } else {
                int from = at[0];
                while (at[0] < end && json.charAt(at[0]) != ',') {
                    at[0]++;
                }
                value = json.substring(from, at[0]);
                if (!value.matches("true|false|-?[0-9]+")) {
                    return null;
                }
            }
            if (value == null) {
                return null;
            }
            out.put(key, value);
            if (at[0] < end && (json.charAt(at[0]++) != ',' || at[0] == end)) {
                return null;
            }
        }
        return out;
    }

    private static String string(String s, int[] at) {
        if (at[0] >= s.length() || s.charAt(at[0]) != '"') {
            return null;
        }
        StringBuilder out = new StringBuilder();
        for (int i = at[0] + 1; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"') {
                at[0] = i + 1;
                return out.toString();
            }
            if (c != '\\') {
                out.append(c);
                continue;
            }
            if (++i >= s.length()) {
                return null;
            }
            char e = s.charAt(i);
            switch (e) {
                case 'n': out.append('\n'); break;
                case 't': out.append('\t'); break;
                case 'r': out.append('\r'); break;
                case 'b': out.append('\b'); break;
                case 'f': out.append('\f'); break;
                case 'u':
                    if (i + 4 >= s.length() || !s.substring(i + 1, i + 5).matches("[0-9a-fA-F]{4}")) {
                        return null;
                    }
                    out.append((char) Integer.parseInt(s.substring(i + 1, i + 5), 16));
                    i += 4;
                    break;
                default: out.append(e);
            }
        }
        return null;
    }
}
