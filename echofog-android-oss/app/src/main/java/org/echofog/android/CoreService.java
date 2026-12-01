package org.echofog.android;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.graphics.drawable.Icon;
import android.os.Build;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;

/**
 * The foreground service that keeps the connection, for a user who agreed to it (ConnectionChoice):
 * while its notification shows, the system lets the node run. Without it the core is suspended while
 * the window is hidden, and the scheduled job (FetchJob) fetches the mail.
 */
public final class CoreService extends Service {
    private static final String CHANNEL = "core";
    private static final int NOTIFICATION = 1;
    /** The notification's button: withdraw the consent to stay connected. */
    private static final String ACTION_RELEASE = "org.echofog.android.RELEASE";

    private final Handler main = new Handler(Looper.getMainLooper());

    @Override
    public void onCreate() {
        super.onCreate();
        NotificationChannel channel = new NotificationChannel(
                CHANNEL, getString(R.string.channel_core), NotificationManager.IMPORTANCE_LOW);
        getSystemService(NotificationManager.class).createNotificationChannel(channel);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && ACTION_RELEASE.equals(intent.getAction())) {
            // the consent is withdrawn: from here the scheduled job fetches; the core is suspended, not
            // stopped
            CoreHost.choice(this).answer(false);
            stopForeground(Service.STOP_FOREGROUND_REMOVE);
            stopSelf();
            return START_NOT_STICKY;
        }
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
        if (!CoreHost.choice(this).granted()) {
            // the consent is gone (a restart by the system after it was withdrawn)
            stopForeground(Service.STOP_FOREGROUND_REMOVE);
            stopSelf();
            return START_NOT_STICKY;
        }
        CoreHost.get().service(true);
        FetchJob.schedule(this);
        return START_STICKY;
    }

    private Notification notification(String text) {
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE);
        PendingIntent release = PendingIntent.getService(this, 1,
                new Intent(this, CoreService.class).setAction(ACTION_RELEASE), PendingIntent.FLAG_IMMUTABLE);
        return new Notification.Builder(this, CHANNEL)
                .addAction(new Notification.Action.Builder(Icon.createWithResource(this, R.drawable.ic_stat),
                        getString(R.string.release_connection), release).build())
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setContentIntent(open)
                .setOngoing(true)
                .build();
    }

    @Override
    public void onDestroy() {
        CoreHost.get().service(false); // the core is not stopped: it is suspended while nothing shows
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
