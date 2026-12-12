'use strict';
// Resources page: pure grouping functions (also exported for node tests) and
// the DOM rendering, which only runs in a browser.

var TRANSIT = 'In transit (cargo)';

function parseDuration(s) {
  var re = /(\d+(?:\.\d+)?)(h|ms|m|s)/g, ms = 0, m;
  var unit = {h: 3600e3, m: 60e3, s: 1e3, ms: 1};
  while ((m = re.exec(s || '')) !== null) ms += parseFloat(m[1]) * unit[m[2]];
  return ms;
}

function isStale(source, capturedAt, now, stale) {
  var limit = parseDuration(stale && stale[source]);
  if (!limit) return false;
  return now - Date.parse(capturedAt) > limit;
}

function formatAge(ms) {
  var m = Math.floor(ms / 60e3);
  if (m < 60) return Math.max(m, 0) + 'm';
  var h = Math.floor(m / 60);
  if (h < 48) return h + 'h';
  return Math.floor(h / 24) + 'd';
}

function cmp(a, b) { return a < b ? -1 : a > b ? 1 : 0; }

function minTime(a, b) { return !a || Date.parse(b) < Date.parse(a) ? b : a; }

// addPath inserts qty under node along labels, creating nodes on demand.
function addPath(node, labels, qty, ts, source) {
  node.total += qty;
  node.oldest = minTime(node.oldest, ts);
  var cur = node;
  for (var i = 0; i < labels.length; i++) {
    var next = cur.byLabel[labels[i]];
    if (!next) {
      next = {label: labels[i], total: 0, oldest: '', children: [], byLabel: {}};
      cur.byLabel[labels[i]] = next;
      cur.children.push(next);
    }
    next.total += qty;
    next.oldest = minTime(next.oldest, ts);
    if (i === labels.length - 1) {
      next.source = source;
      next.leaf = true;
    }
    cur = next;
  }
}

function finish(node) {
  node.children.sort(function (a, b) { return cmp(a.label, b.label); });
  node.children.forEach(finish);
  delete node.byLabel;
}

function agentLeaf(r, withStation) {
  if (r.source === 'cargo' && r.ship) return r.agent + ' · ' + r.ship + ' hold' + (r.station ? ' @ ' + r.station : '');
  if (r.source === 'cargo') return r.agent + ' · cargo';
  if (r.source === 'agent') return withStation ? r.agent + ' @ ' + r.station : r.agent;
  return withStation ? r.station : 'faction storage';
}

function pathFor(r, mode) {
  var station = (r.source === 'cargo' && !r.ship) || !r.station ? TRANSIT : r.station;
  if (mode === 'station') return [station, r.faction, r.tier, agentLeaf(r, false)];
  if (mode === 'faction-station') return [r.faction, station, r.tier, agentLeaf(r, false)];
  return [r.faction, r.tier, agentLeaf(r, true)];
}

function buildTree(rows, mode) {
  var secs = {};
  rows.forEach(function (r) {
    if (!(r.qty > 0)) return;
    var s = secs[r.section] || (secs[r.section] = {});
    var it = s[r.item];
    if (!it) it = s[r.item] = {item: r.item, name: '', total: 0, oldest: '', children: [], byLabel: {}};
    // Cargo rows carry no display name, so take the first real one from any row.
    if (!it.name && r.name && r.name !== r.item) it.name = r.name;
    addPath(it, pathFor(r, mode), r.qty, r.captured_at, r.source);
  });
  return Object.keys(secs).sort().map(function (name) {
    var items = Object.keys(secs[name]).map(function (id) { return secs[name][id]; });
    items.forEach(finish);
    items.sort(function (a, b) { return cmp((a.name || a.item).toLowerCase(), (b.name || b.item).toLowerCase()) || cmp(a.item, b.item); });
    return {section: name, items: items};
  });
}

function filterItems(tree, query) {
  var q = (query || '').trim().toLowerCase();
  if (!q) return tree;
  var out = [];
  tree.forEach(function (sec) {
    var items = sec.items.filter(function (it) {
      return it.item.toLowerCase().indexOf(q) >= 0 || (it.name || '').toLowerCase().indexOf(q) >= 0;
    });
    if (items.length) out.push({section: sec.section, items: items});
  });
  return out;
}

if (typeof module !== 'undefined') {
  module.exports = {buildTree: buildTree, filterItems: filterItems, isStale: isStale,
    formatAge: formatAge, parseDuration: parseDuration};
}

