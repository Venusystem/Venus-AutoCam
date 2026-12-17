import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Camera, HardDrive, Search } from 'lucide-react';
import { api } from '@/lib/api';
import { useSites } from '@/lib/hooks';
import { HEALTH_META, HEALTH_ORDER, checkMeta, countByHealth, sortDevicesByHealth } from '@/lib/health';
import { formatRelative } from '@/lib/format';
import type { Device, Health } from '@/lib/types';
import { cn } from '@/lib/utils';
import { EmptyState, HealthBadge, PageHeader, Panel, QueryView } from '@/components/common';
import { Input, NativeSelect } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';
import { DeviceDrawer } from './DeviceDrawer';

function lastCheck(d: Device): string | null {
  return d.checks.reduce<string | null>((acc, c) => (!acc || c.at > acc ? c.at : acc), null);
}

function CheckSummary({ d }: { d: Device }) {
  const fails = d.checks.filter((c) => checkMeta(c.status).fault).length;
  const unknown = d.checks.filter((c) => checkMeta(c.status).tone === 'unknown').length;
  const pass = d.checks.length - fails - unknown;
  return (
    <span className="text-xs tabular-nums text-muted-foreground">
      <span className="text-good">{pass} pass</span>
      {fails > 0 && <span className="font-semibold text-bad"> · {fails} fault</span>}
      {unknown > 0 && <span> · {unknown} unverified</span>}
    </span>
  );
}

