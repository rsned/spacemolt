'use strict';
const test = require('node:test');
const assert = require('node:assert');
const path = require('node:path');
const C = require(path.join(__dirname, '..', 'web', 'charts.js'));

test('donutArcs sums to a full circle and skips zero slices', () => {
  const arcs = C.donutArcs([3, 1, 0]);
  assert.strictEqual(arcs.length, 2);
  assert.strictEqual(arcs[0].share, 0.75);
  assert.strictEqual(arcs[1].share, 0.25);
  assert.strictEqual(arcs[0].start, 0);
  assert.strictEqual(arcs[0].end, arcs[1].start);
  assert.ok(Math.abs(arcs[1].end - 2 * Math.PI) < 1e-12);
  assert.deepStrictEqual(arcs.map((a) => a.index), [0, 1]);
});

test('donutArcs of all zeros is empty', () => {
  assert.deepStrictEqual(C.donutArcs([0, 0, 0]), []);
  assert.deepStrictEqual(C.donutArcs([]), []);
});

test('linePath handles a single point and a flat series', () => {
  const one = C.linePath([5], 100, 50, 0, 10);
  assert.ok(one.startsWith('M'), one);
  assert.ok(!one.includes('NaN'), one);
  const flat = C.linePath([2, 2, 2], 100, 50, 2, 2);
  assert.ok(!flat.includes('NaN'), flat);
  assert.strictEqual((flat.match(/[ML]/g) || []).length, 3);
  const line = C.linePath([0, 10], 100, 50, 0, 10);
  assert.strictEqual(line, 'M0.0 50.0L100.0 0.0');
});

test('niceScale spans negative and positive values', () => {
  const s = C.niceScale(-1.2e6, 4.7e6);
  assert.ok(s.min <= -1.2e6, JSON.stringify(s));
  assert.ok(s.max >= 4.7e6, JSON.stringify(s));
  assert.ok(s.step > 0, JSON.stringify(s));
  const z = C.niceScale(0, 0);
  assert.ok(z.max > z.min && z.step > 0, JSON.stringify(z));
});

test('fmtM', () => {
  assert.strictEqual(C.fmtM(2879534), '2.88M');
  assert.strictEqual(C.fmtM(-10469600), '(10.47M)');
  assert.strictEqual(C.fmtM(1000000), '1.00M');
  assert.strictEqual(C.fmtM(999960), '1.00M'); // rounds past 999.9k
  assert.strictEqual(C.fmtM(-31680), '(31.7k)');
  assert.strictEqual(C.fmtM(12345), '12.3k');
  assert.strictEqual(C.fmtM(10000), '10.0k');
  assert.strictEqual(C.fmtM(9999), '9,999');
  assert.strictEqual(C.fmtM(-1386), '(1,386)');
  assert.strictEqual(C.fmtM(713.6), '714');
  assert.strictEqual(C.fmtM(0), '0');
  assert.strictEqual(C.fmtM(0.4), '0');
  assert.strictEqual(C.fmtM(-0.4), '0');
  assert.strictEqual(C.fmtM(null), '0');
});
