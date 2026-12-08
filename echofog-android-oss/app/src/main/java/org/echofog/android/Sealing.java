package org.echofog.android;

import java.util.concurrent.CompletableFuture;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.function.Supplier;

/**
 * The one sealing of an account that may go on in the process. A window made again while the keystore
 * works joins it: it must not offer to make another account, whose phrase the user would write down
 * for nothing.
 */
final class Sealing {
    private CompletableFuture<String> current; // guarded by this

    /** The sealing that goes on, or null. Its value is null for success, or the failure's text. */
    synchronized CompletableFuture<String> running() {
        return current == null || current.isDone() ? null : current;
    }

    /** Runs job, unless a sealing goes on already: then that one is the answer and job is dropped. */
    synchronized CompletableFuture<String> start(Executor on, Supplier<String> job) {
        CompletableFuture<String> going = running();
        if (going != null) {
            return going;
        }
        CompletableFuture<String> mine = new CompletableFuture<>();
        current = mine;
        try {
            on.execute(() -> {
                try {
                    mine.complete(job.get());
                } catch (Throwable e) {
                    mine.complete(e.getClass().getSimpleName()); // its text may hold anything
                }
            });
        } catch (RejectedExecutionException e) {
            mine.complete(e.getClass().getSimpleName());
        }
        return mine;
    }
}
