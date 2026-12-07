export const App = { AllowLinkEntry: async (link) => globalThis.__allow(link) };
export const errText = (err) => err?.message || String(err);
