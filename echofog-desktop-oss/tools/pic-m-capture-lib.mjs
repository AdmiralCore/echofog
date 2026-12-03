// Arguments of pic-m-capture.mjs (PIC-M-2).

export const KINDS = ['game3d', 'chat', 'video'];

const KNOWN = ['url', 'kind', 'size', 'fps', 'seconds', 'out'];

export function parseCaptureArgs(argv) {
  const raw = {};
  for (let i = 0; i < argv.length; i += 2) {
    const k = argv[i].replace(/^--/, '');
    if (!KNOWN.includes(k)) throw new Error('unknown argument ' + argv[i]);
    raw[k] = argv[i + 1];
  }
  for (const k of ['url', 'kind', 'size', 'fps', 'out']) if (!raw[k]) throw new Error('missing --' + k);
  const url = new URL(raw.url);
  const local = url.protocol === 'http:' && ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname);
  if (!local && !(url.protocol === 'file:' && url.hostname === '')) {
    throw new Error('--url must be a page on this computer (localhost or file): ' + raw.url);
  }
  if (!KINDS.includes(raw.kind)) throw new Error('unknown --kind ' + raw.kind + ': ' + KINDS.join(', '));
  const m = /^(\d+)x(\d+)$/.exec(raw.size);
  if (!m) throw new Error('--size must be WxH: ' + raw.size);
  const fps = Number(raw.fps);
  const seconds = raw.seconds ? Number(raw.seconds) : 10;
  if (!Number.isInteger(fps) || fps < 1 || fps > 240) throw new Error('--fps must be 1..240');
  if (!(seconds > 0 && seconds <= 60)) throw new Error('--seconds must be within 60');
  return { url: raw.url.replace(/\/$/, ''), kind: raw.kind, width: +m[1], height: +m[2], fps, seconds, out: raw.out };
}

export function frameCount(a) {
  return Math.round(a.fps * a.seconds);
}
