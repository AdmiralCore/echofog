// The banner of a device that only reads (MULTIDEVICE-1): shown once the core says so, never on a guess.
export const showDeviceBanner = (state) => !!state && state.readOnly === true;
