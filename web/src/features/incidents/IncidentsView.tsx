import { lazy, Suspense, useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CheckCircle2 } from 'lucide-react';
import { api } from '@/lib/api';
import { useSites } from '@/lib/hooks';
import { INCIDENT_STATES, SEVERITIES, severityRank } from '@/lib/health';
import { humanize } from '@/lib/format';
import { EmptyState, PageHeader, Panel, QueryView } from '@/components/common';
import { NativeSelect } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { IncidentTable } from './IncidentTable';

const IncidentDrawer = lazy(() => import('./IncidentDrawer'));

export default function IncidentsView() {
  const [scope, setScope] = useState<'open' | 'all'>('open');
  const [site, setSite] = useState('');
  const [severity, setSeverity] = useState('');
  const [stateFilter, setStateFilter] = useState('');
  const [selected, setSelected] = useState<number | null>(null);
  const { sites, siteName } = useSites();
  const q = useQuery({ queryKey: ['incidents', scope, site], queryFn: () => api.incidents(scope, site || undefined), refetchInterval: 30_000 });
  const ids = { site: useId(), sev: useId(), state: useId() };

  const filtered = useMemo(
    () =>
      (q.data ?? [])
        .filter((i) => (!severity || i.severity === severity) && (!stateFilter || i.state === stateFilter))
        .sort((a, b) => severityRank(a.severity) - severityRank(b.severity) || b.started_at.localeCompare(a.started_at)),
    [q.data, severity, stateFilter],
  );
  const filteredQuery = { isPending: q.isPending, isError: q.isError, error: q.error, refetch: q.refetch, data: q.data ? filtered : undefined };

  return (
    <div>
      <PageHeader title="Incidents" description="Detected faults, their lifecycle and response. List shows at most 500 incidents." />
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <Tabs value={scope} onValueChange={(v) => setScope(v as 'open' | 'all')}>
          <TabsList aria-label="Incident scope">
            <TabsTrigger value="open">Open</TabsTrigger>
            <TabsTrigger value="all">All</TabsTrigger>
          </TabsList>
        </Tabs>
        <div className="grid gap-1">
          <Label htmlFor={ids.site} className="text-xs">Site</Label>
          <NativeSelect id={ids.site} value={site} onChange={(e) => setSite(e.target.value)} className="w-48">
            <option value="">All sites</option>
            {sites.map((s) => (
              <option key={s.id} value={s.id}>{s.name || s.id}</option>
            ))}
          </NativeSelect>
        </div>
        <div className="grid gap-1">
          <Label htmlFor={ids.sev} className="text-xs">Severity</Label>
          <NativeSelect id={ids.sev} value={severity} onChange={(e) => setSeverity(e.target.value)} className="w-36">
            <option value="">Any</option>
            {SEVERITIES.map((s) => (
              <option key={s} value={s}>{humanize(s)}</option>
            ))}
          </NativeSelect>
        </div>
        <div className="grid gap-1">
          <Label htmlFor={ids.state} className="text-xs">State</Label>
          <NativeSelect id={ids.state} value={stateFilter} onChange={(e) => setStateFilter(e.target.value)} className="w-40">
            <option value="">Any</option>
            {INCIDENT_STATES.map((s) => (
              <option key={s} value={s}>{humanize(s)}</option>
            ))}
          </NativeSelect>
        </div>
      </div>
      <Panel title={q.data ? `${filtered.length} incident${filtered.length === 1 ? '' : 's'}` : 'Incidents'}>
        <QueryView
          query={filteredQuery}
          empty={<EmptyState title={scope === 'open' ? 'No open incidents' : 'No incidents match'} icon={<CheckCircle2 className="size-8 text-good" />} />}
        >
          {(rows) => <IncidentTable incidents={rows} siteName={siteName} onSelect={setSelected} />}
        </QueryView>
      </Panel>
      {selected !== null && (
        <Suspense fallback={null}>
          <IncidentDrawer id={selected} siteName={siteName} onClose={() => setSelected(null)} />
        </Suspense>
      )}
    </div>
  );
}
