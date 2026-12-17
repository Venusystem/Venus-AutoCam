import { useSyncExternalStore } from 'react';

/** Tiny hash router: "#/sites" → {portal:'company', view:'sites'}; "#/admin/companies" → admin portal. */
export type Route = { portal: 'company' | 'admin'; view: string };

export function parseHash(hash: string): Route {
  const parts = hash.replace(/^#\/?/, '').split('/').filter(Boolean);
  if (parts[0] === 'admin') return { portal: 'admin', view: parts[1] ?? '' };
  return { portal: 'company', view: parts[0] ?? '' };
}

export function routeHref(r: Route): string {
  return r.portal === 'admin' ? `#/admin/${r.view}` : `#/${r.view}`;
}

function subscribe(cb: () => void) {
  window.addEventListener('hashchange', cb);
  return () => window.removeEventListener('hashchange', cb);
}

export function useRoute(): Route {
  const hash = useSyncExternalStore(subscribe, () => window.location.hash, () => '');
  return parseHash(hash);
}

export function navigate(r: Route): void {
  const href = routeHref(r);
  if (window.location.hash !== href) window.location.hash = href;
}