export default function DevicesView() {
  const q = useQuery({ queryKey: ['devices'], queryFn: api.devices, refetchInterval: 30_000 });
  const { sites, siteName } = useSites();
  const [site, setSite] = useState('');
  const [kind, setKind] = useState('');
  const [health, setHealth] = useState<Health | ''>('');
  const [search, setSearch] = useState('');
  const [selected, setSelected] = useState<string | null>(null);
  const ids = { site: useId(), kind: useId(), health: useId(), search: useId() };

  const all = useMemo(() => q.data ?? [], [q.data]);
  const scoped = useMemo(() => all.filter((d) => (!site || d.site_id === site) && (!kind || d.kind === kind)), [all, site, kind]);
  const counts = useMemo(() => countByHealth(scoped), [scoped]);
  const rows = useMemo(() => {
    const s = search.trim().toLowerCase();
    return sortDevicesByHealth(
      scoped.filter((d) => (!health || d.health === health) && (!s || `${d.name} ${d.device_id}`.toLowerCase().includes(s))),
    );
  }, [scoped, health, search]);
  const key = (d: Device) => `${d.agent_id}/${d.device_id}`;
  const current = all.find((d) => key(d) === selected) ?? null;
  const parentName = (d: Device) => all.find((p) => p.agent_id === d.agent_id && p.device_id === d.parent_id)?.name ?? null;

  return (
    <div>
      <PageHeader title="Devices" description="Cameras and NVRs reported by your site agents." />

      <div className="mb-3 flex flex-wrap gap-2" role="group" aria-label="Filter by health">
        {HEALTH_ORDER.map((h) => (
          <button
            key={h}
            type="button"
            aria-pressed={health === h}
            onClick={() => setHealth(health === h ? '' : h)}
            className={cn(
              'rounded-full ring-offset-2 ring-offset-background cursor-pointer',
              health === h && 'ring-2 ring-ring',
            )}
            title={HEALTH_META[h].description}
          >
            <HealthBadge health={h} className="py-1" />
            <span className="sr-only">: </span>
            <span className="ml-1 text-xs font-semibold tabular-nums">{q.data ? counts[h] : '–'}</span>
          </button>
        ))}
      </div>
      <p className="mb-3 text-xs text-muted-foreground">
        <span className="font-medium text-bad">Offline</span> and <span className="font-medium text-warn">Degraded</span> are
        faults. Dashed badges (<span className="font-medium">Unverified</span>, <span className="font-medium">Parent unavailable</span>)
        mean the state could not be observed or is not supported — they are not faults.
      </p>

      <div className="mb-3 flex flex-wrap items-end gap-3">
        <div className="grid gap-1">
          <Label htmlFor={ids.search} className="text-xs">Search</Label>
          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 size-4 text-muted-foreground" aria-hidden="true" />
            <Input id={ids.search} value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Name or ID" className="w-56 pl-8" />
          </div>
        </div>
        <div className="grid gap-1">
          <Label htmlFor={ids.site} className="text-xs">Site</Label>
          <NativeSelect id={ids.site} value={site} onChange={(e) => setSite(e.target.value)} className="w-48">
            <option value="">All sites</option>
            {(sites.length ? sites.map((s) => s.id) : [...new Set(all.map((d) => d.site_id))]).map((id) => (
              <option key={id} value={id}>{siteName(id)}</option>
            ))}
          </NativeSelect>
        </div>
        <div className="grid gap-1">
          <Label htmlFor={ids.kind} className="text-xs">Type</Label>
          <NativeSelect id={ids.kind} value={kind} onChange={(e) => setKind(e.target.value)} className="w-32">
            <option value="">All</option>
            <option value="camera">Cameras</option>
            <option value="nvr">NVRs</option>
          </NativeSelect>
        </div>
        <div className="grid gap-1">
          <Label htmlFor={ids.health} className="text-xs">Health</Label>
          <NativeSelect id={ids.health} value={health} onChange={(e) => setHealth(e.target.value as Health | '')} className="w-44">
            <option value="">Any</option>
            {HEALTH_ORDER.map((h) => (
              <option key={h} value={h}>{HEALTH_META[h].label}</option>
            ))}
          </NativeSelect>
        </div>
      </div>

      <Panel title={q.data ? `${rows.length} of ${all.length} devices` : 'Devices'}>
        <QueryView
          query={{ isPending: q.isPending, isError: q.isError, error: q.error, refetch: q.refetch, data: q.data ? rows : undefined }}
          empty={
            <EmptyState title={all.length ? 'No devices match these filters' : 'No devices reported yet'}>
              {!all.length && 'Devices appear after an enrolled agent reports its first checks.'}
            </EmptyState>
          }
        >
          {(list) => (
            <Table>
              <THead>
                <TR>
                  <TH>Device</TH>
                  <TH>Type</TH>
                  <TH>Site</TH>
                  <TH>Health</TH>
                  <TH>Checks</TH>
                  <TH>Last change</TH>
                </TR>
              </THead>
              <TBody>
                {list.map((d) => (
                  <TR key={key(d)} className={cn(HEALTH_META[d.health]?.fault && 'bg-bad/[0.03]')}>
                    <TD>
                      <button type="button" className="font-medium text-primary hover:underline cursor-pointer" onClick={() => setSelected(key(d))}>
                        {d.name}
                      </button>
                      <span className="block font-mono text-[11px] text-muted-foreground">{d.device_id}</span>
                    </TD>
                    <TD>
                      <span className="inline-flex items-center gap-1 text-xs uppercase">
                        {d.kind === 'nvr' ? <HardDrive className="size-3.5" aria-hidden="true" /> : <Camera className="size-3.5" aria-hidden="true" />}
                        {d.kind}
                      </span>
                    </TD>
                    <TD className="whitespace-nowrap">{siteName(d.site_id)}</TD>
                    <TD>
                      <HealthBadge health={d.health} />
                    </TD>
                    <TD>
                      <CheckSummary d={d} />
                    </TD>
                    <TD className="whitespace-nowrap text-xs text-muted-foreground">{formatRelative(lastCheck(d))}</TD>
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </QueryView>
      </Panel>
      <DeviceDrawer device={current} siteName={siteName} parentName={parentName} onOpenChange={(o) => !o && setSelected(null)} />
    </div>
  );
}
