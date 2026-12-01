package org.echofog.android;

import java.util.concurrent.CompletableFuture;
import java.util.concurrent.Executor;
import java.util.function.Supplier;

/** The one sealing of an account that may go on in the process. */
final class Sealing {
    CompletableFuture<String> running() {
        return null;
    }

    CompletableFuture<String> start(Executor on, Supplier<String> job) {
        return new CompletableFuture<>();
    }
}
