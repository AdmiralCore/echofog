// What the Android app cannot do yet is not offered there: a button that could only answer "not available on
// Android yet" is not shown (E19-5). Take a name out of the list when the phone learns it.
export const NOT_ON_PHONE = [
  'calls', // calls and voice rooms
  'files', // sending a file
  'saved', // saved messages, a message saved as a file
  'notify', // the notification settings of a chat
  'sounds', // the sound pack of a space
  'wall', // the pixel wall
  'phoneGame', // starting a telephone game
  'deleteSpace', // deleting a space for everybody (leaving one works)
  'inviteFile', // an invitation as a file
  'saveCard', // an achievement or recap card as a picture
  'lan', // contacts nearby on the local network
  'protocol', // choosing the protocol version: the phone speaks 2 only
  'anon', // the anonymous mode
  'proxy', // a proxy or Tor
];

/** True where the app can do `what`. Android is told apart by what boot.js puts there. */
export const offers = (what) => typeof window === 'undefined' || !window.__efandroid || !NOT_ON_PHONE.includes(what);

/** Backend names the window calls and the phone does not answer. */
export const NAMES_NOT_ON_PHONE = {};
