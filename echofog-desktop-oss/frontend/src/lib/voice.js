// Voice messages in the window (E29-VOICE-1): what a message says about its clip, and the recorder.

export const MAX_MS = 300000; // five minutes, the core's limit
// the recorder stops a second early: it ends on a whole Opus frame, and one past the limit makes the core refuse it all
const REC_MS = MAX_MS - 1000;
export const MIN_MS = 700; // shorter than this was a click, not a hold
const STEP_MS = 20; // one loudness level per step, as the core counts them
const MIME = 'audio/webm;codecs=opus';
const CLIP_NAME = 'voice.ogg';
const CLIP_MIME = 'audio/ogg';

/** The voice message a message is: { dur (ms), wave (0..255) }, or null. */
export function parseVoice(m) {
  if (!m || m.deleted || !m.meta || !m.meta.includes('"voice"')) return null;
  let v;
  try { v = JSON.parse(m.meta).voice; } catch (_) { return null; }
  if (!v || !(v.dur > 0 && v.dur <= MAX_MS) || !Array.isArray(v.wave)) return null;
  // a group carries the clip as the message's attachment, a direct chat names the file offered beside it
  if (m.file) {
    if (m.file.name !== CLIP_NAME || m.file.mime !== CLIP_MIME) return null;
  } else if (!/^[0-9a-f]{32}$/.test(v.fid || '')) return null;
  return { dur: v.dur, wave: v.wave.slice(0, 64).map((x) => Math.max(0, Math.min(255, Number(x) || 0))) };
}

export function clockText(ms) {
  const s = Math.floor(ms / 1000);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

/** The i18n key that says why the microphone did not start. */
export function micError(err) {
  const name = err && err.name;
  if (name === 'NotAllowedError' || name === 'SecurityError') return 'chats.voice.denied';
  if (name === 'NotFoundError' || name === 'OverconstrainedError') return 'chats.voice.nomic';
  if (name === 'NotSupportedError') return 'chats.voice.unsupported';
  return 'chats.voice.failed';
}

export function toBase64(bytes) {
  let s = '';
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}

export const fromBase64 = (s) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));

/**
 * Starts recording the microphone in mono Opus. Resolves to { ms(), stop(), cancel() }; stop() resolves to
 * { audio, levels } in base64. onTick runs with every level, onLimit once, just short of five minutes.
 */
export async function startRecording({ onTick, onLimit, onAbort } = {}, env = globalThis) {
  const media = env.navigator && env.navigator.mediaDevices;
  if (!media || !env.MediaRecorder || !env.MediaRecorder.isTypeSupported(MIME)) {
    throw Object.assign(new Error('recording is not supported'), { name: 'NotSupportedError' });
  }
  // On the phone the host opens the microphone: on a press of the user, with its own indicator, and it ends the
  // recording when the app leaves the front. A refusal of the host is a refusal of the microphone.
  const host = env.__efandroid && env.__efandroid.voice;
  let offStop = null;
  let told = false;
  const hostDone = () => {
    if (offStop) offStop();
    offStop = null;
    if (host && !told) {
      told = true;
      Promise.resolve(host.done()).catch(() => {});
    }
  };
  if (host) {
    const armed = await host.arm();
    if (!armed || armed.error || !armed.ok) {
      throw Object.assign(new Error('the host did not open the microphone: ' + ((armed && armed.error) || 'no answer')),
        { name: armed && armed.error === 'busy' ? 'AbortError' : 'NotAllowedError' });
    }
  }
  let stream;
  try {
    stream = await media.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } });
  } catch (err) {
    hostDone();
    throw err;
  }
  let ctx;
  let recorder;
  let analyser;
  const chunks = [];
  const release = () => {
    stream.getTracks().forEach((t) => t.stop());
    if (ctx) Promise.resolve(ctx.close()).catch(() => {});
    hostDone(); // the microphone is let go first, then the host is told
  };
  try {
    ctx = new env.AudioContext();
    Promise.resolve(ctx.resume()).catch(() => {});
    const source = ctx.createMediaStreamSource(stream);
    analyser = ctx.createAnalyser();
    analyser.fftSize = 1024;
    // the core takes one channel only, whatever the microphone gives
    const mono = ctx.createMediaStreamDestination();
    mono.channelCount = 1;
    mono.channelCountMode = 'explicit';
    source.connect(analyser);
    source.connect(mono);
    recorder = new env.MediaRecorder(mono.stream, { mimeType: MIME, audioBitsPerSecond: 32000 });
    recorder.ondataavailable = (e) => { if (e.data && e.data.size !== 0) chunks.push(e.data); };
    recorder.start();
  } catch (err) {
    release();
    throw err;
  }

  const levels = [];
  const wave = new Uint8Array(1024);
  const began = performance.now();
  const ms = () => Math.min(REC_MS, performance.now() - began);
  const sample = setInterval(() => {
    analyser.getByteTimeDomainData(wave);
    let peak = 0;
    for (const v of wave) peak = Math.max(peak, Math.abs(v - 128));
    if (levels.length < REC_MS / STEP_MS) levels.push(Math.min(255, peak * 2));
    if (onTick) onTick(ms());
  }, STEP_MS);
  const limit = setTimeout(() => { if (onLimit) onLimit(); }, REC_MS);
  let done = false;
  const finish = () => {
    done = true;
    clearInterval(sample);
    clearTimeout(limit);
  };
  const result = {
    ms,
    cancel() {
      if (done) return;
      finish();
      recorder.onstop = null;
      recorder.ondataavailable = null;
      if (recorder.state !== 'inactive') recorder.stop();
      release();
    },
    stop() {
      if (done) return Promise.reject(new Error('the recording is over'));
      finish();
      return new Promise((resolve, reject) => {
        recorder.onstop = () => {
          release();
          new Blob(chunks).arrayBuffer()
            .then((b) => resolve({ audio: toBase64(new Uint8Array(b)), levels: toBase64(Uint8Array.from(levels)) }))
            .catch(reject);
        };
        recorder.stop();
      });
    },
  };
  // the host ends the recording when the app leaves the front: nothing is sent
  if (host && host.onStop) {
    offStop = host.onStop(() => {
      if (done) return;
      result.cancel();
      if (onAbort) onAbort();
    });
  }
  return result;
}
