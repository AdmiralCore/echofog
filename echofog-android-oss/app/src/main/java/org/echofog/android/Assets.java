package org.echofog.android;

import java.util.Locale;

/**
 * Which asset of the package answers a request of the web view. The page lives on an origin of its
 * own that resolves nowhere (.invalid); every request is answered from the package or refused.
 */
final class Assets {
    /** The same name as ANDROID_HOST in frontend/src/lib/android/bridge.js. */
    static final String HOST = "app.echofog.invalid";
    static final String ORIGIN = "https://" + HOST;
    private static final String ROOT = "www/";

    private Assets() {}

    /** The asset for a request, or null when the package does not answer it. path is decoded. */
    static String pathFor(String scheme, String host, String path) {
        if (!"https".equals(scheme) || !HOST.equals(host) || path == null) {
            return null;
        }
        if (path.isEmpty() || path.equals("/")) {
            return ROOT + "index.html";
        }
        if (path.charAt(0) != '/' || path.indexOf('\\') >= 0) {
            return null;
        }
        for (String part : path.substring(1).split("/", -1)) {
            if (part.isEmpty() || part.equals(".") || part.equals("..")) {
                return null;
            }
        }
        return ROOT + path.substring(1);
    }

    static String mimeFor(String asset) {
        String name = asset.toLowerCase(Locale.ROOT);
        int dot = name.lastIndexOf('.');
        switch (dot < 0 ? "" : name.substring(dot + 1)) {
            case "js":
            case "mjs":
                return "text/javascript"; // a module script is refused with any other type
            case "css":
                return "text/css";
            case "html":
                return "text/html";
            case "json":
                return "application/json";
            case "svg":
                return "image/svg+xml";
            case "png":
                return "image/png";
            case "jpg":
            case "jpeg":
                return "image/jpeg";
            case "webp":
                return "image/webp";
            case "woff":
                return "font/woff";
            case "woff2":
                return "font/woff2";
            case "ttf":
                return "font/ttf";
            case "wasm":
                return "application/wasm";
            default:
                return "application/octet-stream";
        }
    }
}
