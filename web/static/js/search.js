import { rank, pageURL } from './search-core.js';

// Instant search: the index is loaded once from /api/index on first use.
// Without JavaScript (or if loading fails) the form submits to /search.
export function initSearch(ctx) {
  const input = document.getElementById('q');
  const list = document.getElementById('search-results');
  if (!input || !list) return;

  let index = null;
  let loading = null;
  let items = [];
  let active = -1;

  const load = () => {
    loading ??= fetch(`${ctx.base}api/index?lang=${encodeURIComponent(ctx.lang)}`)
      .then((r) => (r.ok ? r.json() : Promise.reject(new Error(String(r.status)))))
      .then((data) => { index = data.commands || []; })
      .catch(() => { loading = null; });
    return loading;
  };

  const close = () => {
    list.hidden = true;
    input.setAttribute('aria-expanded', 'false');
    input.removeAttribute('aria-activedescendant');
    active = -1;
  };

  const highlight = () => {
    [...list.children].forEach((li, i) => li.setAttribute('aria-selected', String(i === active)));
    const li = list.children[active];
    if (li && li.id) {
      input.setAttribute('aria-activedescendant', li.id);
      li.scrollIntoView({ block: 'nearest' });
    }
  };

  const render = () => {
    list.replaceChildren();
    if (items.length === 0) {
      const li = document.createElement('li');
      li.className = 'empty';
      li.textContent = ctx.strings.search_no_matches;
      list.append(li);
      active = -1;
    } else {
      items.forEach((c, i) => {
        const li = document.createElement('li');
        li.id = `sr-${i}`;
        li.setAttribute('role', 'option');
        li.dataset.name = c.name;
        const name = document.createElement('span');
        name.className = 'name';
        name.textContent = c.name;
        const summary = document.createElement('span');
        summary.className = 'summary';
        summary.textContent = c.summary || '';
        li.append(name, summary);
        list.append(li);
      });
      active = 0;
    }
    list.hidden = false;
    input.setAttribute('aria-expanded', 'true');
    highlight();
  };

  const update = async () => {
    const q = input.value;
    if (!q.trim()) { close(); return; }
    if (!index) await load();
    if (!index || input.value !== q) return;
    items = rank(index, q, 12);
    render();
  };

  const go = (name) => { window.location.href = pageURL(ctx.base, name, ctx.langParam); };

  input.addEventListener('focus', load);
  input.addEventListener('input', update);
  input.addEventListener('blur', () => setTimeout(close, 150));
  input.addEventListener('keydown', (e) => {
    const open = !list.hidden && items.length > 0;
    switch (e.key) {
      case 'ArrowDown':
        if (open) { e.preventDefault(); active = (active + 1) % items.length; highlight(); }
        break;
      case 'ArrowUp':
        if (open) { e.preventDefault(); active = (active - 1 + items.length) % items.length; highlight(); }
        break;
      case 'Enter':
        if (open && active >= 0) { e.preventDefault(); go(items[active].name); }
        break;
      case 'Escape':
        e.preventDefault();
        if (!list.hidden) close();
        else { input.value = ''; input.blur(); }
        break;
    }
  });
  list.addEventListener('mousedown', (e) => {
    const li = e.target.closest('li[data-name]');
    if (li) { e.preventDefault(); go(li.dataset.name); }
  });
}
