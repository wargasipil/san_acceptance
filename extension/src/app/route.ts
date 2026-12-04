import { useEffect, useState } from 'react';

// Routing inside the full page by URL hash, so a reload or a link from the
// side panel (app.html#/p/3/runs/42) lands on the same screen.
//
//   #/                         All projects
//   #/p/<id>                   a project's Scenarios tab
//   #/p/<id>/runs              its Runs tab
//   #/p/<id>/runs/<run>        a run's page (live while it runs)
//   #/p/<id>/settings          its Settings tab
//   #/p/<id>/s/<scenario>      a scenario's page

export type Tab = 'scenarios' | 'runs' | 'settings';

export type Route =
  | { name: 'home' }
  | { name: 'project'; projectId: bigint; tab: Tab }
  | { name: 'run'; projectId: bigint; runId: bigint }
  | { name: 'scenario'; projectId: bigint; scenarioId: string };

function num(s: string | undefined): bigint | undefined {
  return s && /^\d+$/.test(s) ? BigInt(s) : undefined;
}

export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean).map(decodeURIComponent);
  if (parts[0] !== 'p') return { name: 'home' };
  const projectId = num(parts[1]);
  if (projectId === undefined) return { name: 'home' };
  if (parts[2] === 'runs') {
    const runId = num(parts[3]);
    if (runId !== undefined) return { name: 'run', projectId, runId };
    return { name: 'project', projectId, tab: 'runs' };
  }
  if (parts[2] === 'settings') return { name: 'project', projectId, tab: 'settings' };
  if (parts[2] === 's' && parts[3]) return { name: 'scenario', projectId, scenarioId: parts[3] };
  return { name: 'project', projectId, tab: 'scenarios' };
}

export const href = {
  home: () => '#/',
  project: (id: bigint, tab: Tab = 'scenarios') => (tab === 'scenarios' ? `#/p/${id}` : `#/p/${id}/${tab}`),
  run: (id: bigint, runId: bigint) => `#/p/${id}/runs/${runId}`,
  scenario: (id: bigint, scenarioId: string) => `#/p/${id}/s/${encodeURIComponent(scenarioId)}`,
};

export function go(to: string) {
  if (location.hash !== to) location.hash = to;
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseRoute(location.hash));
  useEffect(() => {
    const on = () => setRoute(parseRoute(location.hash));
    window.addEventListener('hashchange', on);
    return () => window.removeEventListener('hashchange', on);
  }, []);
  return route;
}
