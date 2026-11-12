/**
 * Tones of a text message (docs/protocol/v2/tones.md). A tone is a member of the metadata JSON
 * object, `{"tone":"whisper"}`, next to a drawing; the text always stays the truth, so a client
 * that does not know the tone shows the text.
 *
 * Stub of the red commit: the behaviour is added in the next commit.
 */
export const TONES = [];

/** The tone of a metadata string, or '' when absent or unknown. */
export function parseTone() {
  return '';
}

/** Metadata that carries one tone, or '' for an unknown name. */
export function toneMetadata() {
  return '';
}

/** The metadata `meta` with its tone replaced (name '' removes it); other members are kept. */
export function withTone() {
  return '';
}

/** Splits the quick inputs `!!` (shout) and `..` (whisper) from the text, keeping all the text. */
export function quickInput(text) {
  return { text, tone: '' };
}

/** What search looks at: the text and a file's name, never the metadata or the tone. */
export function searchText() {
  return '';
}

/** The CSS classes of a tone: the static look always, the animation only when motion is allowed. */
export function toneClass() {
  return '';
}
