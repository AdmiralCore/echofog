package org.echofog.android;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.NetworkRequest;
import android.net.RouteInfo;
import android.net.wifi.WifiManager;
import android.os.ParcelFileDescriptor;

import org.json.JSONObject;

import java.net.Inet4Address;
import java.net.Inet6Address;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.util.ArrayList;
import java.util.List;
import java.util.function.BooleanSupplier;

/**
 * The Wi-Fi network for contacts nearby (auto-lan.md section 8): what the core is told of it, and the binding
 * of its sockets to it. A Wi-Fi network without internet is not the system's default one, so a socket left
 * unbound would go out over mobile data. Nothing is told while no window is on screen.
 */
final class LanHost {
    private final ConnectivityManager net;
    private final WifiManager.MulticastLock lock;
    private final BooleanSupplier visible;
    private Network wifi;
    private LinkProperties link;
    private final LanHold hold = new LanHold();

    LanHost(Context context, BooleanSupplier visible) {
        this.visible = visible;
        net = context.getSystemService(ConnectivityManager.class);
        lock = context.getApplicationContext().getSystemService(WifiManager.class).createMulticastLock("echofog-nearby");
        lock.setReferenceCounted(false);
        NetworkRequest any = new NetworkRequest.Builder()
                .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
                .removeCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .build();
        net.registerNetworkCallback(any, new ConnectivityManager.NetworkCallback() {
            @Override
            public void onLinkPropertiesChanged(Network network, LinkProperties properties) {
                synchronized (LanHost.this) {
                    wifi = network;
                    link = properties;
                }
            }

            @Override
            public void onCapabilitiesChanged(Network network, NetworkCapabilities has) {
                synchronized (LanHost.this) {
                    hold.signIn(network, has.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL));
                }
            }

            @Override
            public void onLost(Network network) {
                synchronized (LanHost.this) {
                    hold.lost(network);
                    if (network.equals(wifi)) {
                        wifi = null;
                        link = null;
                    }
                }
            }
        });
    }

    /** The Wi-Fi network as the core takes it, or "" when there is none to look on. */
    synchronized String network() {
        if (!visible.getAsBoolean()) {
            return "";
        }
        // a network that asks to sign in on a page is a public one
        if (wifi == null || link == null || hold.signIn(wifi) || link.getInterfaceName() == null) {
            return "";
        }
        try {
            LinkAddress own = null;
            for (LinkAddress a : link.getLinkAddresses()) {
                if (a.getAddress() instanceof Inet4Address && !a.getAddress().isLinkLocalAddress()) {
                    own = a;
                    break;
                }
            }
            NetworkInterface face = NetworkInterface.getByName(link.getInterfaceName());
            if (own == null || face == null) {
                return "";
            }
            String gateway4 = "";
            byte[] gateway6 = null;
            for (RouteInfo r : link.getRoutes()) {
                InetAddress g = r.getGateway();
                if (!r.isDefaultRoute() || g == null) {
                    continue;
                }
                if (g instanceof Inet4Address) {
                    gateway4 = g.getHostAddress();
                } else if (g instanceof Inet6Address && g.isLinkLocalAddress()) {
                    gateway6 = g.getAddress();
                }
            }
            List<String> dns = new ArrayList<>();
            for (InetAddress a : link.getDnsServers()) {
                dns.add(a.getHostAddress());
            }
            return new JSONObject()
                    .put("id", LanNetwork.id(gateway4, own.getPrefixLength(), dns, String.valueOf(link.getDomains()),
                            gateway6, wifi.getNetworkHandle()))
                    .put("name", link.getInterfaceName())
                    .put("index", face.getIndex())
                    .put("address", own.getAddress().getHostAddress())
                    .put("prefix", own.getPrefixLength())
                    .toString();
        } catch (Exception e) {
            return "";
        }
    }

    /** Ties a socket of the core to the Wi-Fi network. */
    synchronized void bind(int fd) throws Exception {
        if (wifi == null) {
            throw new Exception("there is no Wi-Fi network");
        }
        try (ParcelFileDescriptor copy = ParcelFileDescriptor.fromFd(fd)) {
            wifi.bindSocket(copy.getFileDescriptor());
        }
    }

    /** The core has a socket of nearby contacts open, or not. */
    synchronized void listening(boolean open) {
        hold.listening(open);
        window();
    }

    /** The window came to the front or left it, or the sockets changed: the lock follows. */
    synchronized void window() {
        if (hold.multicast(visible.getAsBoolean())) {
            lock.acquire();
        } else if (lock.isHeld()) {
            lock.release();
        }
    }
}
