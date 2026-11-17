export async function resolve(specifier, context, next) {
  if (specifier === 'svelte/store') return { url: new URL('./svelte-store-stub.mjs', import.meta.url).href, shortCircuit: true };
  // the player of the sounds of reactions reads the open chat from two stores whose real modules pull in the whole app
  if (context.parentURL?.endsWith('/stores/soundreact.js')) {
    if (specifier === './chats.js') return { url: new URL('./soundreact-chats-stub.mjs', import.meta.url).href, shortCircuit: true };
    if (specifier === '../api.js') return { url: new URL('./soundreact-api-stub.mjs', import.meta.url).href, shortCircuit: true };
    if (specifier === './session.js') return { url: new URL('./soundreact-session-stub.mjs', import.meta.url).href, shortCircuit: true };
  }
  return next(specifier, context);
}
