// What a log line holds of a call. The ID of a call is its secret: the line gets the first eight characters of
// its SHA-256, the same the core writes (calllog.Call, the delivery journal), so the lines of both still meet.
// A log line is written at once, so the hash is counted here: crypto.subtle only answers later.

const PRIMES = [];
for (let n = 2; PRIMES.length < 64; n++) if (PRIMES.every((p) => n % p)) PRIMES.push(n);
const frac = (x) => ((x - Math.floor(x)) * 0x100000000) >>> 0;
const H = PRIMES.slice(0, 8).map((p) => frac(Math.sqrt(p)));
const K = PRIMES.map((p) => frac(Math.cbrt(p)));
const rot = (x, n) => (x >>> n) | (x << (32 - n));

/** The first word of the SHA-256 of a text. */
function sha256Head(text) {
  const bytes = new TextEncoder().encode(text);
  const data = new Uint8Array(((bytes.length + 8) >> 6) * 64 + 64);
  data.set(bytes);
  data[bytes.length] = 0x80;
  const view = new DataView(data.buffer);
  view.setUint32(data.length - 4, bytes.length * 8);
  const h = H.slice();
  const w = new Uint32Array(64);
  for (let at = 0; at < data.length; at += 64) {
    for (let i = 0; i < 16; i++) w[i] = view.getUint32(at + 4 * i);
    for (let i = 16; i < 64; i++) {
      const s0 = rot(w[i - 15], 7) ^ rot(w[i - 15], 18) ^ (w[i - 15] >>> 3);
      const s1 = rot(w[i - 2], 17) ^ rot(w[i - 2], 19) ^ (w[i - 2] >>> 10);
      w[i] = w[i - 16] + s0 + w[i - 7] + s1;
    }
    let [a, b, c, d, e, f, g, last] = h;
    for (let i = 0; i < 64; i++) {
      const t1 = (last + (rot(e, 6) ^ rot(e, 11) ^ rot(e, 25)) + ((e & f) ^ (~e & g)) + K[i] + w[i]) >>> 0;
      const t2 = ((rot(a, 2) ^ rot(a, 13) ^ rot(a, 22)) + ((a & b) ^ (a & c) ^ (b & c))) >>> 0;
      [last, g, f, e, d, c, b, a] = [g, f, e, (d + t1) >>> 0, c, b, a, (t1 + t2) >>> 0];
    }
    [a, b, c, d, e, f, g, last].forEach((v, i) => { h[i] = (h[i] + v) >>> 0; });
  }
  return h[0];
}

/** The short fingerprint of a call or room ID for a log line; '' of no ID. */
export function callTag(id) {
  const text = String(id || '');
  return text ? sha256Head(text).toString(16).padStart(8, '0') : '';
}
