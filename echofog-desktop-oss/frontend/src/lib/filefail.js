// The reasons the core names (internal/v2/app, FileErr*). Whatever else it says is English meant for a log.
const REASONS = new Map([
  ['interrupted by a restart', 'files.fail.restart'],
  ['source-missing', 'files.fail.sourceMissing'],
  ['source-changed', 'files.fail.sourceChanged'],
  ['share-failed', 'files.fail.share'],
  ['expired: nobody took the file', 'files.fail.expired'],
]);

/** The i18n key that says why a transfer failed. */
export function failKey(xfer) {
  const key = REASONS.get(xfer.error) || 'files.fail.other';
  return key === 'files.fail.restart' && xfer.dir === 'in' ? 'files.fail.restartIn' : key;
}

/** What a download that waits is waiting for. */
export function stallKey(xfer) {
  return xfer.error === 'disk-full' ? 'files.stalledDisk' : 'files.stalled';
}

/** Whether this device stopped serving a file it posted in a space. */
export function withdrawn(xfer, mine) {
  return !!mine && !!xfer?.group && (!!xfer.cleared || xfer.error === 'expired: nobody took the file');
}
