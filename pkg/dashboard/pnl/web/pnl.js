'use strict';
// P&L page: reads /api/meta, /api/statement, /api/runrate and /api/trend and
// draws the statement. Field names follow pkg/pnl/statement.go; every list in
// the statement may arrive as null and is read through arr().
(function () {
  var C = window.PnlCharts;
  var $ = function (id) { return document.getElementById(id); };
  var arr = function (x) { return Array.isArray(x) ? x : []; };
  var num = function (x) { return typeof x === 'number' && isFinite(x) ? x : 0; };
  var esc = function (s) {
    return String(s === null || s === undefined ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  };
  var MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  var COLORS = ['var(--c1)', 'var(--c2)', 'var(--c3)', 'var(--c4)', 'var(--c5)', 'var(--c6)', 'var(--c7)'];

  var meta = null;
  var view = { week: '', faction: '', mode: 'weekly' };
  var data = { st: null, prev: null, rr: null, trend: null };

  // ---- formatting ----
  function exact(n) {
    var v = Math.round(num(n));
    var s = Math.abs(v).toLocaleString('en-US') + ' cr';
    return v < 0 ? '(' + s + ')' : s;
  }
  function money(n) { return '<span title="' + esc(exact(n)) + '">' + C.fmtM(n) + '</span>'; }
  function units(n) {
    var a = Math.abs(num(n));
    if (a >= 1e6) return (n / 1e6).toFixed(2) + 'M';
    if (a >= 1e4) return Math.round(n / 1e3) + 'k';
    if (a >= 1e3) return (n / 1e3).toFixed(1) + 'k';
    return String(Math.round(n));
  }
  function exactUnits(n) { return Math.round(num(n)).toLocaleString('en-US'); }
  function pct(part, whole) { return whole ? Math.round((part / whole) * 100) + '%' : '–'; }
  function plural(n, w) { return n + ' ' + w + (n === 1 ? '' : 's'); }
  function day(s) { // "2026-12-21" -> Date (UTC)
    var p = String(s || '').split('-');
    return new Date(Date.UTC(+p[0], +p[1] - 1, +p[2]));
  }
  function dm(s) { var d = day(s); return d.getUTCDate() + ' ' + MONTHS[d.getUTCMonth()]; }
  function lastOf(to) { var d = day(to); d.setUTCDate(d.getUTCDate() - 1); return d; }
  function period(w) {
    var a = day(w.from), b = lastOf(w.to);
    var left = a.getUTCDate() + (a.getUTCMonth() !== b.getUTCMonth() ? ' ' + MONTHS[a.getUTCMonth()] : '');
    return left + '–' + b.getUTCDate() + ' ' + MONTHS[b.getUTCMonth()] + ' ' + b.getUTCFullYear();
  }
  function itemName(id) { return String(id || '').replace(/_/g, ' '); }

  // fileTag mirrors pnl.fileTag: the saved statement's file-name part.
  function fileTag(f) {
    if (!f || f.id === '') return '';
    if (f.id === 'none') return 'none';
    var clean = function (s) { return String(s || '').toLowerCase().replace(/[^a-z0-9_-]/g, ''); };
    return clean(f.tag) || clean(f.id);
  }

  // ---- data ----
  function getJSON(url) {
    return fetch(url).then(function (r) {
      return r.text().then(function (t) {
        if (!r.ok) throw new Error(t.trim() || 'HTTP ' + r.status);
        return JSON.parse(t);
      });
    });
  }
  var q = function (o) {
    return Object.keys(o).map(function (k) { return k + '=' + encodeURIComponent(o[k]); }).join('&');
  };
  function weekInfo() { return arr(meta.weeks).filter(function (w) { return w.id === view.week; })[0]; }
  function factionInfo() { return arr(meta.factions).filter(function (f) { return f.id === view.faction; })[0]; }
  function isFaction() { return view.faction !== ''; }

  function syncURL() {
    var p = new URLSearchParams();
    p.set('week', view.week);
    if (view.faction) p.set('faction', view.faction);
    if (view.mode !== 'weekly') p.set('trend', view.mode);
    history.replaceState(null, '', '?' + p.toString());
  }

  // Each load carries a generation number; a response for an older view is dropped.
  var gen = { st: 0, rr: 0, trend: 0 };
  function loadStatement() {
    var g = ++gen.st, url = 'api/statement?' + q({ week: view.week, faction: view.faction });
    return getJSON(url).then(function (j) {
      if (g === gen.st) { data.st = j.statement; data.prev = j.previous; }
    });
  }
  function loadRunRate() {
    var g = ++gen.rr;
    return getJSON('api/runrate?' + q({ faction: view.faction })).then(function (j) { if (g === gen.rr) data.rr = j; });
  }
  // loadTrend fetches the trend and redraws its section; a trend is many
  // statement builds, so the rest of the page does not wait for it.
  function loadTrend() {
    var g = ++gen.trend;
    data.trend = null;
    redrawTrend();
    getJSON('api/trend?' + q({ mode: view.mode, faction: view.faction })).then(function (j) {
      if (g !== gen.trend) return;
      data.trend = arr(j);
      redrawTrend();
    }).catch(function (e) {
      if (g !== gen.trend) return;
      data.trend = e;
      redrawTrend();
    });
  }
  function redrawTrend() {
    var box = $('trendbox');
    if (!box) return; // drawn with the page
    box.outerHTML = trend();
    wireTrend();
  }
  function reload(parts, withTrend) {
    syncURL();
    drawBar();
    if (withTrend) loadTrend();
    Promise.all(parts.map(function (f) { return f(); })).then(render).catch(showError);
  }
  function showError(e) {
    $('body').innerHTML = '<div class="note err">' + esc(e.message || e) + '</div>';
  }

  // ---- header, banner, chips and week picker ----
  function drawHeader() {
    $('asof').textContent = meta.last_day ? 'ledger through ' + dm(meta.last_day) + ' · rules v' + meta.rules_version : 'ledger not rolled yet';
    $('banner').innerHTML = meta.stale
      ? '<div class="banner">The ledger is stale: last rolled for ' + esc(meta.last_day || 'no day') +
        '. Check that <code>bin/pnl-roll --watch</code> is running.</div>'
      : '';
  }

  function drawBar() {
    var weeks = arr(meta.weeks);
    var i = weeks.findIndex(function (w) { return w.id === view.week; });
    var w = weeks[i];
    var chips = arr(meta.factions).map(function (f) {
      return '<button class="chip' + (f.id === view.faction ? ' on' : '') + '" data-faction="' + esc(f.id) + '"' +
        ' aria-pressed="' + (f.id === view.faction) + '"' + (f.name ? ' title="' + esc(f.name) + '"' : '') + '>' +
        esc(f.id === '' ? 'All factions' : f.tag) + '</button>';
    }).join('');
    var opts = weeks.map(function (x) {
      return '<option value="' + esc(x.id) + '"' + (x.id === view.week ? ' selected' : '') + '>Week of ' + dm(x.from) +
        (x.provisional ? ' · provisional' : '') + '</option>';
    }).join('');
    var saved = '';
    if (w && w.frozen) {
      var tag = fileTag(factionInfo());
      saved = '<a class="chip" href="statements/' + esc(w.id + (tag ? '-' + tag : '')) + '.html" target="_blank" rel="noopener">Saved statement</a>';
    }
    $('bar').innerHTML = '<div class="chips" role="group" aria-label="Faction">' + chips + '</div>' +
      '<div class="week"><button class="chip" id="older" title="Older week"' + (i >= weeks.length - 1 ? ' disabled' : '') + '>◀</button>' +
      '<select id="weeksel" aria-label="Week">' + opts + '</select>' +
      '<button class="chip" id="newer" title="Newer week"' + (i <= 0 ? ' disabled' : '') + '>▶</button>' + saved + '</div>';
    $('bar').querySelectorAll('[data-faction]').forEach(function (b) {
      b.addEventListener('click', function () {
        if (view.faction === b.dataset.faction) return;
        view.faction = b.dataset.faction;
        reload([loadStatement, loadRunRate], true);
      });
    });
    var pick = function (id) { if (id && id !== view.week) { view.week = id; reload([loadStatement]); } };
    $('weeksel').addEventListener('change', function (e) { pick(e.target.value); });
    $('older').addEventListener('click', function () { pick((weeks[i + 1] || {}).id); });
    $('newer').addEventListener('click', function () { pick((weeks[i - 1] || {}).id); });
  }

  // ---- run-rate strip ----
  function runRate() {
    var rr = data.rr;
    if (!rr) return '';
    var max = Math.max(num(rr.day.income), -num(rr.day.costs), num(rr.avg7.income), -num(rr.avg7.costs), 1);
    var bar = function (label, v, color) {
      var w = Math.min(100, (Math.abs(v) / max) * 100);
      return '<div class="rr-bar"><span>' + label + '</span><div class="rr-track" title="' + esc(label + ': ' + exact(v)) + '">' +
        '<div class="rr-fill" style="width:' + w.toFixed(1) + '%;background:' + color + '"></div></div></div>';
    };
    var col = function (title, r) {
      return '<div><div class="rr-head"><span class="dim">' + title + '</span><b title="' + esc(exact(r.net)) + '">' + C.fmtM(r.net) + '</b></div>' +
        '<div class="rr-figs">' +
        '<span>Recurring income</span><span class="n">' + money(r.income) + ' · ' + plural(num(r.income_events), 'receipt') + '</span>' +
        '<span>Recurring costs</span><span class="n">' + money(r.costs) + ' · ' + plural(num(r.cost_events), 'payment') + '</span>' +
        '<span>Costs before taxes</span><span class="n">' + money(r.costs_before_taxes) + '</span>' +
        '<span>Recurring costs covered</span><span class="n">' + (r.costs ? Math.round(num(r.covered_pct)) + '%' : '–') + '</span>' +
        '<span>Net per hour</span><span class="n" title="' + esc(exact(r.net_per_hour)) + '">' + exactUnits(r.net_per_hour) + ' cr</span>' +
        '</div>' + bar('Income', r.income, 'var(--c2)') + bar('Costs', r.costs, 'var(--c5)') + '</div>';
    };
    return '<section class="box"><h4>Daily run rate <span class="tag">recurring: no capital, no transfers</span></h4>' +
      '<div class="runrate">' + col('Last full day · ' + dm(rr.date), rr.day) + col('7-day average to ' + dm(rr.date), rr.avg7) + '</div></section>';
  }

  // ---- tiles ----
  function costsOf(s) { return num(s.total_revenue) - num(s.net_profit); } // goods, operations and taxes, as a positive number
  function tiles(s, p) {
    var hasPrev = p && (p.total_revenue || p.net_profit || p.total_capital || p.cash_change);
    var tile = function (label, v, pv, upIsGood, context) {
      var d = '';
      if (hasPrev) {
        var diff = v - pv, cls = diff === 0 || upIsGood === null ? '' : (diff > 0) === upIsGood ? ' good' : ' bad';
        d = '<small class="delta' + cls + '" title="' + esc(exact(diff)) + '">' + (diff > 0 ? '▲ ' : diff < 0 ? '▼ ' : '') +
          C.fmtM(Math.abs(diff)) + ' vs week before</small>';
      } else {
        d = '<small>no week before to compare</small>';
      }
      return '<div class="tile"><small>' + label + '</small><b title="' + esc(exact(v)) + '">' + C.fmtM(v) + '</b>' + d +
        '<small>' + context + '</small></div>';
    };
    var rev = num(s.total_revenue), costs = costsOf(s), capital = -num(s.total_capital);
    return '<div class="tiles">' +
      tile('Revenue', rev, num(p.total_revenue), true, plural(arr(s.revenue).reduce(function (a, l) { return a + num(l.events); }, 0), 'receipt')) +
      tile('Operating costs', costs, costsOf(p), false, 'goods, operations, taxes · ' + pct(costs, rev) + ' of revenue') +
      tile('Net profit', num(s.net_profit), num(p.net_profit), true, pct(num(s.net_profit), rev) + ' of revenue') +
      tile('Capital spending', capital, -num(p.total_capital), null, 'builds, ships, licences') +
      tile('Net change in cash', num(s.cash_change), num(p.cash_change), true, s.treasury_captured ? 'wallets plus treasuries' : 'wallets only') +
      '</div>';
  }

  // ---- tables ----
  function row(cls, label, note, amount, title) {
    return '<tr class="' + cls + '"><td' + (title ? ' title="' + esc(title) + '"' : '') + '>' + label + '</td><td class="note">' + note +
      '</td><td class="n">' + (amount === null ? '' : money(amount)) + '</td></tr>';
  }
  function grp(label) { return '<tr class="grp"><td colspan="3">' + label + '</td></tr>'; }
  var LINE_NOTES = {
    purchases: 'goods bought by trading fleets',
    goods_bought: 'bought by other fleets',
    treasury_residual: 'treasury spend no event explains',
    inter_faction_income: 'from our other factions',
    inter_faction_costs: 'paid to our other factions',
  };
  function lineRows(lines, cls) {
    return arr(lines).map(function (l) {
      var note = LINE_NOTES[l.key] || '';
      if (l.events) note += (note ? ' · ' : '') + plural(l.events, 'event');
      if (num(l.agents) > 0) note += (note ? ' · ' : '') + plural(l.agents, 'agent') + ', ' + C.fmtM(num(l.amount) / l.agents) + ' each';
      return row(cls || 'sub', esc(l.label || l.key), esc(note), l.amount);
    }).join('');
  }
  function sum(lines) { return arr(lines).reduce(function (a, l) { return a + num(l.amount); }, 0); }

  function operations(s) {
    var h = grp('Revenue') + (arr(s.revenue).length ? lineRows(s.revenue) : row('sub', 'None', '', null)) +
      row('t', 'Total revenue', '', s.total_revenue);
    if (arr(s.cost_of_goods).length) {
      h += lineRows(s.cost_of_goods) + row('t', 'Gross profit', pct(num(s.gross_profit), num(s.total_revenue)) + ' of revenue', s.gross_profit);
    }
    h += grp('Operating costs') + (arr(s.operating).length ? lineRows(s.operating) : row('sub', 'None', '', null)) +
      row('t', 'Total operating costs', '', s.total_operating);
    if (arr(s.taxes).length) {
      h += row('sub', 'Taxes', '', s.total_taxes) + lineRows(s.taxes, 'sub2');
    }
    h += row('net', 'Net profit', pct(num(s.net_profit), num(s.total_revenue)) + ' of revenue', s.net_profit);
    if (isFaction()) {
      h += grp('Below net profit') +
        (arr(s.transfers).length ? lineRows(s.transfers) : row('sub', 'Transfers', 'none with our other factions', 0));
      if (s.inter_faction_income || s.inter_faction_costs) {
        h += row('sub2', 'Inter-faction income, in revenue', '', s.inter_faction_income) +
          row('sub2', 'Inter-faction costs, in operating costs', '', s.inter_faction_costs);
      }
    }
    return '<section class="box"><h4>Statement of operations</h4><div class="tablewrap"><table>' + h + '</table></div></section>';
  }

  function contribution(s) {
    var lines = arr(s.lines);
    var tr = function (cls, l) {
      var note = l.fleet ? plural(num(l.agents), 'agent') + (l.cost_center ? ' · cost center' : '') : 'taxes on property and income, treasury';
      return '<tr class="' + cls + '"><td>' + esc(l.label || l.fleet) + '</td><td class="note">' + note + '</td><td class="n">' + money(l.revenue) +
        '</td><td class="n">' + money(l.costs) + '</td><td class="n">' + money(l.net) + '</td></tr>';
    };
    var tot = lines.reduce(function (a, l) { return { revenue: a.revenue + num(l.revenue), costs: a.costs + num(l.costs), net: a.net + num(l.net) }; },
      { revenue: 0, costs: 0, net: 0 });
    return '<section class="box"><h4>Contribution by business line</h4><div class="tablewrap"><table class="lines">' +
      '<tr><th>Line</th><th></th><th class="n">Revenue</th><th class="n">Costs</th><th class="n">Net</th></tr>' +
      lines.map(function (l) { return tr('sub', l); }).join('') +
      '<tr class="t"><td>Net profit</td><td></td><td class="n">' + money(tot.revenue) + '</td><td class="n">' + money(tot.costs) +
      '</td><td class="n">' + money(tot.net) + '</td></tr></table></div></section>';
  }

  function capitalAndCash(s) {
    var captured = !!s.treasury_captured;
    var h = (arr(s.capital).length ? lineRows(s.capital) : row('sub', 'None', '', null)) +
      row('t', 'Total capital spending', '', s.total_capital) +
      grp('Cash') +
      row('sub', 'Cash, opening', captured ? 'wallets plus treasuries' : 'wallets only', s.opening_cash) +
      row('sub', 'Cash, closing', captured ? '' : 'wallets only', s.closing_cash);
    if (captured) {
      h += grp('Change in cash, explained') +
        row('sub', 'Net profit', '', s.net_profit) +
        row('sub', 'Capital spending', '', s.total_capital) +
        (isFaction() ? row('sub', 'Transfers', '', sum(s.transfers)) : '') +
        row('sub', 'Treasury timing', 'readings are not at week boundaries', s.treasury_timing,
          'Treasury readings are not taken exactly at week boundaries') +
        (num(s.internal_unmatched) ? row('sub', 'Internal transfers, other side not logged', 'eliminated, but one side is missing from the logs',
          s.internal_unmatched, 'Internal movements whose other leg was never logged (for example the_banker\'s gifts)') : '') +
        row('sub', 'Unexplained, net', '', s.unexplained) +
        row('t', 'Change in cash', '', s.cash_change);
    } else {
      // Uncaptured, Build sets unexplained = cash change - wallet rows; a file frozen
      // before wallet_rows_net existed reads it as 0, so fall back to that identity.
      var wallet = num(s.wallet_rows_net) || num(s.cash_change) - num(s.unexplained);
      h += '<tr class="flag"><td colspan="3">Treasury: not yet captured. Net profit and capital include treasury rows, so the change in wallet cash is explained by wallet activity alone.</td></tr>' +
        row('sub', 'Wallet activity, net', 'every logged wallet movement', wallet) +
        row('sub', 'Unexplained, net', '', s.unexplained) +
        row('t', 'Change in cash (wallets only)', '', s.cash_change);
    }
    return '<section class="box"><h4>Capital spending and cash</h4><div class="tablewrap"><table class="cash">' + h + '</table></div></section>';
  }

  // ---- donuts ----
  function topSlices(items) { // [{label, value}] -> six largest, the rest as "Other"
    items = items.filter(function (x) { return x.value > 0; }).sort(function (a, b) { return b.value - a.value; });
    if (items.length <= 6) return items;
    var rest = items.slice(5).reduce(function (a, x) { return a + x.value; }, 0);
    return items.slice(0, 5).concat([{ label: 'Other', value: rest }]);
  }
  function arcPath(a, R, r) {
    var pt = function (rad, ang) { return (60 + rad * Math.sin(ang)).toFixed(2) + ' ' + (60 - rad * Math.cos(ang)).toFixed(2); };
    var large = a.end - a.start > Math.PI ? 1 : 0;
    return 'M' + pt(R, a.start) + 'A' + R + ' ' + R + ' 0 ' + large + ' 1 ' + pt(R, a.end) +
      'L' + pt(r, a.end) + 'A' + r + ' ' + r + ' 0 ' + large + ' 0 ' + pt(r, a.start) + 'Z';
  }
  function donut(title, items) {
    var slices = topSlices(items), total = slices.reduce(function (a, x) { return a + x.value; }, 0);
    var arcs = C.donutArcs(slices.map(function (x) { return x.value; }));
    var R = 54, r = 36, svg;
    if (!arcs.length) {
      svg = '<circle cx="60" cy="60" r="45" fill="none" stroke="var(--line)" stroke-width="18"/>';
    } else {
      svg = arcs.map(function (a) {
        var x = slices[a.index], tip = esc(x.label + ': ' + C.fmtM(x.value) + ' (' + Math.round(a.share * 100) + '%), ' + exact(x.value));
        if (a.share > 0.9999) {
          return '<circle class="slice" cx="60" cy="60" r="45" fill="none" stroke="' + COLORS[a.index] + '" stroke-width="18"><title>' + tip + '</title></circle>';
        }
        return '<path class="slice" d="' + arcPath(a, R, r) + '" fill="' + COLORS[a.index] + '"><title>' + tip + '</title></path>';
      }).join('');
    }
    svg += '<text x="60" y="56" text-anchor="middle" font-size="10" fill="var(--dim)">' + esc(title) + '</text>' +
      '<text x="60" y="72" text-anchor="middle" font-size="14" font-weight="700" fill="var(--text)">' + C.fmtM(total) + '</text>';
    var legend = arcs.map(function (a) {
      var x = slices[a.index];
      return '<li><i style="background:' + COLORS[a.index] + '"></i><span>' + esc(x.label) + '</span><span class="n" title="' + esc(exact(x.value)) + '">' +
        C.fmtM(x.value) + '</span><span class="pct">' + Math.round(a.share * 100) + '%</span></li>';
    }).join('');
    return '<div class="pie"><svg viewBox="0 0 120 120" role="img" aria-label="' + esc(title + ' by kind') + '">' + svg + '</svg>' +
      '<ul class="lg">' + (legend || '<li><span></span><span class="dim">none this week</span></li>') + '</ul></div>';
  }
  function donuts(s) {
    var income = arr(s.revenue).map(function (l) { return { label: l.label || l.key, value: num(l.amount) }; });
    var costs = arr(s.cost_of_goods).concat(arr(s.operating)).map(function (l) { return { label: l.label || l.key, value: -num(l.amount) }; });
    if (s.total_taxes) costs.push({ label: 'Taxes', value: -num(s.total_taxes) });
    return '<section class="box"><h4>Where the money comes from and goes</h4><div class="pies">' +
      donut('Income', income) + donut('Costs', costs) + '</div></section>';
  }

  // ---- trend ----
  function trend() {
    var weekly = view.mode === 'weekly', pts = arr(data.trend);
    var toggle = '<span class="toggle">' + ['weekly', 'daily'].map(function (m) {
      return '<button class="chip' + (m === view.mode ? ' on' : '') + '" data-mode="' + m + '" aria-pressed="' + (m === view.mode) + '">' + m + '</button>';
    }).join('') + '</span>';
    var head = '<h4>Trend, last ' + (pts.length || (weekly ? 26 : 60)) + (weekly ? ' weeks' : ' days') + toggle + '</h4>';
    if (data.trend === null) return '<section class="box" id="trendbox">' + head + '<div class="note">loading…</div></section>';
    if (data.trend instanceof Error) return '<section class="box" id="trendbox">' + head + '<div class="note err">' + esc(data.trend.message) + '</div></section>';
    if (!pts.length) return '<section class="box" id="trendbox">' + head + '<div class="note">no history</div></section>';

    var series = pts.map(function (p) {
      return { start: p.start, revenue: num(p.revenue), costs: -num(p.costs), net: num(p.net), capital: -num(p.capital) };
    });
    var all = [];
    series.forEach(function (p) { all.push(p.revenue, p.costs, p.net, p.capital); });
    var sc = C.niceScale(Math.min.apply(null, all), Math.max.apply(null, all));
    var W = 640, H = 230, L = 52, Rm = 8, T = 18, B = 26, pw = W - L - Rm, ph = H - T - B, n = series.length;
    var slot = pw / n, barW = Math.max(2, slot * 0.55), pad = slot / 2, iw = pw - 2 * pad;
    var X = function (i) { return pad + (n > 1 ? (i * iw) / (n - 1) : iw / 2); };
    var Y = function (v) { return ph - ((v - sc.min) * ph) / (sc.max - sc.min); };
    var axisM = function (v) { var m = v / 1e6, s = Math.abs(m) >= 10 || m === Math.round(m) ? Math.abs(m).toFixed(0) : Math.abs(m).toFixed(1); return m < 0 ? '(' + s + 'M)' : s + 'M'; };

    var g = '';
    for (var v = sc.min; v <= sc.max + sc.step / 2; v += sc.step) {
      var y = Y(v).toFixed(1);
      g += '<line x1="0" x2="' + pw + '" y1="' + y + '" y2="' + y + '"' + (Math.abs(v) < sc.step / 2 ? ' class="zero"' : '') + '/>' +
        '<text x="-6" y="' + y + '" dy="3.5" text-anchor="end">' + (Math.abs(v) < sc.step / 2 ? '0' : axisM(v)) + '</text>';
    }
    var every = Math.max(1, Math.ceil(n / 6)), xl = '';
    series.forEach(function (p, i) {
      if ((n - 1 - i) % every === 0) xl += '<text x="' + X(i).toFixed(1) + '" y="' + (ph + 16) + '" text-anchor="middle">' + dm(p.start) + '</text>';
    });
    var bars = series.map(function (p, i) {
      if (!p.capital) return '';
      var y0 = Y(0), y1 = Y(p.capital);
      return '<rect x="' + (X(i) - barW / 2).toFixed(1) + '" y="' + Math.min(y0, y1).toFixed(1) + '" width="' + barW.toFixed(1) +
        '" height="' + Math.abs(y1 - y0).toFixed(1) + '" fill="var(--c3)" fill-opacity=".45"><title>' +
        esc('Capital spending ' + dm(p.start) + ': ' + C.fmtM(p.capital)) + '</title></rect>';
    }).join('');
    var line = function (key, color, dash) {
      var d = C.linePath(series.map(function (p) { return p[key]; }), iw, ph, sc.min, sc.max);
      return '<path d="' + d + '" transform="translate(' + pad.toFixed(1) + ' 0)" fill="none" stroke="' + color + '" stroke-width="2"' +
        (dash ? ' stroke-dasharray="5 3"' : '') + ' stroke-linejoin="round"/>';
    };
    var names = { revenue: 'Revenue', costs: 'Costs', net: 'Net profit' };
    var dots = function (key, color) {
      return series.map(function (p, i) {
        return '<circle cx="' + X(i).toFixed(1) + '" cy="' + Y(p[key]).toFixed(1) + '" r="' + (n > 30 ? 1.8 : 2.6) + '" fill="' + color + '"><title>' +
          esc(names[key] + ' ' + dm(p.start) + ': ' + C.fmtM(p[key]) + ', ' + exact(p[key])) + '</title></circle>';
      }).join('');
    };
    var cols = series.map(function (p, i) {
      return '<rect class="hover" x="' + (X(i) - slot / 2).toFixed(1) + '" y="0" width="' + slot.toFixed(1) + '" height="' + ph + '" fill="transparent"><title>' +
        esc((weekly ? 'Week of ' : '') + dm(p.start) + '\nRevenue ' + C.fmtM(p.revenue) + '\nCosts ' + C.fmtM(p.costs) +
          '\nNet profit ' + C.fmtM(p.net) + '\nCapital spending ' + C.fmtM(p.capital)) + '</title></rect>';
    }).join('');
    var svg = '<svg class="trend" viewBox="0 0 ' + W + ' ' + H + '" role="img" aria-label="Revenue, costs, net profit and capital spending by ' + (weekly ? 'week' : 'day') + '">' +
      '<text x="0" y="10">credits, millions</text>' +
      '<g transform="translate(' + L + ' ' + T + ')"><g class="grid">' + g + '</g>' + cols + bars +
      line('revenue', 'var(--c1)') + line('costs', 'var(--c5)') + line('net', 'var(--c2)', true) +
      dots('revenue', 'var(--c1)') + dots('costs', 'var(--c5)') + dots('net', 'var(--c2)') + xl +
      '<text x="' + pw + '" y="' + (ph + 16) + '" dy="10" text-anchor="end">' + (weekly ? 'week starting' : 'day') + '</text></g></svg>';
    var legend = '<div class="legend"><span><i style="background:var(--c1)"></i>Revenue</span><span><i style="background:var(--c5)"></i>Costs</span>' +
      '<span><i class="dash"></i>Net profit</span><span><i class="bar" style="background:var(--c3)"></i>Capital spending</span></div>';
    return '<section class="box" id="trendbox">' + head + svg + legend + '</section>';
  }
  function wireTrend() {
    document.querySelectorAll('#trendbox [data-mode]').forEach(function (b) {
      b.addEventListener('click', function () {
        if (view.mode === b.dataset.mode) return;
        view.mode = b.dataset.mode;
        syncURL();
        loadTrend();
      });
    });
  }

  // ---- production and memo ----
  var KINDS = {
    mined: 'Ore and gas mined', drone_mined: 'Mined by drones', crafted: 'Crafting runs',
    deposited: 'Deposited to our stations', build_material: 'Build materials used',
  };
  function production(s) {
    var by = {};
    arr(s.production).forEach(function (p) { (by[p.kind] = by[p.kind] || []).push(p); });
    var kinds = Object.keys(by);
    var body = kinds.length ? kinds.map(function (k) {
      var items = by[k], total = items.reduce(function (a, p) { return a + num(p.units); }, 0);
      return '<details class="kind"><summary><span class="lbl">' + esc(KINDS[k] || k) + ' <span class="dim">' + plural(items.length, 'item') +
        '</span></span><span class="n" title="' + exactUnits(total) + ' units">' + units(total) + '</span></summary><div class="items tablewrap"><table>' +
        items.map(function (p) {
          return '<tr class="sub"><td>' + esc(itemName(p.item_id)) + '</td><td class="n" title="' + exactUnits(p.units) + '">' + units(p.units) + '</td></tr>';
        }).join('') + '</table></div></details>';
    }).join('') : '<div class="note">none this week</div>';
    return '<section class="box"><h4>Production <span class="tag">units, not in the totals</span></h4>' + body + '</section>';
  }
  function memo(s) {
    var lines = arr(s.memo);
    if (!lines.length) return '';
    var rows = lines.map(function (l) {
      var est = l.estimate === null || l.estimate === undefined ? '<span class="dim">units only</span>'
        : '<span title="' + esc(exact(l.estimate)) + '">≈ ' + C.fmtM(l.estimate) + '</span>';
      return '<tr class="sub"><td>' + esc(l.label) + '</td><td class="note">' + esc(units(num(l.units)) + ' units · ' + l.basis) + '</td><td class="n">' + est + '</td></tr>';
    }).join('');
    return '<section class="box memo"><h4>Purchases avoided <span class="tag">estimate, not in any total</span></h4><div class="tablewrap"><table>' + rows + '</table></div></section>';
  }

  // ---- trading breakdown ----
  function trading(s) {
    var t = s.trading;
    if (!t || !t.total) return '';
    var tr = function (cls, label, l) {
      var each = num(l.agents) > 0 ? '<span title="' + esc(exact(num(l.resold_profit) / l.agents)) + '">' + C.fmtM(num(l.resold_profit) / l.agents) + '</span>' : '';
      return '<tr class="' + cls + '"><td>' + esc(label) + '</td><td class="note">' + (num(l.agents) ? plural(l.agents, 'agent') : '') +
        '</td><td class="n">' + money(l.resold_proceeds) + '</td><td class="n">' + money(-num(l.resold_cost)) + '</td><td class="n">' + money(l.resold_profit) +
        '</td><td class="n">' + each + '</td></tr>';
    };
    var rows = arr(t.by_fleet).filter(function (l) { return num(l.resold_proceeds) || num(l.resold_cost); })
      .map(function (l) { return tr('sub', l.fleet || 'no fleet', l); }).join('');
    var tot = t.total;
    var rest = '<tr class="sub"><td colspan="5">Sold from own stock <span class="dim">mined, crafted or gifted, never bought</span></td><td class="n">' + money(tot.own_stock) + '</td></tr>' +
      '<tr class="sub"><td colspan="5">Bought and kept <span class="dim">not resold within 7 days</span></td><td class="n">' + money(-num(tot.kept)) + '</td></tr>' +
      (num(tot.open) ? '<tr class="sub"><td colspan="5">Bought, not yet resold <span class="dim">inside the 7-day window</span></td><td class="n">' + money(-num(tot.open)) + '</td></tr>' : '');
    return '<section class="box"><h4>Trading breakdown <span class="tag">resale margin before tax and fuel, not in any total</span></h4><div class="tablewrap"><table>' +
      '<tr><th>Bought and resold</th><th></th><th class="n">Sold for</th><th class="n">Cost</th><th class="n">Margin</th><th class="n">Per agent</th></tr>' +
      rows + tr('total', 'All fleets', tot) + rest + '</table></div></section>';
  }

  // ---- footer ----
  function footer(s, w) {
    var notes = arr(s.notes), missing = arr(s.missing_agents);
    var h = '';
    if (notes.length) h += '<p>Notes</p><ul>' + notes.map(function (n) { return '<li>' + esc(n) + '</li>'; }).join('') + '</ul>';
    h += missing.length
      ? '<details><summary>' + plural(missing.length, 'agent') + ' seen before this week had no activity in it</summary><div class="agents">' +
        missing.map(esc).join(', ') + '</div></details>'
      : '<p>Every agent seen before this week was active in it.</p>';
    h += '<p>' + (s.unclassified ? plural(s.unclassified, 'event') + ' this week matched no rule and are left out of the totals.' : 'Every event this week was classified.') +
      (meta.unclassified ? ' Ledger total: ' + plural(meta.unclassified, 'unclassified event') + '.' : '') + '</p>';
    if (w && w.frozen) {
      var base = 'statements/' + w.id + (fileTag(factionInfo()) ? '-' + fileTag(factionInfo()) : '');
      h += '<p>Saved: <a href="' + esc(base) + '.html" target="_blank" rel="noopener">printable statement</a> · <a href="statements/' + esc(w.id) + '.json">all scopes as JSON</a></p>';
    }
    return '<footer>' + h + '</footer>';
  }

  // ---- page ----
  function render() {
    var s = data.st, p = data.prev || {}, w = weekInfo(), f = factionInfo();
    if (!s) return;
    var status = s.provisional
      ? '<span class="tag warn">provisional</span>'
      : '<span class="tag">saved</span>';
    var scopeName = !f || f.id === '' ? 'All factions' : (f.name ? f.tag + ' · ' + f.name : f.tag);
    $('body').innerHTML = '<div class="period">' + esc(scopeName) + ' · ' + (w ? esc(period(w)) : esc(s.from)) + ' ' + status + '</div>' +
      runRate() + tiles(s, p) +
      '<div class="grid"><div>' + operations(s) + contribution(s) + trading(s) + capitalAndCash(s) + '</div>' +
      '<div>' + donuts(s) + trend() + production(s) + memo(s) + '</div></div>' + footer(s, w);
    wireTrend();
  }

  function defaultWeek() {
    var weeks = arr(meta.weeks), today = new Date().toISOString().slice(0, 10);
    var done = weeks.filter(function (w) { return w.to <= today; })[0];
    return (done || weeks[0] || {}).id || '';
  }

  getJSON('api/meta').then(function (m) {
    meta = m;
    meta.weeks = arr(m.weeks);
    meta.factions = arr(m.factions);
    var u = new URLSearchParams(location.search);
    view.week = meta.weeks.some(function (w) { return w.id === u.get('week'); }) ? u.get('week') : defaultWeek();
    view.faction = meta.factions.some(function (f) { return f.id === u.get('faction'); }) ? u.get('faction') : '';
    view.mode = u.get('trend') === 'daily' ? 'daily' : 'weekly';
    drawHeader();
    if (!view.week) { showError(new Error('no weeks in the ledger yet')); return; }
    reload([loadStatement, loadRunRate], true);
  }).catch(showError);
})();
