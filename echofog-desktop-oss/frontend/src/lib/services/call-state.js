// A part of the call service (call.service.js).
import { writable } from 'svelte/store';
import { log, errAttrs } from '../uilog.js';

export const PREF = 'echofog.devices';
export function loadPrefs() {
  try { return JSON.parse(localStorage.getItem(PREF) || '{}'); } catch (_) { return {}; }
}
export const speakLevels = writable({});

export const app = () => window.go?.main?.App || {};

export function freshState(prev = {}) {
  return {
    inCall: false,
    connecting: false,
    error: null,
    callId: null,
    self: prev.self || '',
    coordinator: '',
    members: [],
    isMicMuted: false,
    isDeafened: false,
    isScreenSharing: false,
    isCameraOn: false,
    hasMic: true,
    speaking: {},          // peer -> true while their level is above the threshold
    activeStreams: [],     // [{ streamId, broadcaster, mediaType, bitrate, width, height, fps, qualityId }]
    watching: [],          // stream IDs we receive
    focusedStreamId: null, // stream shown large on the stage
    qualities: prev.qualities || [],
    selectedQualityId: prev.selectedQualityId || '1080p60',
    streamQualityId: null,
    streamError: null,
    bridgeRecovering: false, // the window's link to the core is being restored: the tiles say so instead of a frozen picture
    bridgeFailed: false,     // restored three times in a row without success: the person decides (retry)
    slots: {},             // slot -> { kind, peer, streamId }
    peerVolume: prev.peerVolume || {}, // peer -> 0..2 (1 = 100%)
    streamVolume: prev.streamVolume || {}, // stream -> 0..2: the sound of a watched stream
    screenAudio: false,    // our shared screen carries its sound
    localMuted: prev.localMuted || {}, // peer -> true: muted for us only
    reported: {},
    screenStreamId: null,
    cameraStreamId: null,
    cameraFacing: prev.cameraFacing || 'user', // the side a phone's camera faces
    cameraHd: !!prev.cameraHd, // a phone sends 360p, 720p by the user's choice
    cameraProblem: '', // why the camera is not on: denied | busy | none | failed
    devices: prev.devices || { mics: [], cams: [], outs: [] },
    micDeviceId: prev.micDeviceId ?? loadPrefs().mic ?? '',
    camDeviceId: prev.camDeviceId ?? loadPrefs().cam ?? '',
    outDeviceId: prev.outDeviceId ?? loadPrefs().out ?? '',
    // what a shared screen keeps when the encoder is short of time or bitrate: 'motion' its frame
    // rate (games, films), 'detail' its sharpness (text, slides)
    screenMode: prev.screenMode || loadPrefs().screenMode || 'motion',
    // how a screen is captured: 'native' by the app itself on the GPU (Windows; up to the screen's
    // refresh rate), 'webview' by the webview and its picker (slower). Remembered under a new key:
    // the first builds chose the webview for its sound, which the app's own capture now has too.
    screenCapture: prev.screenCapture || loadPrefs().screenCaptureMode || 'native',
    nativeScreen: prev.nativeScreen || { available: false, reason: '' },
    screenNative: false,   // our shared screen goes through the app's own capture
    screenSound: prev.screenSound ?? loadPrefs().screenSound ?? true, // the app's own capture shares the computer's sound
    screenSource: null,    // { kind, title, app } of it
    sourcePicker: null,    // { sources } while the user picks what to share
    // where a broadcaster's camera sits over their screen, for us: shape, place as fractions of the
    // free room, width as a fraction of the tile, or hidden
    pip: prev.pip || { shape: 'rounded', x: 1, y: 1, w: 0.2, hidden: false, ...loadPrefs().pip },
    notice: null,
    whisperTo: '', // the call peer this node whispers to now ('' none)
  };
}

export const callState = writable(freshState());
/** slot -> MediaStream for remote video, plus 'local:screen' / 'local:camera' previews. */
export const videoStreams = writable({});

export async function safeCall(method, ...args) {
  try {
    return await app()[method]?.(...args);
  } catch (e) {
    log.warn('call', 'call to the core failed', errAttrs(e, { method }));
    return undefined;
  }
}

export const short = (id) => (id ? String(id).slice(0, 12) : '');

export function savePrefs(p) {
  try { localStorage.setItem(PREF, JSON.stringify({ ...loadPrefs(), ...p })); } catch (_) { /* private mode */ }
}
