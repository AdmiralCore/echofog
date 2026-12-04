package org.echofog.android;

import java.io.IOException;
import java.io.InputStream;

/**
 * The picture of the own profile, picked in the system's picker. The page gets the bytes of the picture
 * and nothing else: no address, no path, no name. Pure Java: the picker is behind Chooser.
 */
final class AvatarPick {
    /** The largest file that is read. */
    static final int MAX_BYTES = 8 << 20;

    /** Opens the system's picker; false when it cannot. */
    interface Chooser {
        boolean open();
    }

    interface Source {
        InputStream open() throws IOException;
    }

    AvatarPick(Chooser chooser, String ownPackage) {}

    /** The page asks for a picture. */
    void request(Bridge.Reply reply) {}

    /** The picker's answer: the address of the file, or null when nothing was picked. */
    void picked(String uri, Source source) {}

    /** The page that asked is gone. */
    void drop() {}
}
