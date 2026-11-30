package org.echofog.android;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;

/**
 * The foreground service that keeps the core: while its notification shows, the system lets the node
 * run. It also tells the core when the device's network changes.
 */
public final class CoreService extends Service {
    private static final String CHANNEL = "core";
    private static final int NOTIFICATION = 1;
    private static final long NETWORK_SETTLE_MS = 1500;

    private final Handler main = new Handler(Looper.getMainLooper());
    private final Runnable networkSettled =
            () -> new Thread(() -> CoreHost.get().networkChanged(), "echofog-network").start();
    private ConnectivityManager.NetworkCallback networks;

    @Override
    public void onCreate() {
        super.onCreate();
        NotificationChannel channel = new NotificationChannel(
                CHANNEL, getString(R.string.channel_core), NotificationManager.IMPORTANCE_LOW);
        getSystemService(NotificationManager.class).createNotificationChannel(channel);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        Notification shown = notification(getString(R.string.core_running));
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                startForeground(NOTIFICATION, shown, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
            } else {
                startForeground(NOTIFICATION, shown);
            }
        } catch (IllegalStateException e) {
            // Android 12+ may refuse a service it restarts from the background: wait for the
            // window to ask again instead of crashing in a loop
            stopSelf();
            return START_NOT_STICKY;
        }
        CoreHost.get().start(this, error -> {
            if (error != null) {
                main.post(() -> getSystemService(NotificationManager.class)
                        .notify(NOTIFICATION, notification(getString(R.string.core_failed, error))));
            }
        });
        watchNetwork();
        return START_STICKY;
    }

    private Notification notification(String text) {
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setContentIntent(open)
                .setOngoing(true)
                .build();
    }

    private void watchNetwork() {
        if (networks != null) {
            return;
        }
        networks = new ConnectivityManager.NetworkCallback() {
            private void settle() {
                main.removeCallbacks(networkSettled);
                main.postDelayed(networkSettled, NETWORK_SETTLE_MS);
            }

            @Override
            public void onAvailable(Network network) {
                settle();
            }

            @Override
            public void onLost(Network network) {
                settle();
            }

            @Override
            public void onLinkPropertiesChanged(Network network, LinkProperties properties) {
                settle();
            }
        };
        getSystemService(ConnectivityManager.class).registerDefaultNetworkCallback(networks);
    }

    @Override
    public void onDestroy() {
        if (networks != null) {
            getSystemService(ConnectivityManager.class).unregisterNetworkCallback(networks);
            networks = null;
        }
        main.removeCallbacks(networkSettled);
        CoreHost.get().stop(); // only queued: the main thread does not wait for the node
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
