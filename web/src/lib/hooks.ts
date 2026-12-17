import { useCallback, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from './api';
import { can } from './permissions';
import { useSession } from './session';
import type { Site } from './types';

/** Sites for labels/filters. Only queried with sites.view; otherwise ids are shown. */
export function useSites() {
  const me = useSession();
  const enabled = can(me, 'sites.view');
  const q = useQuery({ queryKey: ['sites'], queryFn: api.sites, enabled });
  const sites: Site[] = useMemo(() => q.data ?? [], [q.data]);
  const names = useMemo(() => new Map(sites.map((s) => [s.id, s.name || s.id])), [sites]);
  const siteName = useCallback((id: string | null | undefined) => (id ? (names.get(id) ?? id) : '—'), [names]);
  return { sites, siteName, query: q };
}
