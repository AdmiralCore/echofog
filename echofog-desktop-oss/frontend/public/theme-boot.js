// apply the saved theme before the first paint (lib/stores/theme.js and stores/skin.js take over after that). A file, not an inline
// script: the content policy of the window allows no inline scripts (csp.mjs).
(function () {
  // colour themes: id -> scheme ('d' dark, 'l' light); the same list as lib/skins.js (a test keeps them equal)
  var SKINS = { lamp: 'd', graphite: 'd', midnight: 'd', light: 'l', fog: 'd', inferno: 'd', heaven: 'l', medieval: 'd', cosmos: 'd', neon: 'd', sakura: 'l', term: 'd', gold: 'd', meadow: 'l', forest: 'd', peaks: 'd', rainy: 'd', winter: 'd', storm: 'd', aurora: 'd', sunset: 'd', ocean: 'd', blocks: 'd', castle: 'd', nord: 'd', arena: 'd', waste: 'd', arcade: 'd' };
  var t = 'system';
  var s = '';
  try { t = localStorage.getItem('echofog.theme') || 'system'; } catch (_) {}
  try { s = localStorage.getItem('echofog.skin') || ''; } catch (_) {}
  var root = document.documentElement;
  if (s && Object.prototype.hasOwnProperty.call(SKINS, s)) {
    t = SKINS[s] === 'l' ? 'light' : 'dark';
    if (s !== 'lamp') root.dataset.skin = s;
  } else if (t !== 'light' && t !== 'dark') {
    t = window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  root.dataset.theme = t;
  // own accent: the colour and the ink by brightness; the readable accent text is set by stores/accent.js once the app starts
  var a = '';
  try { a = localStorage.getItem('echofog.accent') || ''; } catch (_) {}
  if (/^#([0-9a-f]{3}|[0-9a-f]{6})$/i.test(a)) {
    if (a.length === 4) a = '#' + a[1] + a[1] + a[2] + a[2] + a[3] + a[3];
    a = a.toLowerCase();
    var r = parseInt(a.slice(1, 3), 16), g = parseInt(a.slice(3, 5), 16), bl = parseInt(a.slice(5, 7), 16);
    root.style.setProperty('--accent', a);
    root.style.setProperty('--accent-ink', (r * 299 + g * 587 + bl * 114) / 1000 > 150 ? '#111' : '#fff');
    root.dataset.accent = 'custom';
  }
})();
