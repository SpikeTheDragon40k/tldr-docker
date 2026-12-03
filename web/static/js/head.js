// Runs in <head> before first paint (an external file: the CSP forbids
// inline scripts). Applies the saved theme, and the saved language when the
// URL does not choose one. Everything else lives in app.js.
(function () {
  var root = document.documentElement;
  var store;
  try { store = window.localStorage; } catch (e) { return; }
  if (!store) return;
  try {
    var theme = store.getItem('tldr-theme');
    if (!root.hasAttribute('data-theme-forced') && (theme === 'light' || theme === 'dark')) {
      root.setAttribute('data-theme', theme);
    }
    var lang = store.getItem('tldr-lang');
    if (lang && /^[a-z]{2,3}(_[A-Z]{2})?$/.test(lang) &&
        !root.hasAttribute('data-lang-set') && lang !== root.getAttribute('data-lang')) {
      var url = new URL(window.location.href);
      url.searchParams.set('lang', lang);
      window.location.replace(url.href);
    }
  } catch (e) { /* storage disabled: defaults apply */ }
})();
