// Search ranking shared by the instant search UI and its tests. Mirrors the
// server: exact name, prefix, substring, then fuzzy (subsequence) matches,
// then summary matches. Ties: shorter name, then alphabetical.

export function normalize(q) {
  return q.toLowerCase().trim().split(/\s+/).filter(Boolean).join('-').slice(0, 64);
}

export function nameScore(name, q) {
  if (name === q) return 0;
  if (name.startsWith(q)) return 1000;
  const i = name.indexOf(q);
  if (i >= 0) return 2000 + i;
  let gaps = 0;
  let n = 0;
  for (const ch of q) {
    let found = false;
    while (n < name.length) {
      if (name[n++] === ch) { found = true; break; }
      gaps++;
    }
    if (!found) return -1;
  }
  return 3000 + gaps;
}

export function rank(commands, query, limit = 10) {
  const q = normalize(query);
  if (!q) return [];
  const words = query.toLowerCase().trim();
  const hits = [];
  for (const c of commands) {
    let score = nameScore(c.name, q);
    if (score < 0 && words.length >= 3 && c.summary && c.summary.toLowerCase().includes(words)) {
      score = 4000;
    }
    if (score >= 0) hits.push({ c, score });
  }
  hits.sort((a, b) => a.score - b.score || a.c.name.length - b.c.name.length ||
    (a.c.name < b.c.name ? -1 : a.c.name > b.c.name ? 1 : 0));
  return hits.slice(0, limit).map((h) => h.c);
}

export function pageURL(base, name, lang) {
  return base + encodeURIComponent(name) + (lang ? '?lang=' + encodeURIComponent(lang) : '');
}
