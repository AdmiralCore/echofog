export async function resolve(specifier, context, next) {
  if (specifier === 'svelte/store') return { url: new URL('./svelte-store-stub.mjs', import.meta.url).href, shortCircuit: true };
  // the consent question for the entry node of a link: no core and no bundler behind it
  if (/\/stores\/(entryconsent|dialog)\.js$/.test(context.parentURL || '')) {
    if (specifier === '../i18n/index.js') return { url: new URL('./entry-consent-i18n-stub.mjs', import.meta.url).href, shortCircuit: true };
    if (specifier === '../api.js') return { url: new URL('./entry-consent-api-stub.mjs', import.meta.url).href, shortCircuit: true };
  }
  // the player of the sounds of reactions reads the open chat from two stores whose real modules pull in the whole app
  if (context.parentURL?.endsWith('/stores/soundreact.js')) {
    if (specifier === './chats.js') return { url: new URL('./soundreact-chats-stub.mjs', import.meta.url).href, shortCircuit: true };
    if (specifier === '../api.js') return { url: new URL('./soundreact-api-stub.mjs', import.meta.url).href, shortCircuit: true };
    if (specifier === './session.js') return { url: new URL('./soundreact-session-stub.mjs', import.meta.url).href, shortCircuit: true };
  }
  // the layers of the themes (LOOK-8) live by onMount and onDestroy: the DOM build of the lifecycle, not the server one
  if (specifier === 'svelte' && (context.parentURL?.endsWith('/ThemeLayers.svelte') || context.parentURL?.endsWith('/ToneText.svelte') || context.parentURL?.endsWith('/ContactProfile.svelte') || context.parentURL?.endsWith('/PrivacyCard.svelte') || context.parentURL?.endsWith('/AccessCard.svelte') || context.parentURL?.endsWith('/Settings.svelte'))) return next('svelte/internal', context);
  return next(specifier, context);
}

// Components under test (MSG-AVA-1 wiring tests): a .svelte file is compiled here, and the modules a component or
// the store under test must not pull in (the whole app) are replaced by what the test puts in globalThis.__stub.
const REAL = [/^svelte(\/internal|\/store)?$/, /(^|\/)stores\/avatarlive\.js$/, /(^|\/)avatarlive\.js$/, /(^|\/)stores\/feed\.js$/, /(^|\/)motion\.js$/, /^(\.\.\/)+booth\.js$/, /(^|\/)whisper\.js$/, /(^|\/)overlay\.js$/, /(^|\/)LiveAvatar\.svelte$/, /(^|\/)AccentPicker\.svelte$/, /(^|\/)stage\.js$/, /(^|\/)features\.js$/, /(^|\/)voice\.js$/, /(^|\/)drafts\.js$/, /^\.\.\/thumb\.js$/, /(^|\/)platform\.js$/, /(^|\/)phonecall\.js$/, /(^|\/)delivery\.js$/, /(^|\/)missed\.js$/, /(^|\/)calltag\.js$/];

// The files a store or a service under test is split into are part of it: they come stubbed in the same way.
const PART = /(from\s+["'])(\.\/(?:call|chats)-\w+\.js)(["'])/g;
const isPart = (spec) => /^\.\/(call|chats)-\w+\.js/.test(spec);

function stubImports(code) {
  let k = 0;
  return code
    .replace(PART, '$1$2?stubbed$3')
    .replace(/^import\s+["'][^"']*\.css["'];?$/gm, '')
    .replace(/^import\s+([^;]*?)\s+from\s+["']([^"']+)["'];?$/gm, (all, what, spec) => {
      if (isPart(spec) || REAL.some((r) => r.test(spec))) return all;
      const def = what.match(/^([A-Za-z_$][\w$]*)\s*(?:,|$)/);
      const named = what.match(/\{([^}]*)\}/);
      const id = `__m${++k}`;
      let out = `const ${id} = globalThis.__stub(${JSON.stringify(spec)});`;
      if (def) out += `const ${def[1]} = ${id}.default;`;
      if (named) out += `const {${named[1].replace(/\s+as\s+/g, ': ')}} = ${id};`;
      return out;
    });
}

export async function load(url, context, next) {
  if (url.endsWith('.svelte')) {
    const { readFile } = await import('node:fs/promises');
    const { compile } = await import('svelte/compiler');
    const src = await readFile(new URL(url), 'utf8');
    const out = compile(src, { generate: 'dom', css: false, dev: false, format: 'esm', filename: url });
    return { format: 'module', source: stubImports(out.js.code), shortCircuit: true };
  }
  if (url.includes('?stubbed')) {
    const { readFile } = await import('node:fs/promises');
    const src = await readFile(new URL(url.split('?')[0]), 'utf8');
    return { format: 'module', source: stubImports(src), shortCircuit: true };
  }
  return next(url, context);
}
