// SEC-WV-1. The content policy of the window. index.html carries CSP as it is (the test checks they match); the dev
// server alone swaps in devCsp, so a build never has the relaxations.
//
// script-src blob: — the screen sound of the app's own capture plays through an AudioWorklet loaded from a blob URL
// (services/call.service.js); worklets follow script-src. media-src blob: — clip previews (stores/rewind.js).
// img-src data: blob: — QR codes, avatars, pictures of the photo booth. WebRTC and MediaStream (calls, watched
// streams) are not governed by CSP. The Wails scripts (/wails/ipc.js, /wails/runtime.js) come from the same origin.
export const CSP = [
  "default-src 'self'",
  "script-src 'self' blob:",
  "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:",
  "media-src 'self' blob:",
  "font-src 'self' data:",
  "connect-src 'self'",
  "worker-src 'self' blob:",
  "frame-src 'none'",
  "object-src 'none'",
  "base-uri 'none'",
  "form-action 'none'",
].join('; ');

// Vite's dev server: its HMR socket and the `?mock` bridge (lib/dev/mock.js) talk to localhost.
export function devCsp(policy) {
  return policy.replace("connect-src 'self'",
    "connect-src 'self' ws://localhost:* ws://127.0.0.1:* http://localhost:* http://127.0.0.1:*");
}

export function cspPlugin() {
  return {
    name: 'echofog-csp',
    apply: 'serve',
    transformIndexHtml(html) {
      return html.replace(CSP, devCsp(CSP));
    },
  };
}
