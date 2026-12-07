// What of the connection report leaves the computer.
export const shared = (report, withProvider) => report.text;

export const issueQuery = (report, withProvider) => {
  const q = new URLSearchParams({ template: 'censorship_report.yml', version: report.version || '', log: shared(report, withProvider) });
  if (report.country) q.set('country', report.country);
  if (report.provider) q.set('provider', report.provider);
  return q;
};
