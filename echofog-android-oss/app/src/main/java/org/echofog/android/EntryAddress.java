package org.echofog.android;

import java.net.URI;
import java.net.URISyntaxException;
import java.util.regex.Pattern;

/** The address an entry line names, for the dialog that asks about it. */
final class EntryAddress {
    private static final Pattern SCHEME = Pattern.compile("reality2-quic|reality2-tcp|noise3");

    private EntryAddress() {}

    /** "host:port" of an address line, as the core would dial it; null for a link or anything else. */
    static String of(String line) {
        if (line == null) {
            return null;
        }
        try {
            URI u = new URI(line.trim());
            // the core refuses a name before an @, which a reader could take for the host
            if (u.getScheme() == null || !SCHEME.matcher(u.getScheme()).matches() || u.getRawUserInfo() != null
                    || u.getHost() == null || u.getPort() < 1 || u.getPort() > 65535) {
                return null;
            }
            return u.getHost() + ":" + u.getPort();
        } catch (URISyntaxException e) {
            return null;
        }
    }
}
