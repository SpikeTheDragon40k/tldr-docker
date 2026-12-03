import { storage } from './storage.js';
import { pageURL } from './search-core.js';

const RECENT_KEY = 'tldr-recent';
const RECENT_MAX = 10;

// Clipboard API needs a secure context; fall back for plain-HTTP intranets.
async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.setAttribute('readonly', '');
  ta.className = 'sr-only';
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand('copy');
  ta.remove();
  if (!ok) throw new Error('copy failed');
}

function addCopyButtons(article, strings) {
  for (const box of article.querySelectorAll('.command')) {
    const code = box.querySelector('code');
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'copy';
    btn.textContent = strings.copy;
    btn.setAttribute('aria-label', strings.copy_command);
    btn.addEventListener('click', async () => {
      try {
        await copyText(code.textContent);
        btn.textContent = strings.copied;
        btn.classList.add('done');
      } catch {
        btn.textContent = strings.copy_failed;
      }
      setTimeout(() => { btn.textContent = strings.copy; btn.classList.remove('done'); }, 1500);
    });
    box.append(btn);
  }
}

// Placeholder fill-in: one input per distinct placeholder updates every
// occurrence on the page; copying uses the filled values.
function initFill(article) {
  const panel = article.querySelector('.fill');
  if (!panel) return;
  panel.hidden = false;
  const spans = [...article.querySelectorAll('.ph')];
  const inputs = [...panel.querySelectorAll('input[data-ph]')];
  const apply = (input) => {
    const key = input.dataset.ph;
    const value = input.value;
    for (const s of spans) {
      if (s.dataset.ph === key) {
        s.textContent = value || key;
        s.classList.toggle('filled', value !== '');
      }
    }
  };
  for (const input of inputs) input.addEventListener('input', () => apply(input));
  panel.querySelector('.fill-reset')?.addEventListener('click', () => {
    for (const input of inputs) { input.value = ''; apply(input); }
  });
}

function rememberPage(article) {
  const entry = {
    name: article.dataset.name,
    platform: article.dataset.platform,
    lang: article.dataset.lang,
    title: article.dataset.title,
  };
  const list = storage.getJSON(RECENT_KEY, []).filter((e) => e && e.name !== entry.name);
  list.unshift(entry);
  storage.set(RECENT_KEY, JSON.stringify(list.slice(0, RECENT_MAX)));
}

export function initPage(ctx) {
  const article = document.querySelector('article.page');
  if (!article) return;
  addCopyButtons(article, ctx.strings);
  initFill(article);
  rememberPage(article);
}

export function showRecent(ctx) {
  const section = document.getElementById('recent');
  if (!section) return;
  const list = storage.getJSON(RECENT_KEY, []).filter((e) => e && typeof e.name === 'string');
  if (list.length === 0) return;
  const ul = section.querySelector('ul');
  for (const e of list) {
    const li = document.createElement('li');
    const a = document.createElement('a');
    a.href = pageURL(ctx.base, e.name, ctx.langParam);
    a.textContent = e.title || e.name;
    const meta = document.createElement('span');
    meta.className = 'muted';
    meta.textContent = ` ${e.platform || ''}`;
    li.append(a, meta);
    ul.append(li);
  }
  section.hidden = false;
}
