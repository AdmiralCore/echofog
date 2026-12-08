// The pure part of the copy of the account in Settings (ACCOUNT-EXPORT-1): no calls, so it can be tested.

/** The shortest password of a copy: the file holds the contacts and the ways into the spaces. */
export const MIN_COPY_PASSWORD = 10; // the core holds the same line (app.MinAccountPassword)

/** Whether a password may seal a copy. */
export function copyPasswordOk(password) {
  return typeof password === 'string' && password.trim() !== '' && Array.from(password).length >= MIN_COPY_PASSWORD;
}

/** What a refusal of the node means: 'other' (the copy of another account), 'wrong' (not a copy or a wrong password), 'failed'. */
export function copyProblem(err) {
  const text = String((err && err.message) || err || '');
  if (/другого аккаунта|another account/i.test(text)) return 'other';
  if (/не копия аккаунта|not an account copy/i.test(text)) return 'wrong';
  return 'failed';
}

/** What an import brought back, as the card tells it. */
export function copySummary(info) {
  return {
    contacts: Number(info?.contacts) || 0,
    rules: Number(info?.rules) || 0,
    profile: !!info?.profile,
    spaces: Number(info?.spaces) || 0,
  };
}
