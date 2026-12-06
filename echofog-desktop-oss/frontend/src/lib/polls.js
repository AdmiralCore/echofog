// Polls (docs/protocol/v2/polls.md): the limits, the draft a person fills in, and the bars of a poll as the core tallied it.

export const MAX_QUESTION = 300;
export const MAX_OPTION = 100;
export const MIN_OPTIONS = 2;
export const MAX_OPTIONS = 10;

const runes = (s) => [...s].length;

/** The poll to send from a draft ({ question, options[], multi }), or null while it breaks a limit. */
export function pollOf(draft) {
  const question = String(draft?.question || '').trim();
  const options = (draft?.options || []).map((o) => String(o || '').trim()).filter(Boolean);
  if (!question || runes(question) > MAX_QUESTION) return null;
  if (options.length < MIN_OPTIONS || options.length > MAX_OPTIONS) return null;
  if (options.some((o) => runes(o) > MAX_OPTION) || new Set(options).size !== options.length) return null;
  return { question, options, multi: !!draft.multi };
}

/** The bars: each option with its share of the people who voted (0..100, whole numbers). */
export function pollBars(poll) {
  const voters = poll?.voters || 0;
  const mine = new Set(poll?.mine || []);
  return (poll?.options || []).map((o, i) => ({
    index: i,
    text: o.text,
    count: o.count || 0,
    pct: voters ? Math.round(((o.count || 0) * 100) / voters) : 0,
    mine: mine.has(i),
    by: o.by || [],
  }));
}

/** My vote after a press on option i: the list to send (several only in a multiple poll; a press on a chosen single one withdraws it). */
export function nextChoices(poll, i) {
  const mine = poll?.mine || [];
  if (poll?.multi) return (mine.includes(i) ? mine.filter((x) => x !== i) : [...mine, i]).sort((a, b) => a - b);
  return mine.length === 1 && mine[0] === i ? [] : [i];
}

/** Whether a press may vote: the poll is open and the message is there. */
export const canVote = (m) => !!m?.poll && !m.poll.closed && !m.deleted;
