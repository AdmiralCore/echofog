package org.echofog.android;

import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.file.Files;
import java.security.SecureRandom;
import java.util.Base64;
import java.util.regex.Pattern;

/**
 * The copy of a file the user chose, made in the outbox of the app before it is offered. The core is given the copy
 * by the name "folder/name" and nothing else: the page never names a file, and the address the system gave for the
 * file is never passed on.
 */
final class OutboxCopy {
    /** The largest file a phone offers. */
    static final long LIMIT = 2L << 30;
    /** What is left free on the disk for the rest of the app. */
    private static final long RESERVE = 64L << 20;
    private static final int NAME_MAX = 120;
    private static final Pattern REL = Pattern.compile("[A-Za-z0-9_-]{1,64}/[^/\\\\\"\\u0000-\\u001f]{1,200}");
    private static final SecureRandom RANDOM = new SecureRandom();

    /** The file is larger than the limit. */
    static final class TooBig extends IOException {
        private static final long serialVersionUID = 1L;

        TooBig() {
            super("the file is too large");
        }
    }

    private OutboxCopy() {}

    /** Whether rel is a name of a copy as the outbox makes them. */
    static boolean isCopyName(String rel) {
        return rel != null && REL.matcher(rel).matches() && !rel.endsWith("/.") && !rel.endsWith("/..");
    }

    /** A name the file may be kept under: no folders, nothing the file system or the page's JSON would take amiss. */
    static String cleanName(String name) {
        String n = name == null ? "" : name;
        int cut = Math.max(n.lastIndexOf('/'), n.lastIndexOf('\\'));
        n = n.substring(cut + 1);
        StringBuilder b = new StringBuilder();
        for (int i = 0; i < n.length(); i++) {
            char c = n.charAt(i);
            boolean bad = c < 0x20 || c == 0x7f || "\"\\/:*?<>|".indexOf(c) >= 0
                    || Character.getType(c) == Character.FORMAT || Character.getType(c) == Character.CONTROL;
            b.append(bad ? '_' : c);
        }
        String out = b.toString().trim();
        while (out.startsWith(".")) {
            out = out.substring(1).trim();
        }
        while (out.endsWith(".") || out.endsWith(" ")) {
            out = out.substring(0, out.length() - 1);
        }
        if (out.length() > NAME_MAX) {
            int dot = out.lastIndexOf('.');
            String ext = dot > 0 && out.length() - dot <= 16 ? out.substring(dot) : "";
            out = out.substring(0, NAME_MAX - ext.length()) + ext;
        }
        return out.isEmpty() ? "file" : out;
    }

    private static String folderName() {
        byte[] raw = new byte[16];
        RANDOM.nextBytes(raw);
        return Base64.getUrlEncoder().withoutPadding().encodeToString(raw);
    }

    /** Copies in into outbox/folder/name and returns "folder/name"; nothing is left when it fails. */
    static String copy(File outbox, String displayName, InputStream in, long limit) throws IOException {
        if (!outbox.isDirectory() && !outbox.mkdirs() && !outbox.isDirectory()) {
            throw new IOException("no outbox");
        }
        String folder = folderName();
        String name = cleanName(displayName);
        File dir = new File(outbox, folder);
        File root = outbox.getCanonicalFile();
        if (!dir.mkdir() || !dir.getCanonicalFile().getParentFile().equals(root)) {
            throw new IOException("no place for the copy");
        }
        File file = new File(dir, name);
        boolean done = false;
        try {
            if (!file.getCanonicalFile().getParentFile().equals(dir.getCanonicalFile())) {
                throw new IOException("the name leaves the folder");
            }
            long total = 0;
            byte[] buffer = new byte[64 << 10];
            try (OutputStream out = Files.newOutputStream(file.toPath())) {
                for (int n; (n = in.read(buffer)) >= 0; ) {
                    total += n;
                    if (total > limit) {
                        throw new TooBig();
                    }
                    if ((total & ((1 << 20) - 1)) < n && outbox.getUsableSpace() < RESERVE + n) {
                        throw new IOException("no space left on the device");
                    }
                    out.write(buffer, 0, n);
                }
            }
            done = true;
            return folder + "/" + name;
        } finally {
            if (!done) {
                remove(dir);
            }
        }
    }

    /** Removes a copy that was not offered. */
    static void discard(File outbox, String rel) {
        if (!isCopyName(rel)) {
            return;
        }
        try {
            File dir = new File(outbox, rel.substring(0, rel.indexOf('/')));
            if (dir.getCanonicalFile().getParentFile().equals(outbox.getCanonicalFile())) {
                remove(dir);
            }
        } catch (IOException e) {
            // nothing to remove that can be named
        }
    }

    private static void remove(File dir) {
        File[] inside = dir.listFiles();
        if (inside != null) {
            for (File f : inside) {
                f.delete();
            }
        }
        dir.delete();
    }
}