// ---- browser rendering ----
if (typeof document !== 'undefined') (function () {
  var app = document.getElementById('app');
  var data = null, mode = 'faction', query = '', tree = [];
  var openItems = {}, closedSecs = {}; // survive re-renders (search typing)
  var MODES = [['faction', 'Faction'], ['station', 'Station'], ['faction-station', 'Faction → Station']];
  var fmt = new Intl.NumberFormat('en-US');

  try { var saved = localStorage.getItem('resources.mode'); if (saved && MODES.some(function (m) { return m[0] === saved; })) mode = saved; } catch (e) { /* ignore */ }

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  function anyStale(node, now) {
    if (node.leaf && !node.children.length) return isStale(node.source, node.oldest, now, data.stale);
    return node.children.some(function (c) { return anyStale(c, now); });
  }

  function ageSpan(node, now) {
    var span = el('span', 'age' + (anyStale(node, now) ? ' stale' : ''), node.oldest ? formatAge(now - Date.parse(node.oldest)) : '');
    span.title = node.oldest || '';
    return span;
  }

  function renderNode(node, now, depth) {
    var isLeaf = !node.children.length;
    var row = el('div', 'node' + (isLeaf ? ' leaf' : ''));
    row.style.paddingLeft = (depth * 18) + 'px';
    var d = isLeaf ? row : el('details');
    if (isLeaf) {
      row.appendChild(el('span', 'lbl', node.label));
      row.appendChild(el('span', 'qty', fmt.format(node.total)));
      row.appendChild(ageSpan(node, now));
      return row;
    }
    var sum = el('summary', 'node group');
    sum.appendChild(el('span', 'lbl', node.label));
    sum.appendChild(el('span', 'qty', fmt.format(node.total)));
    sum.appendChild(ageSpan(node, now));
    d.appendChild(sum);
    var kids = el('div', 'kids');
    d.appendChild(kids);
    node.children.forEach(function (c) { kids.appendChild(renderNode(c, now, 1)); });
    return d;
  }

  function renderItem(it, now) {
    var d = el('details', 'item');
    var sum = el('summary', 'itemrow');
    var kids = null;
    function fill() {
      if (kids) return;
      kids = el('div', 'kids');
      it.children.forEach(function (c) { kids.appendChild(renderNode(c, now, 0)); });
      d.appendChild(kids);
    }
    sum.appendChild(el('span', 'lbl', it.name && it.name !== it.item ? it.name : it.item));
    if (it.name && it.name !== it.item) sum.appendChild(el('span', 'id', it.item));
    sum.appendChild(el('span', 'qty', fmt.format(it.total)));
    sum.appendChild(ageSpan(it, now));
    d.appendChild(sum);
    if (openItems[it.item]) { d.open = true; fill(); }
    d.addEventListener('toggle', function () {
      if (d.open) { openItems[it.item] = true; fill(); } else delete openItems[it.item];
    });
    return d;
  }

  function render() {
    var now = Date.now();
    var shown = filterItems(tree, query);
    var body = document.getElementById('body');
    body.textContent = '';
    if (!data.rows.length) body.appendChild(el('p', 'note', 'No holdings'));
    else if (!shown.length) body.appendChild(el('p', 'note', "Nothing matches '" + query + "'"));
    shown.forEach(function (sec) {
      var d = el('details', 'section');
      d.open = !closedSecs[sec.section];
      d.addEventListener('toggle', function () {
        if (d.open) delete closedSecs[sec.section]; else closedSecs[sec.section] = true;
      });
      d.appendChild(el('summary', 'sechead', sec.section + ' (' + sec.items.length + ')'));
      sec.items.forEach(function (it) { d.appendChild(renderItem(it, now)); });
      body.appendChild(d);
    });
  }

  function rebuild() { tree = buildTree(data.rows, mode); render(); }

  function showError(msg) {
    app.textContent = '';
    app.appendChild(el('h1', null, 'Resources'));
    app.appendChild(el('p', 'note err', 'Failed to load holdings: ' + msg));
  }

  function init() {
    app.textContent = '';
    var head = el('header');
    head.appendChild(el('h1', null, 'Resources'));
    var search = el('input');
    search.type = 'search';
    search.placeholder = 'search item…';
    search.addEventListener('input', function () { query = search.value; render(); });
    head.appendChild(search);
    var lbl = el('label', null, 'Group: ');
    var sel = el('select');
    MODES.forEach(function (m) {
      var o = el('option', null, m[1]);
      o.value = m[0];
      if (m[0] === mode) o.selected = true;
      sel.appendChild(o);
    });
    sel.addEventListener('change', function () {
      mode = sel.value;
      try { localStorage.setItem('resources.mode', mode); } catch (e) { /* ignore */ }
      rebuild();
    });
    lbl.appendChild(sel);
    head.appendChild(lbl);
    var newest = data.rows.reduce(function (a, r) { return !a || Date.parse(r.captured_at) > Date.parse(a) ? r.captured_at : a; }, '');
    head.appendChild(el('span', 'asof', newest ? 'as of ' + newest.replace('T', ' ').replace(/:\d\dZ$/, 'Z') : ''));
    app.appendChild(head);
    if (data.warning) app.appendChild(el('p', 'note warn', 'Showing previous data; refresh failed: ' + data.warning));
    var body = el('div');
    body.id = 'body';
    app.appendChild(body);
    rebuild();
  }

  fetch('api/holdings').then(function (resp) {
    return resp.text().then(function (txt) {
      if (!resp.ok) throw new Error(txt.trim() || ('HTTP ' + resp.status));
      return JSON.parse(txt);
    });
  }).then(function (j) { data = j; data.rows = data.rows || []; init(); })
    .catch(function (e) { showError(e.message); });
})();
