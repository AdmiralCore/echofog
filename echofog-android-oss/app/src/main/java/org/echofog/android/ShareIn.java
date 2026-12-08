package org.echofog.android;

import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * What another app shares with this one (ACTION_SEND, SEND_MULTIPLE): a text and the addresses of files in the system's
 * content. The host keeps it until the window has asked who gets it. The window is told the text and the count of files,
 * never an address: each file is read from its address by the host only when the user's chat is named, copied into the
 * outbox (OutboxCopy), and the address is forgotten after that. Only content:// is taken: a file: address would
 * reach the app's own files.
 */
final class ShareIn {
    static final String SEND = "android.intent.action.SEND";
    static final String SEND_MULTIPLE = "android.intent.action.SEND_MULTIPLE";
    static final int MAX_FILES = 20;
    static final int MAX_TEXT = 16000;
    static final int MAX_URI = 2048;
    private static final String PREFIX = "content://";

    private String text = "";
    private final ArrayDeque<String> files = new ArrayDeque<>();

    /** Keeps what the intent carries instead of what was kept; false (and nothing changes) when it carries nothing usable. */
    synchronized boolean offer(String action, String body, List<String> uris) {
        if (!SEND.equals(action) && !SEND_MULTIPLE.equals(action)) {
            return false;
        }
        String clean = cleanText(body);
        List<String> kept = new ArrayList<>();
        if (uris != null) {
            for (String u : uris) {
                if (kept.size() >= MAX_FILES) {
                    break;
                }
                if (usable(u)) {
                    kept.add(u);
                }
            }
        }
        if (clean.isEmpty() && kept.isEmpty()) {
            return false;
        }
        text = clean;
        files.clear();
        files.addAll(kept);
        return true;
    }

    private static boolean usable(String u) {
        return u != null && u.length() <= MAX_URI && u.length() > PREFIX.length()
                && u.substring(0, PREFIX.length()).toLowerCase(Locale.ROOT).equals(PREFIX);
    }

    private static String cleanText(String body) {
        if (body == null) {
            return "";
        }
        String s = body.length() > MAX_TEXT ? body.substring(0, MAX_TEXT) : body;
        StringBuilder b = new StringBuilder();
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '\r') {
                continue;
            }
            if (c < 0x20 && c != '\n' && c != '\t' || c == 0x7f) {
                continue;
            }
            b.append(c);
        }
        return b.toString();
    }

    /** {"text":"…","files":N} for the window, or "null" when nothing waits. */
    synchronized String summary() {
        if (text.isEmpty() && files.isEmpty()) {
            return "null";
        }
        StringBuilder b = new StringBuilder("{\"text\":\"");
        for (int i = 0; i < text.length(); i++) {
            char c = text.charAt(i);
            switch (c) {
                case '"':
                    b.append("\\\"");
                    break;
                case '\\':
                    b.append("\\\\");
                    break;
                case '\n':
                    b.append("\\n");
                    break;
                case '\t':
                    b.append("\\t");
                    break;
                default:
                    if (c < 0x20) {
                        b.append(String.format(Locale.ROOT, "\\u%04x", (int) c));
                    } else {
                        b.append(c);
                    }
            }
        }
        return b.append("\",\"files\":").append(files.size()).append('}').toString();
    }

    /** The address of the next file, once; null when none is left. */
    synchronized String nextFile() {
        return files.poll();
    }

    /** Forgets all of it. */
    synchronized void drop() {
        text = "";
        files.clear();
    }
}
