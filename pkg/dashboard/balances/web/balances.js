(() => {
  const $ = (id) => document.getElementById(id);
  const body = $("body"), filter = $("filter"), daysSel = $("days");
  let data = null;
  const open = new Set();

  try { const d = localStorage.getItem("balances.days"); if (d) daysSel.value = d; } catch (_) {}

  const fmt = (n) => {
    const a = Math.abs(n), s = n < 0 ? "−" : "";
    if (a >= 1e6) return s + (a / 1e6).toFixed(a >= 1e8 ? 0 : 1) + "M";
    if (a >= 1e3) return s + (a / 1e3).toFixed(a >= 1e5 ? 0 : 1) + "k";
    return s + Math.round(a);
  };
  const signed = (n) => (n > 0 ? "+" : "") + fmt(n);
  const cls = (n) => (n > 0 ? "up" : n < 0 ? "down" : "flat");
  const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

  function stats(bals) {
    const pts = bals.map((v, i) => [i, v]).filter(([, v]) => v !== null);
    if (!pts.length) return null;
    const vals = pts.map(([, v]) => v);
    const first = vals[0], last = vals[vals.length - 1];
    return { pts, first, last, change: last - first, lo: Math.min(...vals), hi: Math.max(...vals) };
  }

  // A gap (no snapshot that day) breaks the line rather than dropping to zero.
  function spark(bals, st, n) {
    const W = 160, H = 28, P = 2;
    const span = st.hi - st.lo || 1;
    const x = (i) => P + (n > 1 ? (i * (W - 2 * P)) / (n - 1) : (W - 2 * P) / 2);
    const y = (v) => H - P - ((v - st.lo) * (H - 2 * P)) / span;
    let d = "", prev = -2;
    for (const [i, v] of st.pts) {
      d += (i === prev + 1 ? "L" : "M") + x(i).toFixed(1) + " " + y(v).toFixed(1) + " ";
      prev = i;
    }
    if (st.pts.length === 1) d += "h1";
    return `<svg class="spark" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="balance trend"><path class="${cls(st.change)}" d="${d}"/></svg>`;
  }

  function render() {
    if (!data) return;
    const q = filter.value.trim().toLowerCase();
    const n = data.dates.length;
    const fleets = new Map();
    for (const a of data.agents) {
      const st = stats(a.balances);
      if (!st) continue;
      if (q && !a.agent.toLowerCase().includes(q) && !a.fleet.toLowerCase().includes(q)) continue;
      if (!fleets.has(a.fleet)) fleets.set(a.fleet, []);
      fleets.get(a.fleet).push({ a, st });
    }
    if (!fleets.size) { body.innerHTML = `<div class="note">no agents match</div>`; return; }
    const groups = [...fleets].map(([fleet, rows]) => ({
      fleet, rows: rows.sort((p, r) => p.st.change - r.st.change),
      total: rows.reduce((s, r) => s + r.st.last, 0),
      change: rows.reduce((s, r) => s + r.st.change, 0),
    })).sort((p, r) => r.total - p.total);
    body.innerHTML = groups.map((g) => `
      <details data-fleet="${esc(g.fleet)}" ${open.has(g.fleet) || q ? "open" : ""}>
        <summary><span class="lbl">${esc(g.fleet)} <span class="range">${g.rows.length} agents</span></span>
          <span class="num">total ${fmt(g.total)}</span><span class="num ${cls(g.change)}">${signed(g.change)}</span></summary>
        ${g.rows.map(({ a, st }) => `
          <div class="row"><span>${esc(a.agent)}</span>${spark(a.balances, st, n)}
            <span class="num bal">${fmt(st.last)}</span><span class="num ${cls(st.change)}">${signed(st.change)}</span>
            <span class="range">${fmt(st.lo)} – ${fmt(st.hi)}</span></div>`).join("")}
      </details>`).join("");
    for (const d of body.querySelectorAll("details")) {
      d.addEventListener("toggle", () => { d.open ? open.add(d.dataset.fleet) : open.delete(d.dataset.fleet); });
    }
  }

  async function load() {
    try {
      const r = await fetch(`api/balances?days=${daysSel.value}`);
      if (!r.ok) throw new Error(await r.text());
      data = await r.json();
      data.agents = data.agents || [];
      const d = data.dates;
      $("asof").textContent = d.length ? `${d[0]} → ${d[d.length - 1]} (UTC)` : "";
      render();
    } catch (e) {
      body.innerHTML = `<div class="note err">${esc(String(e.message || e))}</div>`;
    }
  }

  filter.addEventListener("input", render);
  daysSel.addEventListener("change", () => {
    try { localStorage.setItem("balances.days", daysSel.value); } catch (_) {}
    load();
  });
  load();
})();
