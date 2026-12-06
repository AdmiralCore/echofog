package org.echofog.android;

import java.io.File;
import java.io.IOException;
import java.io.InputStream;

/** The copy of a file the user chose, made in the outbox of the app before it is offered. */
final class OutboxCopy {
    /** The largest file a phone offers. */
    static final long LIMIT = 2L << 30;

    /** The file is larger than the limit. */
    static final class TooBig extends IOException {
        private static final long serialVersionUID = 1L;

        TooBig() {
            super("the file is too large");
        }
    }

    private OutboxCopy() {}

    /** Copies in into outbox/folder/name and returns "folder/name"; nothing is left when it fails. */
    static String copy(File outbox, String displayName, InputStream in, long limit) throws IOException {
        return null;
    }

    /** Removes a copy that was not offered. */
    static void discard(File outbox, String rel) {}
}
