// Limits of a channel's name and topic, as the core counts them (see convlog: bytes of UTF-8).
// The window checks them before it saves, so the core does not have to refuse what the field allowed.
export const NAME_MAX_BYTES = 64;
export const TOPIC_MAX_BYTES = 256;

const encoder = new TextEncoder();
const CONTROL = /[\u0000-\u001f\u007f]/; // a line break, a tab, any control character

export function byteLength(s) {
  return encoder.encode(s).length;
}

// One line of text, no control characters, not longer than max bytes.
const oneLine = (s, max) => typeof s === 'string' && byteLength(s) <= max && !CONTROL.test(s);

// A name is 1 to 64 bytes (the caller trims it), one line.
export function nameOk(s) {
  return s.length > 0 && oneLine(s, NAME_MAX_BYTES);
}

// A topic may be empty, up to 256 bytes, one line.
export function topicOk(s) {
  return oneLine(s, TOPIC_MAX_BYTES);
}
