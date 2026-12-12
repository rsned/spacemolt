/** Prefixes `path` with the Vite base ('/overmind/'), so API calls reach the
 * launcher's overmind module. Only /api/overmind/*, /api/catalog/* and the
 * stream use it; the old observer calls (/api/agents, /ws, ...) stay absolute. */
export function apiURL(path: string): string {
  return import.meta.env.BASE_URL + path.replace(/^\//, '');
}
