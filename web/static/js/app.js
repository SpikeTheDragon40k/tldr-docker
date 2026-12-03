import { storage } from './storage.js';
import { initSearch } from './search.js';
import { initPage, showRecent } from './page.js';

const root = document.documentElement;

function readStrings() {
  try {
    return JSON.parse(document.getElementById('tldr-strings')?.textContent || '{}');
  } catch {
    return {};
  }
}

const ctx = {
  base: root.dataset.base || '/',
  lang: root.dataset.lang || 'en',
  langParam: root.hasAttribute('data-lang-set') ? root.dataset.lang : '',
  strings: readStrings(),
};

// Theme switch: light / auto / dark, saved in localStorage.
function initTheme() {
  const links = [...document.querySelectorAll('[data-theme-set]')];
  for (const a of links) {
    a.addEventListener('click', (e) => {
      e.preventDefault();
      const value = a.dataset.themeSet;
      root.removeAttribute('data-theme-forced');
      if (value === 'auto') {
        root.removeAttribute('data-theme');
        storage.remove('tldr-theme');
      } else {
        root.setAttribute('data-theme', value);
        storage.set('tldr-theme', value);
      }
      for (const l of links) l.setAttribute('aria-pressed', String(l === a));
      const url = new URL(window.location.href);
      if (url.searchParams.has('theme')) {
        url.searchParams.delete('theme');
        history.replaceState(null, '', url);
      }
    });
  }
  const current = root.getAttribute('data-theme') || 'auto';
  for (const l of links) l.setAttribute('aria-pressed', String(l.dataset.themeSet === current));
}

// Platform and language selects submit on change; the language is saved.
function initSelects() {
  for (const select of document.querySelectorAll('select[data-autosubmit]')) {
    select.addEventListener('change', () => {
      if (select.dataset.remember === 'lang') storage.set('tldr-lang', select.value);
      select.form.requestSubmit();
    });
  }
}

// On a page, cycle through the platforms that page exists on; elsewhere,
// through every platform.
function cyclePlatform() {
  const article = document.querySelector('article.page');
  const own = article?.dataset.platforms?.split(' ').filter(Boolean) || [];
  if (article && own.length > 1) {
    const next = own[(own.indexOf(article.dataset.platform) + 1) % own.length];
    const url = new URL(window.location.href);
    url.pathname = `${ctx.base}${encodeURIComponent(next)}/${encodeURIComponent(article.dataset.name)}`;
    url.searchParams.delete('platform');
    window.location.href = url.href;
    return;
  }
  if (article) return;
  const select = document.getElementById('pref-platform');
  if (!select) return;
  select.selectedIndex = (select.selectedIndex + 1) % select.options.length;
  select.form.requestSubmit();
}

function initShortcuts() {
  document.addEventListener('keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return;
    const t = e.target;
    if (t instanceof HTMLElement && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return;
    switch (e.key) {
      case '/':
        e.preventDefault();
        document.getElementById('q')?.focus();
        break;
      case 'p':
        cyclePlatform();
        break;
      case 'c':
        document.querySelector('.command .copy')?.click();
        break;
    }
  });
}

initTheme();
initSelects();
initShortcuts();
initSearch(ctx);
initPage(ctx);
showRecent(ctx);
