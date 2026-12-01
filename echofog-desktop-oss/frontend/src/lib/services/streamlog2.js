// stream-log/2 (STREAM-METRICS-1b): stub for the red tests. The real functions come with the next commit.

export const FORMAT = 'echofog-stream-log/1';
export const FORMAT1 = 'echofog-stream-log/1';
export const OLD_COLUMNS = [];
export const COLS = [];
export const COLUMNS = [];
export const VERDICTS = [];
export function rowOf() { return []; }
export function toObjects() { return []; }
export function parseLog() { return { format: '', head: {}, columns: [], rows: [], events: [], log: [] }; }
export function verdict() { return 'none'; }
export function summarize() { return { seconds: 0, metrics: {}, totals: {}, verdict: 'none' }; }
export function renderLog() { return ''; }
export function anonymizer() { return (s) => String(s); }
export function logLine() { return ''; }
export function mergeLogs() { return { format: '', columns: [], rows: [] }; }
