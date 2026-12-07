// What of the connection report leaves the computer.
// The provider is added only when the user asks for it.
export const shared = (report, withProvider) =>
  withProvider && report.provider ? `${report.text}provider: ${report.provider}
` : report.text;

export const issueQuery = (report, withProvider) => {
  const q = new URLSearchParams({ template: 'censorship_report.yml', version: report.version || '', log: shared(report, withProvider) });
  if (report.country) q.set('country', report.country);
  if (withProvider && report.provider) q.set('provider', report.provider);
  return q;
};
