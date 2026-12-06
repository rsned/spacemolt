import { Fragment, useEffect, useMemo, useState } from 'react';
import { FLEETS } from '../../lib/useFleetStream';
import { useRoster, type RosterRow } from '../../lib/useRoster';

/** Fixed display order for the unlock pips; key -> single-glyph label. */
const UNLOCKS: Array<[string, string]> = [
  ['freight', 'F'],
  ['haul', 'H'],
  ['mission_delivery', 'D'],
  ['smuggling', 'S'],
  ['stronghold_access', 'St'],
];

type SortKey = 'agent' | 'role' | 'credits' | 'ship' | 'hull' | 'fuel' | 'cargo';

function Bar({ value, max, color }: { value: number; max: number; color: string }) {
  const pct = max > 0 ? Math.max(0, Math.min(100, (value / max) * 100)) : 0;
  return (
    <span className="inline-block w-14 h-1.5 bg-[#2a2618] rounded-sm align-middle mr-1.5">
      <span className="block h-full rounded-sm" style={{ width: `${pct}%`, background: color }} />
    </span>
  );
}

function barColor(cur: number, max: number): string {
  const pct = max > 0 ? cur / max : 0;
  if (pct < 0.25) return '#dc2626';
  if (pct < 0.6) return '#d4a017';
  return '#34d399';
}

function captureAge(iso: string): string {
  if (!iso) return 'never';
  const ms = Date.now() - new Date(iso).getTime();
  if (!Number.isFinite(ms)) return '?';
  const m = Math.floor(ms / 60000);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

function UnlockPips({ row }: { row: RosterRow }) {
  return (
    <span className="flex gap-1">
      {UNLOCKS.map(([key, label]) => {
        const c = row.capabilities[key];
        const title = c
          ? `${key}: ${c.eligible ? 'eligible' : `blocked${c.reason ? ` — ${c.reason}` : ''}`}`
          : `${key}: not evaluated`;
        const cls = !c
          ? 'border-[#2a2618] text-[#5a5545]'
          : c.eligible
            ? 'border-[#d4a017] text-[#d4a017] bg-[#d4a017]/10'
            : 'border-red-800 text-red-700';
        return (
          <span key={key} title={title}
            className={`inline-flex items-center justify-center w-5 h-4 text-[12px] uppercase tracking-wider border rounded-sm ${cls}`}>
            {label}
          </span>
        );
      })}
    </span>
  );
}

/** Section key for agents the fleets do not list. Sorts after every fleet. */
const NO_FLEET = '(no fleet)';
const EXPANDED_KEY = 'overmind.roster.expanded';
const LOW = 0.25;

function loadExpanded(): Set<string> {
  try {
    const raw = localStorage.getItem(EXPANDED_KEY);
    const list: unknown = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(list) ? list.filter((x): x is string => typeof x === 'string') : []);
  } catch {
    return new Set();
  }
}

interface FleetGroup {
  fleet: string;
  rows: RosterRow[];
  credits: number;
  lowFuel: number;
  lowHull: number;
  stale: number;
}

/** Splits already-sorted rows into fleet sections, keeping row order inside each. */
function groupByFleet(rows: RosterRow[]): FleetGroup[] {
  const groups = new Map<string, FleetGroup>();
  for (const r of rows) {
    const fleet = r.fleet || NO_FLEET;
    let g = groups.get(fleet);
    if (!g) {
      g = { fleet, rows: [], credits: 0, lowFuel: 0, lowHull: 0, stale: 0 };
      groups.set(fleet, g);
    }
    g.rows.push(r);
    g.credits += r.credits;
    if (r.stale) {
      g.stale++; // an old capture's fuel and hull are not worth flagging
    } else if (r.ship) {
      if (r.ship.fuel_max > 0 && r.ship.fuel_current / r.ship.fuel_max < LOW) g.lowFuel++;
      if (r.ship.hull_max > 0 && r.ship.hull_current / r.ship.hull_max < LOW) g.lowHull++;
    }
  }
  return [...groups.values()].sort((a, b) => {
    if ((a.fleet === NO_FLEET) !== (b.fleet === NO_FLEET)) return a.fleet === NO_FLEET ? 1 : -1;
    return a.fleet < b.fleet ? -1 : 1;
  });
}

function compactCredits(n: number): string {
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e3) return `${Math.round(n / 1e3)}k`;
  return `${Math.round(n)}`;
}

const COLUMNS = 9;

