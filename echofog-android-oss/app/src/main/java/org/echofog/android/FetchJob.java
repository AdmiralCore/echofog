package org.echofog.android;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import android.util.Log;

/**
 * Delivery without a push service: the system runs this about every 15 minutes (later while the phone
 * dozes) and it fetches the mailbox once (FetchRun). A message that comes raises the notification
 * through the core's event, as at any other time.
 */
public final class FetchJob extends JobService {
    private static final int ID = 1;
    // the events of a fetch reach the app from another thread, shortly after the fetch returns
    private static final long EVENTS_SETTLE_MS = 2000;

    static void schedule(Context context) {
        JobScheduler scheduler = context.getSystemService(JobScheduler.class);
        if (scheduler.getPendingJob(ID) != null) {
            return; // scheduling it again would start the period over
        }
        scheduler.schedule(new JobInfo.Builder(ID, new ComponentName(context, FetchJob.class))
                .setPeriodic(FetchRun.PERIOD_MS)
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setRequiresBatteryNotLow(true)
                .build());
    }

    @Override
    public boolean onStartJob(JobParameters params) {
        new Thread(() -> {
            String outcome = FetchRun.run(CoreHost.get().fetchSteps(this));
            Log.i("EchoFog", "scheduled fetch: " + outcome);
            try {
                Thread.sleep(EVENTS_SETTLE_MS);
            } catch (InterruptedException ignored) {
                Thread.currentThread().interrupt();
            }
            jobFinished(params, false);
        }, "echofog-fetch").start();
        return true;
    }

    @Override
    public boolean onStopJob(JobParameters params) {
        return false; // the next period comes; the fetch has its own time limit
    }
}
