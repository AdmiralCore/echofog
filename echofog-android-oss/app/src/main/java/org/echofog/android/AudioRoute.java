package org.echofog.android;

import java.util.Collection;

/** Where the sound of a call goes (stub). */
final class AudioRoute {
    enum Kind {
        BLUETOOTH,
        WIRED,
        EARPIECE,
        SPEAKER
    }

    private AudioRoute() {}

    static Kind pick(Collection<Kind> have, boolean speakerWanted) {
        return null;
    }
}