export function RosterTable({ onSelect }: { onSelect: (agentId: string) => void }) {
  const { data, error, loading } = useRoster();
  const [query, setQuery] = useState('');
  const [showStale, setShowStale] = useState(true);
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: 'agent', desc: false });
  const [expanded, setExpanded] = useState<Set<string>>(loadExpanded);

  useEffect(() => {
    try {
      localStorage.setItem(EXPANDED_KEY, JSON.stringify([...expanded]));
    } catch {
      // Private window or blocked storage: the sections still work, they just reset on reload.
    }
  }, [expanded]);

  const rows = useMemo(() => {
    if (!data) return [];
    const q = query.trim().toLowerCase();
    const filtered = data.filter((r) => {
      if (!showStale && r.stale) return false;
      if (!q) return true;
      return (r.agent_id + ' ' + r.username + ' ' + (r.fleet ?? '') + ' ' + (r.role ?? '') + ' ' + (r.ship?.class_name ?? ''))
        .toLowerCase().includes(q);
    });
    const dir = sort.desc ? -1 : 1;
    // Percent-style columns return [fraction, capacity]: the fill level sorts
    // first, and among equal fills (a fleet of full tanks) the bigger tank
    // ranks higher instead of falling straight through to the name tiebreak.
    const val = (r: RosterRow): Array<string | number> => {
      switch (sort.key) {
        case 'role': return [r.role || '~']; // no role sorts last
        case 'credits': return [r.credits];
        case 'ship': return [r.ship?.class_name ?? '~'];
        case 'hull': return r.ship && r.ship.hull_max > 0
          ? [r.ship.hull_current / r.ship.hull_max, r.ship.hull_max] : [-1, 0];
        case 'fuel': return r.ship && r.ship.fuel_max > 0
          ? [r.ship.fuel_current / r.ship.fuel_max, r.ship.fuel_max] : [-1, 0];
        case 'cargo': return [r.ship?.cargo_used ?? -1, r.ship?.cargo_capacity ?? 0];
        default: return [r.agent_id || r.username];
      }
    };
    return filtered.sort((a, b) => {
      const av = val(a); const bv = val(b);
      for (let i = 0; i < av.length; i++) {
        if (av[i] < bv[i]) return -dir;
        if (av[i] > bv[i]) return dir;
      }
      return a.agent_id < b.agent_id ? -1 : 1;
    });
  }, [data, query, showStale, sort]);

  const groups = useMemo(() => groupByFleet(rows), [rows]);
  // A filter is a search: every section with a match opens, the rest are gone.
  const filtering = query.trim() !== '';
  const isOpen = (fleet: string) => filtering || expanded.has(fleet);
  const toggle = (fleet: string) => setExpanded((prev) => {
    const next = new Set(prev);
    if (!next.delete(fleet)) next.add(fleet);
    return next;
  });

  const header = (key: SortKey, label: string, extra = '') => (
    <th
      className={`px-2 py-1.5 text-left text-[13px] uppercase tracking-widest text-[#8a8570] cursor-pointer select-none hover:text-[#d8d3c0] ${extra}`}
      onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : false }))}
    >
      {label}{sort.key === key ? (sort.desc ? ' ▾' : ' ▴') : ''}
    </th>
  );

  if (loading) return <div className="p-6 text-sm text-[#8a8570]">Reading the ledger…</div>;
  if (error) return <div className="p-6 text-sm text-red-600">Roster failed to load: {error}</div>;
  if (!data?.length) {
    return <div className="p-6 text-sm text-[#8a8570]">No agents captured yet — the asset ledger fills in as fleets run.</div>;
  }

  const staleCount = data.filter((r) => r.stale).length;

  return (
    <div className="h-full flex flex-col">
      <div className="flex items-center gap-3 px-3 py-1.5 border-b border-[#2a2618]">
        <input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Filter by agent, fleet, role, or hull"
          className="bg-[#11100c] border border-[#2a2618] rounded-sm px-2 py-1 text-sm w-64
            placeholder:text-[#5a5545] focus:outline-none focus:border-[#d4a017]"
        />
        <label className="flex items-center gap-1.5 text-[13px] uppercase tracking-widest text-[#8a8570] cursor-pointer">
          <input type="checkbox" checked={showStale} onChange={(e) => setShowStale(e.target.checked)} />
          stale ({staleCount})
        </label>
        <button type="button" disabled={filtering}
          onClick={() => setExpanded(new Set(groups.map((g) => g.fleet)))}
          className="text-[13px] uppercase tracking-widest text-[#8a8570] hover:text-[#d8d3c0] disabled:opacity-40 disabled:hover:text-[#8a8570]">
          expand all
        </button>
        <button type="button" disabled={filtering}
          onClick={() => setExpanded(new Set())}
          className="text-[13px] uppercase tracking-widest text-[#8a8570] hover:text-[#d8d3c0] disabled:opacity-40 disabled:hover:text-[#8a8570]">
          collapse all
        </button>
        <span className="ml-auto text-[13px] uppercase tracking-widest text-[#8a8570]">
          {rows.length} of {data.length} agents · {groups.length} fleets
        </span>
      </div>
      <div className="flex-1 overflow-auto">
        <table className="w-full text-sm border-collapse">
          <thead className="sticky top-0 bg-[#0a0a08] z-10">
            <tr className="border-b border-[#2a2618]">
              {header('agent', 'agent')}
              {header('role', 'role')}
              {header('credits', 'credits', 'text-right')}
              {header('ship', 'ship')}
              {header('hull', 'hull')}
              {header('fuel', 'fuel')}
              {header('cargo', 'cargo')}
              <th className="px-2 py-1.5 text-left text-[13px] uppercase tracking-widest text-[#8a8570]">unlocks</th>
              <th className="px-2 py-1.5 text-right text-[13px] uppercase tracking-widest text-[#8a8570]">captured</th>
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => {
              const color = FLEETS[g.fleet] ?? (g.fleet === NO_FLEET ? '#8a8570' : '#d8d3c0');
              const open = isOpen(g.fleet);
              const flags = [
                g.lowFuel ? `${g.lowFuel} low fuel` : '',
                g.lowHull ? `${g.lowHull} low hull` : '',
                g.stale ? `${g.stale} stale` : '',
              ].filter(Boolean);
              return (
                <Fragment key={g.fleet}>
                  <tr className="border-b border-[#2a2618] bg-[#11100c]">
                    <td colSpan={COLUMNS} className="p-0">
                      <button type="button" aria-expanded={open} disabled={filtering}
                        onClick={() => toggle(g.fleet)}
                        className="w-full flex items-baseline gap-4 px-2 py-1.5 text-left hover:bg-[#1a1812] disabled:cursor-default">
                        <span className="w-3 text-[#8a8570]">{open ? '▾' : '▸'}</span>
                        <span className="w-36 font-bold uppercase tracking-widest truncate" style={{ color }}>{g.fleet}</span>
                        <span className="w-24 text-[#8a8570] tabular-nums">{g.rows.length} agent{g.rows.length === 1 ? '' : 's'}</span>
                        <span className="w-24 text-right tabular-nums">{compactCredits(g.credits)} cr</span>
                        {flags.length > 0
                          ? <span className="text-[#d4a017]">⚠ {flags.join(' · ')}</span>
                          : <span className="text-[#5a5545]">✓</span>}
                      </button>
                    </td>
                  </tr>
                  {open && g.rows.map((r) => (
                    <tr key={r.player_id}
                      onClick={() => onSelect(r.agent_id || r.player_id)}
                      className={`border-b border-[#1a1812] cursor-pointer hover:bg-[#11100c] ${r.stale ? 'opacity-40' : ''}`}>
                      <td className="pl-9 pr-2 py-1 font-bold whitespace-nowrap" style={{ color }}>
                        {r.agent_id || r.username}
                      </td>
                      <td className="px-2 py-1 whitespace-nowrap text-[#8a8570]">{r.role || '—'}</td>
                      <td className="px-2 py-1 text-right tabular-nums">{Math.round(r.credits).toLocaleString()}</td>
                      <td className="px-2 py-1 whitespace-nowrap text-[#8a8570]">{r.ship?.class_name ?? '—'}</td>
                      <td className="px-2 py-1 whitespace-nowrap tabular-nums">
                        {r.ship && r.ship.hull_max > 0 && <>
                          <Bar value={r.ship.hull_current} max={r.ship.hull_max} color={barColor(r.ship.hull_current, r.ship.hull_max)} />
                          {r.ship.hull_current}/{r.ship.hull_max}
                        </>}
                      </td>
                      <td className="px-2 py-1 whitespace-nowrap tabular-nums">
                        {r.ship && r.ship.fuel_max > 0 && <>
                          <Bar value={r.ship.fuel_current} max={r.ship.fuel_max} color={barColor(r.ship.fuel_current, r.ship.fuel_max)} />
                          {r.ship.fuel_current}/{r.ship.fuel_max}
                        </>}
                      </td>
                      <td className="px-2 py-1 whitespace-nowrap tabular-nums">
                        {r.ship ? `${r.ship.cargo_used}${r.ship.cargo_capacity ? `/${r.ship.cargo_capacity}` : ''}` : ''}
                      </td>
                      <td className="px-2 py-1"><UnlockPips row={r} /></td>
                      <td className="px-2 py-1 text-right text-[#8a8570] tabular-nums">{captureAge(r.captured_at)}</td>
                    </tr>
                  ))}
                </Fragment>
              );
            })}
            {groups.length === 0 && (
              <tr><td colSpan={COLUMNS} className="px-2 py-6 text-center text-[#8a8570]">No agents match.</td></tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
