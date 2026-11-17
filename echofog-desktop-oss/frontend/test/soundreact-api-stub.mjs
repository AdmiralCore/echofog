// stands in for api.js (whose i18n import needs the bundler) for the player of the sounds of reactions
export const App = new Proxy({}, {
  get: (_, name) => (...args) => Promise.resolve(globalThis.window.go.main.App[name](...args)),
});
