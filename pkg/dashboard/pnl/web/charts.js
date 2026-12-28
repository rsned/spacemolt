'use strict';
// P&L chart helpers: pure functions, used by the page (window.PnlCharts) and
// by the node tests (module.exports).
(function (root) {
  var TAU = 2 * Math.PI;

  // donutArcs turns slice values into arcs in radians, clockwise from 0.
  // Zero, negative and missing values are skipped; index is the value's position.
  function donutArcs(values) {
    var total = 0;
    (values || []).forEach(function (v) { if (v > 0) total += v; });
    if (!(total > 0)) return [];
    var out = [], at = 0;
    values.forEach(function (v, i) {
      if (!(v > 0)) return;
      var share = v / total;
      out.push({ start: at, end: at + share * TAU, share: share, index: i });
      at += share * TAU;
    });
    out[out.length - 1].end = TAU; // no rounding gap at the top
    return out;
  }

  // linePath draws values evenly spaced across width, min at the bottom and
  // max at the top. A null value breaks the line. One point sits mid-width.
  function linePath(points, width, height, min, max) {
    var n = (points || []).length, span = max - min, d = '', pen = false;
    for (var i = 0; i < n; i++) {
      var v = points[i];
      if (v === null || v === undefined || isNaN(v)) { pen = false; continue; }
      var x = n > 1 ? (i * width) / (n - 1) : width / 2;
      var y = span > 0 ? height - ((v - min) * height) / span : height / 2;
      d += (pen ? 'L' : 'M') + x.toFixed(1) + ' ' + y.toFixed(1);
      pen = true;
    }
    return d;
  }

  // niceScale returns an axis from min to max (always including 0) in about
  // five steps of 1, 2 or 5 times a power of ten.
  function niceScale(min, max) {
    var lo = Math.min(0, min || 0), hi = Math.max(0, max || 0);
    if (hi === lo) hi = lo + 1;
    var raw = (hi - lo) / 5, mag = Math.pow(10, Math.floor(Math.log10(raw))), f = raw / mag;
    var step = (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * mag;
    return { min: Math.floor(lo / step) * step, max: Math.ceil(hi / step) * step, step: step };
  }

  // fmtM formats credits as millions with two decimals; negatives in
  // parentheses. An amount that rounds to zero is "0.00M".
  function fmtM(n) {
    var m = Math.round((Number(n) || 0) / 1e4) / 100;
    if (m === 0) return '0.00M';
    var s = Math.abs(m).toFixed(2) + 'M';
    return m < 0 ? '(' + s + ')' : s;
  }

  var api = { donutArcs: donutArcs, linePath: linePath, niceScale: niceScale, fmtM: fmtM };
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else root.PnlCharts = api;
})(this);
