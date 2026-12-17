import { lazy, Suspense, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  AlertOctagon,
  AlertTriangle,
  Camera,
  CheckCircle2,
  Database,
  HardDrive,
  HelpCircle,
  MapPin,
  Server,
  ServerOff,
  Video,
  WifiOff,
} from 'lucide-react';
import { api } from '@/lib/api';
import { formatDateTime, formatPercent, formatRelative, humanize } from '@/lib/format';
import { isOpenIncident } from '@/lib/health';
import type { Dashboard } from '@/lib/types';
import { EmptyState, ErrorState, Kpi, PageHeader, Panel, TableSkeleton, ToneDot } from '@/components/common';
import { CountBarChart, PercentLineChart } from '@/components/charts';
import { Badge } from '@/components/ui/badge';
import { Skeleton } from '@/components/ui/skeleton';
import { IncidentTable } from '@/features/incidents/IncidentTable';

const IncidentDrawer = lazy(() => import('@/features/incidents/IncidentDrawer'));

export const DASHBOARD_POLL_MS = 15_000;

function availability(d: Dashboard): number | null {
  const s = d.summary;
  return s.sites_total > 0 ? (s.sites_reachable / s.sites_total) * 100 : null;
}

export function DashboardView() {
  const q = useQuery({ queryKey: ['dashboard'], queryFn: api.dashboard, refetchInterval: DASHBOARD_POLL_MS });
  const [incidentId, setIncidentId] = useState<number | null>(null);
  const d = q.data;
  const loading = q.isPending;
  const s = d?.summary;

  const siteNames = useMemo(() => new Map((d?.sites ?? []).map((x) => [x.id, x.name || x.id])), [d?.sites]);
  const siteName = (id: string) => siteNames.get(id) ?? id;
  const active = useMemo(() => (d?.incidents ?? []).filter((i) => isOpenIncident(i.state)), [d?.incidents]);
  const trendAvail = useMemo(() => (d?.trend ?? []).map((t) => ({ label: t.day, value: t.availability_pct })), [d?.trend]);
  const trendInc = useMemo(() => (d?.trend ?? []).map((t) => ({ label: t.day, value: t.incidents_opened })), [d?.trend]);
  const hasTrend = trendAvail.some((p) => p.value !== null) || trendInc.some((p) => (p.value ?? 0) > 0);

  return (
    <div className="grid gap-4">
      <PageHeader
        title="Dashboard"
        description={
          q.isError && d ? (
            <span className="text-warn">Live refresh failed — showing data from {formatDateTime(new Date(q.dataUpdatedAt).toISOString())}</span>
          ) : d ? (
            <span>Live · refreshes every 15 seconds · updated {formatRelative(new Date(q.dataUpdatedAt).toISOString())}</span>
          ) : (
            'Live health overview'
          )
        }
      />
      {q.isError && !d && <ErrorState error={q.error} onRetry={() => void q.refetch()} />}

      {(loading || s) && (
        <section aria-label="Key indicators" className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
          <Kpi loading={loading} label="Total cameras" value={s?.cameras_total} icon={<Camera />} />
          <Kpi loading={loading} label="Healthy" value={s?.cameras_healthy} tone="good" icon={<CheckCircle2 />} />
          <Kpi loading={loading} label="Offline" value={s?.cameras_offline} tone={s?.cameras_offline ? 'bad' : undefined} icon={<WifiOff />} hint="Fault" />
          <Kpi loading={loading} label="Degraded" value={s?.cameras_degraded} tone={s?.cameras_degraded ? 'warn' : undefined} icon={<AlertOctagon />} hint="Fault" />
          <Kpi
            loading={loading}
            label="Unverified"
            value={s?.cameras_unverified}
            tone="unknown"
            icon={<HelpCircle />}
            hint="Not a fault — cannot be verified"
          />
          <Kpi loading={loading} label="Active incidents" value={s?.active_incidents} tone={s?.active_incidents ? 'bad' : undefined} icon={<AlertTriangle />} />
          <Kpi loading={loading} label="NVRs online" value={s?.nvrs_online} tone="good" icon={<Server />} />
          <Kpi loading={loading} label="NVRs offline" value={s?.nvrs_offline} tone={s?.nvrs_offline ? 'bad' : undefined} icon={<ServerOff />} />
          <Kpi
            loading={loading}
            label="Site availability"
            value={d ? formatPercent(availability(d)) : undefined}
            icon={<MapPin />}
            hint={s ? `${s.sites_reachable} of ${s.sites_total} sites reachable` : undefined}
          />
          <Kpi loading={loading} label="Recording faults" value={s?.recording_faults} tone={s?.recording_faults ? 'bad' : undefined} icon={<Video />} />
          <Kpi loading={loading} label="Storage faults" value={s?.storage_faults} tone={s?.storage_faults ? 'bad' : undefined} icon={<HardDrive />} />
          <Kpi loading={loading} label="Sites" value={s?.sites_total} icon={<Database />} />
        </section>
      )}

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel title="Camera availability — last 30 days">
          <div className="p-3">
            {loading ? (
              <Skeleton className="h-48 w-full" />
            ) : !hasTrend ? (
              <EmptyState title="No trend data yet">History appears once agents have reported for at least a day.</EmptyState>
            ) : (
              <PercentLineChart title="Daily camera availability, percent, last 30 days" points={trendAvail} />
            )}
          </div>
        </Panel>
        <Panel title="Incidents opened per day">
          <div className="p-3">
            {loading ? (
              <Skeleton className="h-48 w-full" />
            ) : !hasTrend ? (
              <EmptyState title="No trend data yet" />
            ) : (
              <CountBarChart title="Incidents opened per day, last 30 days" points={trendInc} />
            )}
          </div>
        </Panel>
      </div>

      <div className="grid gap-4 lg:grid-cols-3">
        <Panel title="Site health" className="lg:col-span-1">
          {loading ? (
            <TableSkeleton rows={4} cols={2} />
          ) : !d?.sites.length ? (
            <EmptyState title="No sites yet">Create a site and enroll an agent to start monitoring.</EmptyState>
          ) : (
            <ul className="divide-y">
              {[...d.sites]
                .sort((a, b) => Number(a.reachable) - Number(b.reachable) || a.name.localeCompare(b.name))
                .map((site) => (
                  <li key={site.id} className="flex items-center gap-3 px-4 py-2.5">
                    <ToneDot tone={site.agents === 0 ? 'unknown' : site.reachable ? 'good' : 'bad'} />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-sm font-medium">{site.name || site.id}</p>
                      <p className="text-xs text-muted-foreground">
                        {site.agents} agent{site.agents === 1 ? '' : 's'} · last seen {formatRelative(site.last_seen)}
                      </p>
                    </div>
                    {site.agents === 0 ? (
                      <Badge tone="unknown">No agent</Badge>
                    ) : site.reachable ? (
                      <Badge tone="good">Reachable</Badge>
                    ) : (
                      <Badge tone="bad">Unreachable</Badge>
                    )}
                  </li>
                ))}
            </ul>
          )}
        </Panel>
        <Panel title={`Active incidents${d ? ` (${active.length})` : ''}`} className="lg:col-span-2" actions={<a className="text-xs text-primary hover:underline" href="#/incidents">All incidents</a>}>
          {loading ? (
            <TableSkeleton rows={4} cols={5} />
          ) : !active.length ? (
            <EmptyState title="No active incidents" icon={<CheckCircle2 className="size-8 text-good" />} />
          ) : (
            <IncidentTable incidents={active} siteName={siteName} onSelect={setIncidentId} compact />
          )}
        </Panel>
      </div>

      <Panel title="Latest notifications" actions={<a className="text-xs text-primary hover:underline" href="#/notifications">History</a>}>
        {loading ? (
          <TableSkeleton rows={3} cols={4} />
        ) : !d?.notifications.length ? (
          <EmptyState title="No notifications sent yet" />
        ) : (
          <ul className="divide-y">
            {d.notifications.map((n) => (
              <li key={n.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2 text-sm">
                <Badge tone="neutral">{n.channel}</Badge>
                <span className="min-w-0 flex-1 truncate">
                  {humanize(n.event)}{n.incident_id ? ` · incident #${n.incident_id}` : ''} → <span className="text-muted-foreground">{n.address}</span>
                </span>
                <Badge tone={n.delivered_at ? 'good' : n.status === 'failed' ? 'bad' : 'neutral'}>{humanize(n.status)}</Badge>
                <span className="text-xs text-muted-foreground" title={formatDateTime(n.created_at)}>
                  {formatRelative(n.created_at)}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Panel>

      {incidentId !== null && (
        <Suspense fallback={null}>
          <IncidentDrawer id={incidentId} siteName={siteName} onClose={() => setIncidentId(null)} />
        </Suspense>
      )}
    </div>
  );
}
