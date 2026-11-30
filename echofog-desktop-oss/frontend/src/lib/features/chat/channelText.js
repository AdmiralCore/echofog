// Limits of a channel's name and topic, as the core counts them (see convlog: bytes of UTF-8).
// Stub: the signatures only, the rules come with the implementation commit.
export const NAME_MAX_BYTES = 64;
export const TOPIC_MAX_BYTES = 256;

export function byteLength(s) {
  return 0;
}

export function nameOk(s) {
  return true;
}

export function topicOk(s) {
  return true;
}
