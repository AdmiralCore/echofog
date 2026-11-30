package org.echofog.android;

import java.util.concurrent.CompletableFuture;
import java.util.concurrent.ExecutionException;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.TimeoutException;

/**
 * Starts and stops the core in the order asked, on one thread of its own. start and stop only queue
 * the work, so the main thread never waits for the core: a stop waits for calls in flight, and a
 * start that comes meanwhile (a service destroyed and created again) runs after it.
 */
final class CoreLifecycle {
    interface Node {
        void start() throws Exception;

        void stop() throws Exception;
    }

    private static final String DOWN = "the core did not start"; // bridge.js looks for these words

    private final Node node;
    private final ExecutorService order = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "echofog-core");
        t.setDaemon(true);
        return t;
    });
    /** The start that the last request wants, or null when the core is to be stopped. */
    private CompletableFuture<Void> wanted;

    CoreLifecycle(Node node) {
        this.node = node;
    }

    /** Asks for a running core; the future ends when it runs or could not start. */
    synchronized CompletableFuture<Void> start() {
        if (wanted != null && !wanted.isCompletedExceptionally()) {
            return wanted;
        }
        CompletableFuture<Void> mine = new CompletableFuture<>();
        wanted = mine;
        order.execute(() -> {
            try {
                node.start();
                mine.complete(null);
            } catch (Throwable e) {
                mine.completeExceptionally(e);
            }
        });
        return mine;
    }

    synchronized void stop() {
        if (wanted == null) {
            return;
        }
        wanted = null;
        order.execute(() -> {
            try {
                node.stop();
            } catch (Exception ignored) {
                // the node reports it; the next start finds out what is left
            }
        });
    }

    /** Waits for the start that is wanted now. Throws, with words the page knows, when there is none. */
    void await(long seconds) throws Exception {
        CompletableFuture<Void> start;
        synchronized (this) {
            start = wanted;
        }
        if (start == null) {
            throw new Exception(DOWN + ": it is not running");
        }
        try {
            start.get(seconds, TimeUnit.SECONDS);
        } catch (ExecutionException e) {
            throw new Exception(DOWN + ": " + e.getCause().getMessage());
        } catch (TimeoutException e) {
            throw new Exception(DOWN + " in time");
        }
    }
}
