package org.echofog.android;

import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Which network this is (auto-lan.md section 8), from what the system tells of a link without the location
 * permission. A network whose router has an IPv6 link-local address made of its hardware address is the same
 * network the next time; any other is told apart only until it is left.
 */
final class LanNetwork {
    private LanNetwork() {}

    /**
     * The identifier of the network: "net:..." for one that can be remembered, "tmp:..." for one that cannot.
     *
     * @param gateway6 the 16 bytes of the IPv6 default gateway, or null
     * @param handle   the system's handle of this connection to the network
     */
    static String id(String gateway4, int prefix, List<String> dns, String domains, byte[] gateway6, long handle) {
        List<String> servers = new ArrayList<>(dns);
        Collections.sort(servers);
        StringBuilder of = new StringBuilder("echofog/lan/network")
                .append('\n').append(gateway4)
                .append('\n').append(prefix)
                .append('\n').append(servers)
                .append('\n').append(domains);
        boolean lasting = fromHardware(gateway6);
        if (lasting) {
            for (byte b : gateway6) {
                of.append(':').append(b);
            }
        } else {
            of.append('\n').append(handle);
        }
        try {
            byte[] sum = MessageDigest.getInstance("SHA-256").digest(of.toString().getBytes(StandardCharsets.UTF_8));
            StringBuilder out = new StringBuilder(lasting ? "net:" : "tmp:");
            for (int i = 0; i < 16; i++) {
                out.append(String.format("%02x", sum[i] & 0xff));
            }
            return out.toString();
        } catch (NoSuchAlgorithmException e) {
            throw new IllegalStateException(e);
        }
    }

    // a link-local address built of a hardware address (fe80::…ff:fe…); fe80::1 and the like name no router
    private static boolean fromHardware(byte[] a) {
        return a != null && a.length == 16 && (a[0] & 0xff) == 0xfe && (a[1] & 0xc0) == 0x80
                && (a[11] & 0xff) == 0xff && (a[12] & 0xff) == 0xfe;
    }
}
