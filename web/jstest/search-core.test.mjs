// Run with: node --test web/jstest/*.test.mjs
// The module is loaded from source as a data: URL so no package.json is
// needed next to the served files.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const src = await readFile(new URL('../static/js/search-core.js', import.meta.url), 'utf8');
const { normalize, nameScore, rank, pageURL } = await import(
  'data:text/javascript,' + encodeURIComponent(src)
);

const index = [
  { name: 'tar', summary: 'Archiving utility.' },
  { name: 'tarsnap', summary: 'Secure backups.' },
  { name: 'gtar', summary: 'GNU tar.' },
  { name: 'git-commit', summary: 'Commit files to the repository.' },
  { name: 'gzip', summary: 'Compress files.' },
  { name: 'zip', summary: 'Package and compress (archive) files.' },
];

test('normalize', () => {
  assert.equal(normalize('  Git   Commit '), 'git-commit');
  assert.equal(normalize(''), '');
  assert.equal(normalize('a'.repeat(100)).length, 64);
});

test('nameScore ranks exact < prefix < substring < fuzzy', () => {
  const exact = nameScore('tar', 'tar');
  const prefix = nameScore('tarsnap', 'tar');
  const sub = nameScore('gtar', 'tar');
  const fuzzy = nameScore('gzip', 'gzp');
  assert.ok(exact < prefix && prefix < sub && sub < fuzzy);
  assert.equal(nameScore('tar', 'xyz'), -1);
});

test('rank orders like the server', () => {
  assert.deepEqual(rank(index, 'tar').map((c) => c.name), ['tar', 'tarsnap', 'gtar']);
  assert.deepEqual(rank(index, 'git commit').map((c) => c.name), ['git-commit']);
  assert.deepEqual(rank(index, 'tar', 1).map((c) => c.name), ['tar']);
  assert.deepEqual(rank(index, '   '), []);
});

test('rank falls back to summaries after names', () => {
  const names = rank(index, 'archiv').map((c) => c.name);
  assert.deepEqual(names, ['tar', 'zip']);
  assert.deepEqual(rank(index, 'ar').map((c) => c.name).includes('zip'), false, 'short queries do not search summaries');
});

test('pageURL escapes names', () => {
  assert.equal(pageURL('/', 'tar', ''), '/tar');
  assert.equal(pageURL('/docs/', '[', 'it'), '/docs/%5B?lang=it');
  assert.equal(pageURL('/', 'a?b#c', ''), '/a%3Fb%23c');
});
