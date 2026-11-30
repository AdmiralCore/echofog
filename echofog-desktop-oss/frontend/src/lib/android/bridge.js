// The bridge of the Android app (stub: the tests come first).
export const PORT_MESSAGE = 'efbridge-port';
export const NOT_ON_ANDROID_CODE = 'not-on-android';

export function createPortBridge() {
  return { call: () => Promise.reject(new Error('not written')), onEvent() {}, openURL() {} };
}

export function installShim() {
  return false;
}

export function showNotice() {}
