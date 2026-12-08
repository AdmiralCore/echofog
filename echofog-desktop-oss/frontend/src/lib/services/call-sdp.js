// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { log, errAttrs } from '../uilog.js';
import { opusVoice, voiceSaveTraffic } from '../voicecbr.js';

// The Go bridge offer has a fixed layout, so tracks are attached with replaceTrack and the
// loopback never renegotiates:
//   m-lines 0..3   UI capture: mic, camera, screen, screen sound (Go receives)
//   then 16 audio  one playback track per remote speaker        (slots a0..a15)
//   then 4 video   one playback track per watched stream        (slots v0..v3)
//   then 4 audio   the sound of each watched stream             (slots s0..s3)
//   then 1 video   our own screen as viewers get it, when the app captures it itself (slot p0)
export const LOCAL = { mic: 0, camera: 1, screen: 2, screenAudio: 3 };
export const LOCAL_LINES = 4;
export const AUDIO_SLOTS = 16;
export const VIDEO_SLOTS = 4;
export const STREAM_AUDIO_SLOTS = 4;
export const PREVIEW_SLOTS = 1;
// The whisper (docs/protocol/v2/vwhisper.md §7.3) takes the last two lines of the bridge's offer, so no other
// line moves: the line the whisper branch of the microphone goes out on, and the track an incoming whisper plays on.
export const WHISPER_TX = LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS + STREAM_AUDIO_SLOTS + PREVIEW_SLOTS;
export const VOICE_LINES = [LOCAL.mic, WHISPER_TX]; // what goes out as voice: both at a constant bitrate (voicecbr.js)
// Screen sound is music and films, not speech: stereo and a bitrate Opus sounds clean at.
export const SCREEN_AUDIO_KBPS = 160;

export function rateKbps(r, before) {
  const bytes = r.bytesSent ?? r.bytesReceived ?? 0;
  const prevBytes = before ? (before.bytesSent ?? before.bytesReceived ?? 0) : 0;
  const dt = before ? (r.timestamp - before.timestamp) / 1000 : 0;
  return dt > 0 ? Math.round(((bytes - prevBytes) * 8) / dt / 1000) : 0;
}

// What gives way when the encoder is short of time or bitrate. A screen in 'detail' mode gives up
// frame rate and keeps its resolution (blurred text is worse than a lower frame rate); in 'motion'
// mode, and a camera at 60 fps, it keeps moving and loses detail instead.
export async function applySenderQuality(sender, quality, screenMode = '') {
  if (!sender) return;
  try {
    const params = sender.getParameters();
    if (!params.encodings || !params.encodings.length) params.encodings = [{}];
    params.encodings[0].maxBitrate = quality.bitrateKbps * 1000;
    params.encodings[0].maxFramerate = quality.fps;
    params.encodings[0].scaleResolutionDownBy = 1;
    params.degradationPreference = screenMode === 'detail' ? 'maintain-resolution'
      : screenMode === 'motion' || quality.fps >= 60 ? 'maintain-framerate' : 'balanced';
    await sender.setParameters(params);
  } catch (e) {
    log.warn('call', 'could not set the video bitrate and frame rate', errAttrs(e, { quality: quality.id }));
  }
}

export async function applyAudioBitrate(sender, kbps) {
  if (!sender) return;
  try {
    const params = sender.getParameters();
    if (!params.encodings || !params.encodings.length) params.encodings = [{}];
    params.encodings[0].maxBitrate = kbps * 1000;
    params.encodings[0].priority = 'high';
    await sender.setParameters(params);
  } catch (e) {
    log.warn('call', 'could not set the audio bitrate', errAttrs(e, { kbps }));
  }
}

// The answer says the same of the microphone as the offer: the core reads there whether the voice is constant.
export function bridgeAnswer(sdp, streamLines) {
  return opusVoice(opusStereo(sdp, streamLines), VOICE_LINES, get(voiceSaveTraffic));
}

// The bridge's offer as the window takes it: the screen's sound in stereo, the voice at a constant bitrate.
export function bridgeOffer(sdp) {
  return opusVoice(opusStereo(sdp, [LOCAL.screenAudio]), VOICE_LINES, get(voiceSaveTraffic));
}

// opusStereo marks Opus as stereo with a music bitrate on the given m-lines (0-based): in an
// offer that makes the browser send stereo, in our answer it makes the browser decode stereo.
export function opusStereo(sdp, lines) {
  const parts = sdp.split(/\r\n(?=m=)/);
  const want = new Set(lines.map((i) => i + 1)); // parts[0] is the session part
  for (let i = 1; i < parts.length; i++) {
    if (!want.has(i)) continue;
    const pt = /a=rtpmap:(\d+) opus\/48000/i.exec(parts[i])?.[1];
    if (!pt) continue;
    parts[i] = parts[i].replace(new RegExp('a=fmtp:' + pt + ' ([^\\r\\n]*)'), (line, params) => {
      let out = params;
      for (const [k, v] of [['stereo', '1'], ['sprop-stereo', '1'], ['maxaveragebitrate', String(SCREEN_AUDIO_KBPS * 1000)]]) {
        if (!new RegExp('(^|;)\\s*' + k + '=').test(out)) out += ';' + k + '=' + v;
      }
      return 'a=fmtp:' + pt + ' ' + out;
    });
  }
  return parts.join('\r\n');
}

// The Go bridge receives one SDP and has no trickle channel, so send the answer with candidates.
export function waitIceGathering(pc, timeoutMs) {
  if (pc.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise((resolve) => {
    const done = () => { pc.removeEventListener('icegatheringstatechange', check); resolve(); };
    const check = () => pc.iceGatheringState === 'complete' && done();
    pc.addEventListener('icegatheringstatechange', check);
    setTimeout(done, timeoutMs);
  });
}
