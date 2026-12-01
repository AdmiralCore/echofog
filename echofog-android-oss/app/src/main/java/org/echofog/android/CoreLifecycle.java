package org.echofog.android;

import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;

/**
 * Starts the core and runs what has to follow it, in the order asked, on one thread of its own: the
 * main thread never waits for the core.
 *
 * <p>The core is never stopped while the process lives; it is suspended instead (CoreState). A phone
 * that starts and stops it over and over in one process risks the hang of a refused memory lock
 * (docs/design/android-client.md §4), and a process that ends takes the core with it.
 */
final class CoreLifecycle {
    interface Step {
        void run() throws Exception;
    }

    private static final String DOWN = "the core did not start"; // bridge.js looks for these words

    private final Step starter;
    private final ExecutorService order = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "echofog-core");
        t.setDaemon(true);
        return t;
    });
    private CompletableFuture<Void> started;

    CoreLifecycle(Step starter) {
        this.starter = starter;
    }

    /** Asks for a running core; the future ends when it runs or could not start. */
    synchronized CompletableFuture<Void> start() {
        if (started != null && !started.isCompletedExceptionally()) {
            return started;
        }
        CompletableFuture<Void> mine = new CompletableFuture<>();
        started = mine;
        order.execute(() -> {
            try {
                starter.run();
                mine.complete(null);
            } catch (Throwable e) {
                mine.completeExceptionally(e);
            }
        });
        return mine;
    }

    /** Runs step after everything asked for before it. A step that fails is passed over. */
    void then(Step step) {
        order.execute(() -> {
            try {
                step.run();
            } catch (Exception ignored) {
                // the step reports what it has to
            }
        });
    }

    /** Waits for the core. Throws, with words the page knows, when it does not run. */
    void await(long seconds) throws Exception {
        CompletableFuture<Void> mine;
        synchronized (this) {
            mine = started;
        }
        if (mine == null) {
            throw new Exception(DOWN + ": it is not running");
        }
        try {
            mine.get(seconds, TimeUnit.SECONDS);
        } catch (ExecutionException e) {
            throw new Exception(DOWN + ": " + e.getCause().getMessage());
        } catch (TimeoutException e) {
            throw new Exception(DOWN + " in time");
        }
    }
}
