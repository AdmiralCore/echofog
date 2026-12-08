package org.echofog.android;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;
import android.util.Log;

/**
 * The foreground service of a call: while it runs the microphone records with the screen off or the
 * window behind others. It lives exactly as long as the call (CallGate), and its notification names
 * nobody.
 */
public final class CallService extends Service {
    /** The extra of an intent that changes the kind of the running service: true, a camera service too. */
    static final String CAMERA = "camera";
    private static final String CHANNEL = "call";
    private static final int NOTIFICATION = 20;

    @Override
    public void onCreate() {
        super.onCreate();
        getSystemService(NotificationManager.class).createNotificationChannel(new NotificationChannel(
                CHANNEL, getString(R.string.channel_call), NotificationManager.IMPORTANCE_LOW));
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        if (intent != null && CallHost.get().gate().action(intent.getAction())) {
            if (!CallHost.get().gate().inCall()) {
                stopSelf(); // also when the notification outlived its call
            }
            return START_NOT_STICKY;
        }
        PendingIntent open = PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE);
        Notification shown = new Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(getString(R.string.call_running))
                .setContentIntent(open)
                .addAction(new Notification.Action.Builder(null, getString(R.string.call_end),
                        PendingIntent.getService(this, 1,
                                new Intent(this, CallService.class).setAction(CallGate.HANGUP),
                                PendingIntent.FLAG_IMMUTABLE))
                        .build())
                .setCategory(Notification.CATEGORY_CALL)
                .setOngoing(true)
                .build();
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                int type = ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE;
                if (intent != null && intent.getBooleanExtra(CAMERA, false)) {
                    type |= ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA;
                }
                startForeground(NOTIFICATION, shown, type);
            } else {
                startForeground(NOTIFICATION, shown);
            }
        } catch (IllegalStateException | SecurityException e) {
            if (intent != null && intent.getBooleanExtra(CAMERA, false)) {
                // the camera could not be kept: the call stays as it was, a voice call
                Log.w("EchoFog", "the camera service was refused: " + e.getClass().getSimpleName());
                CallHost.get().gate().cameraServiceFailed();
                return START_NOT_STICKY;
            }
            // Android refuses a microphone service the user does not see being started
            Log.w("EchoFog", "the service of the call was refused: " + e.getClass().getSimpleName());
            CallHost.get().gate().serviceFailed();
            stopSelf();
            return START_NOT_STICKY;
        }
        if (intent == null || !CallHost.get().gate().serviceStarted()) {
            stopForeground(Service.STOP_FOREGROUND_REMOVE);
            stopSelf();
        }
        return START_NOT_STICKY; // a call does not come back by itself
    }

    @Override
    public void onDestroy() {
        CallHost.get().gate().serviceGone(); // does nothing when the gate stopped it
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
