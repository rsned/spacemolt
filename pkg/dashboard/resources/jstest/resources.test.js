'use strict';
const test = require('node:test');
const assert = require('node:assert');
const path = require('node:path');
const R = require(path.join(__dirname, '..', 'web', 'resources.js'));

const T = '2026-12-12T20:00:00Z';
function row(o) {
  return Object.assign({item: 'a', name: 'A', section: 'Refined', faction: 'CRFT',
    tier: 'Faction Storage', agent: '', station: 'Voss', source: 'faction', qty: 1, captured_at: T}, o);
}
const fixture = [
  row({item: 'a', qty: 10}),
  row({item: 'a', qty: 5, tier: 'Faction Agents Storage', agent: 'miner-1', source: 'agent', station: 'CJ', captured_at: '2026-12-12T18:00:00Z'}),
  row({item: 'a', qty: 3, faction: 'Independent', tier: 'Agents Storage', agent: 'x-1', source: 'agent', station: 'Beid'}),
  row({item: 'b', name: 'B', qty: 7}),
  row({item: 'b', name: 'B', qty: 2, tier: 'Faction Agents Storage', agent: 'trucker-117', source: 'cargo', station: ''}),
  row({item: 'b', name: 'B', qty: 4, faction: 'Independent', tier: 'Agents Storage', agent: 'y-2', source: 'agent', station: 'CJ'}),
];

function checkNode(n) {
  if (n.children.length) {
    assert.strictEqual(n.total, n.children.reduce((s, c) => s + c.total, 0), n.label || n.item);
    n.children.forEach(checkNode);
  }
}

test('totalsEqualRowSums', () => {
  for (const mode of ['faction', 'station', 'faction-station']) {
    const tree = R.buildTree(fixture, mode);
    for (const sec of tree) for (const it of sec.items) {
      const want = fixture.filter(r => r.item === it.item).reduce((s, r) => s + r.qty, 0);
      assert.strictEqual(it.total, want);
      checkNode(it);
    }
  }
});

test('factionTiers', () => {
  const rows = [
    row({qty: 1}),
    row({qty: 1, tier: 'Faction Agents Storage', agent: 'm', source: 'agent'}),
    row({qty: 1, faction: 'Independent', tier: 'Agents Storage', agent: 'i', source: 'agent'}),
  ];
  const it = R.buildTree(rows, 'faction')[0].items[0];
  assert.deepStrictEqual(it.children.map(c => c.label), ['CRFT', 'Independent']);
  assert.deepStrictEqual(it.children[0].children.map(c => c.label), ['Faction Agents Storage', 'Faction Storage']);
  assert.deepStrictEqual(it.children[1].children.map(c => c.label), ['Agents Storage']);
});

test('cargoLeaf', () => {
  const rows = [row({tier: 'Faction Agents Storage', agent: 'trucker-117', source: 'cargo', station: ''})];
  const f = R.buildTree(rows, 'faction')[0].items[0];
  assert.strictEqual(f.children[0].children[0].children[0].label, 'trucker-117 · cargo');
  const s = R.buildTree(rows, 'station')[0].items[0];
  assert.strictEqual(s.children[0].label, 'In transit (cargo)');
});

test('agentLeafLabel', () => {
  const rows = [row({tier: 'Faction Agents Storage', agent: 'm', source: 'agent', station: 'CJ'})];
  const f = R.buildTree(rows, 'faction')[0].items[0];
  assert.strictEqual(f.children[0].children[0].children[0].label, 'm @ CJ');
});

test('sectionsAlphabetical', () => {
  const rows = [row({section: 'Uncategorized', item: 'u'}), row({section: 'Refined', item: 'r'}), row({section: 'Module - Mining', item: 'm'})];
  assert.deepStrictEqual(R.buildTree(rows, 'faction').map(s => s.section), ['Module - Mining', 'Refined', 'Uncategorized']);
});

test('oldest', () => {
  const it = R.buildTree(fixture, 'faction')[0].items.find(i => i.item === 'a');
  assert.strictEqual(it.oldest, '2026-12-12T18:00:00Z');
});

test('staleThresholds', () => {
  const stale = {faction: '2h0m0s', agent: '24h0m0s', cargo: '2h0m0s'};
  const now = Date.parse(T);
  assert.strictEqual(R.isStale('agent', new Date(now - 25 * 3600e3).toISOString(), now, stale), true);
  assert.strictEqual(R.isStale('agent', new Date(now - 23 * 3600e3).toISOString(), now, stale), false);
  assert.strictEqual(R.isStale('cargo', new Date(now - 3 * 3600e3).toISOString(), now, stale), true);
});

test('parseDuration', () => {
  assert.strictEqual(R.parseDuration('2h0m0s'), 7200e3);
  assert.strictEqual(R.parseDuration('1h30m0s'), 5400e3);
  assert.strictEqual(R.parseDuration('45m0s'), 2700e3);
  assert.strictEqual(R.parseDuration('24h0m0s'), 86400e3);
});

test('formatAge', () => {
  assert.strictEqual(R.formatAge(20 * 60e3), '20m');
  assert.strictEqual(R.formatAge(2 * 3600e3), '2h');
  assert.strictEqual(R.formatAge(3 * 86400e3), '3d');
});

test('emptyAndNoMatch', () => {
  assert.deepStrictEqual(R.buildTree([], 'faction'), []);
  assert.deepStrictEqual(R.filterItems(R.buildTree(fixture, 'faction'), 'zzz'), []);
  const f = R.filterItems(R.buildTree(fixture, 'faction'), 'B');
  assert.strictEqual(f.length, 1);
  assert.strictEqual(f[0].items.length, 1);
});

test('storedHullLeaf', () => {
  const rows = [row({tier: 'Faction Agents Storage', agent: 'trucker-117', source: 'cargo', station: 'Voss', ship: 'Theoria'})];
  const f = R.buildTree(rows, 'faction')[0].items[0];
  assert.strictEqual(f.children[0].children[0].children[0].label, 'trucker-117 · Theoria hold @ Voss');
  const s = R.buildTree(rows, 'station')[0].items[0];
  assert.strictEqual(s.children[0].label, 'Voss');
  assert.strictEqual(s.children[0].children[0].children[0].children[0].label, 'trucker-117 · Theoria hold @ Voss');
  const noBase = [row({agent: 'a', source: 'cargo', station: '', ship: 'Theoria'})];
  assert.strictEqual(R.buildTree(noBase, 'faction')[0].items[0].children[0].children[0].children[0].label, 'a · Theoria hold');
  assert.strictEqual(R.buildTree(noBase, 'station')[0].items[0].children[0].label, 'In transit (cargo)');
});

test('displayNamePrefersRealName', () => {
  const rows = [
    row({item: 'ore', name: 'ore', source: 'cargo', agent: 'a', station: ''}),
    row({item: 'ore', name: '', qty: 1}),
    row({item: 'ore', name: 'Iron Ore', qty: 1}),
    row({item: 'ore', name: 'Other', qty: 1}),
  ];
  assert.strictEqual(R.buildTree(rows, 'faction')[0].items[0].name, 'Iron Ore');
  assert.strictEqual(R.buildTree([row({item: 'z', name: 'z'})], 'faction')[0].items[0].name, '');
});
