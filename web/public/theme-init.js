// Applies the cached theme before first paint to avoid a light/dark flash.
// Must stay in sync with THEME_STORAGE_KEY in src/stores/themeStore.ts.
(function () {
  var pref = 'system';
  try {
    var raw = localStorage.getItem('nx-theme');
    if (raw) {
      var parsed = JSON.parse(raw);
      var p = parsed && parsed.state && parsed.state.preference;
      if (p === 'light' || p === 'dark' || p === 'system') pref = p;
    }
  } catch (_e) {}
  var dark =
    pref === 'dark' ||
    (pref === 'system' && window.matchMedia('(prefers-color-scheme: dark)').matches);
  var root = document.documentElement;
  root.dataset.theme = dark ? 'dark' : 'light';
  root.style.colorScheme = dark ? 'dark' : 'light';
})();
