// apply the saved theme before the first paint (lib/stores/theme.js takes over after that). A file, not an inline
// script: the content policy of the window allows no inline scripts (csp.mjs).
(function () {
  var t = 'system';
  try { t = localStorage.getItem('echofog.theme') || 'system'; } catch (_) {}
  if (t !== 'light' && t !== 'dark') t = window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  document.documentElement.dataset.theme = t;
})();
