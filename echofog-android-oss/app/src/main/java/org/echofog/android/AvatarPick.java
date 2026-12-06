package org.echofog.android;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.Base64;

/**
 * The picture of the own profile, picked in the system's picker. The page gets the bytes of the picture
 * and nothing else: no address, no path, no name. What it does with them (the check of the kind, the
 * shrinking) is the desktop's code. Pure Java: the picker is behind Chooser.
 */
final class AvatarPick {
    /** The largest file that is read. */
    static final int MAX_BYTES = 8 << 20;

    private static final String CONTENT = "content://";
    private static final String CANCELLED = "{\"cancelled\":true}";

    /** Opens the system's picker; false when it cannot. */
    interface Chooser {
        boolean open();
    }

    interface Source {
        InputStream open() throws IOException;
    }

    private final Chooser chooser;
    private final String ownPackage;
    private Bridge.Reply waiting; // the page's request while the picker is up

    AvatarPick(Chooser chooser, String ownPackage) {
        this.chooser = chooser;
        this.ownPackage = ownPackage;
    }

    /** The page asks for a picture. */
    void request(Bridge.Reply reply) {
        synchronized (this) {
            if (waiting != null) {
                reply.ok(CANCELLED); // one picker at a time
                return;
            }
            waiting = reply;
        }
        if (!chooser.open()) {
            answer(take(), error("unreadable"));
        }
    }

    /** The picker's answer: the address of the file, or null when nothing was picked. Reads the file. */
    void picked(String uri, Source source) {
        Bridge.Reply reply = take();
        if (reply == null) {
            return;
        }
        answer(reply, uri == null ? CANCELLED : read(uri, source));
    }

    /** The page that asked is gone. */
    synchronized void drop() {
        waiting = null;
    }

    private synchronized Bridge.Reply take() {
        Bridge.Reply reply = waiting;
        waiting = null;
        return reply;
    }

    private static void answer(Bridge.Reply reply, String json) {
        if (reply != null) {
            reply.ok(json);
        }
    }

    private static String error(String word) {
        return "{\"error\":\"" + word + "\"}";
    }

    private String read(String uri, Source source) {
        if (!lent(uri)) {
            return error("unreadable");
        }
        try (InputStream in = source.open()) {
            if (in == null) {
                return error("unreadable");
            }
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] part = new byte[64 << 10];
            for (int n = in.read(part); n >= 0; n = in.read(part)) {
                if (out.size() + n > MAX_BYTES) {
                    return error("tooBig");
                }
                out.write(part, 0, n);
            }
            byte[] all = out.toByteArray();
            return isPicture(all) ? "{\"data\":\"" + Base64.getEncoder().encodeToString(all) + "\"}" : error("badType");
        } catch (IOException | RuntimeException e) {
            return error("unreadable"); // its text may name the file
        }
    }

    // Only what another app's provider lends: an answer that names a file, or a provider of this app, would
    // make the host read the app's own files and hand them to the page.
    private boolean lent(String uri) {
        if (!uri.startsWith(CONTENT)) {
            return false;
        }
        String rest = uri.substring(CONTENT.length());
        int end = 0;
        while (end < rest.length() && "/?#".indexOf(rest.charAt(end)) < 0) {
            end++;
        }
        String authority = rest.substring(0, end);
        // an escape could name a provider of this app after the system decodes it, and the
        // system does not tell capitals apart; a user before the provider (10@media) is the work profile's
        if (authority.isEmpty() || authority.indexOf('%') >= 0) {
            return false;
        }
        return !authority.toLowerCase(java.util.Locale.ROOT).contains(ownPackage.toLowerCase(java.util.Locale.ROOT));
    }

    /** PNG, JPEG or WebP by the first bytes, as the screens check it. */
    private static boolean isPicture(byte[] b) {
        return starts(b, 0, 0xff, 0xd8, 0xff) || starts(b, 0, 0x89, 'P', 'N', 'G')
                || starts(b, 0, 'R', 'I', 'F', 'F') && starts(b, 8, 'W', 'E', 'B', 'P');
    }

    private static boolean starts(byte[] b, int at, int... signature) {
        if (b.length < at + signature.length) {
            return false;
        }
        for (int i = 0; i < signature.length; i++) {
            if ((b[at + i] & 0xff) != signature[i]) {
                return false;
            }
        }
        return true;
    }
}
