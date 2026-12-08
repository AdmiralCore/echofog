// The banner of a device that only reads (MULTIDEVICE-1): shown once the core says so, never on a guess.
export const showDeviceBanner = (state) => !!state && state.readOnly === true;
// A profile restored from the phrase may take over when the old device is gone; a linked device never does.
export const offersTakeOver = (state) => showDeviceBanner(state) && state.canTakeOver === true;
