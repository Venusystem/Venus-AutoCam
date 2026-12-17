import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ShieldOff } from 'lucide-react';
import { api } from '@/lib/api';
import { useAction } from '@/lib/session';
import { formatDateTime, formatMicros, formatNumber, formatRelative, humanize, toMonthInput } from '@/lib/format';
import type { AdminAgent } from '@/lib/types';
import { EmptyState, Panel, QueryView } from '@/components/common';
import { ReasonDialog } from '@/components/reason-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input, NativeSelect } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';
import { AuditTable } from '@/features/audit/AuditTable';

export function Agents() {
  const q = useQuery({ queryKey: ['admin', 'agents'], queryFn: api.admin.agents, refetchInterval: 30_000 });
  const [revoking, setRevoking] = useState<AdminAgent | null>(null);
  const [filter, setFilter] = useState<'all' | 'unreachable' | 'revoked'>('all');
  const fid = useId();
  const revoke = useAction((v: { id: string; reason: string }) => api.admin.revokeAgent(v.id, { reason: v.reason }), {
    invalidate: [['admin', 'agents'], ['admin', 'overview']],
    success: 'Agent revoked',
    silentError: true,
  });
  const rows = useMemo(
    () =>
      (q.data ?? []).filter((a) =>
        filter === 'all' ? true : filter === 'revoked' ? a.status === 'revoked' : a.status === 'active' && !a.reachable,
      ),
    [q.data, filter],
  );
  return (
    <Panel
      title={q.data ? `${rows.length} agents` : 'Agents'}
      actions={
        <div className="flex items-center gap-2">
          <Label htmlFor={fid} className="text-xs">Show</Label>
          <NativeSelect id={fid} value={filter} onChange={(e) => setFilter(e.target.value as typeof filter)} className="h-8 w-40">
            <option value="all">All</option>
            <option value="unreachable">Unreachable</option>
            <option value="revoked">Revoked</option>
          </NativeSelect>
        </div>
      }
    >
      <QueryView query={{ isPending: q.isPending, isError: q.isError, error: q.error, refetch: q.refetch, data: q.data ? rows : undefined }} empty={<EmptyState title="No agents" />}>
        {(list) => (
          <Table>
            <THead>
              <TR>
                <TH>Agent</TH>
                <TH>Company</TH>
                <TH>Site</TH>
                <TH>Status</TH>
                <TH>Version</TH>
                <TH>Last seen</TH>
                <TH><span className="sr-only">Actions</span></TH>
              </TR>
            </THead>
            <TBody>
              {list.map((a) => (
                <TR key={a.id}>
                  <TD className="font-mono text-xs">{a.id}</TD>
                  <TD className="text-sm">{a.company_id}</TD>
                  <TD className="text-sm">{a.site_id}</TD>
                  <TD>
                    {a.status === 'revoked' ? (
                      <Badge tone="neutral">Revoked</Badge>
                    ) : a.status === 'pending' ? (
                      <Badge tone="unknown">Pending</Badge>
                    ) : a.reachable ? (
                      <Badge tone="good">Reachable</Badge>
                    ) : (
                      <Badge tone="bad">Unreachable</Badge>
                    )}
                  </TD>
                  <TD className="font-mono text-xs">{a.version || '—'}</TD>
                  <TD className="whitespace-nowrap text-xs" title={formatDateTime(a.last_seen)}>{formatRelative(a.last_seen)}</TD>
                  <TD className="text-right">
                    {a.status !== 'revoked' && (
                      <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setRevoking(a)}>
                        <ShieldOff /> Revoke
                      </Button>
                    )}
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </QueryView>
      <ReasonDialog
        open={!!revoking}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={`Revoke agent ${revoking?.id ?? ''}`}
        description={`Company ${revoking?.company_id ?? ''}, site ${revoking?.site_id ?? ''}. The agent's token is invalidated immediately; it must be re-enrolled by the customer.`}
        confirmLabel="Revoke agent"
        onConfirm={(reason) => revoke.mutateAsync({ id: revoking!.id, reason })}
      />
    </Panel>
  );
}

const KNOWN_USAGE = ['company_id', 'company_name', 'sms', 'email', 'cost_micros'];

export function Usage() {
  const [month, setMonth] = useState(toMonthInput(new Date()));
  const mid = useId();
  const q = useQuery({ queryKey: ['admin', 'usage', month], queryFn: () => api.admin.usage(month), enabled: /^\d{4}-\d{2}$/.test(month) });
  // Render known columns first, then any extra numeric/string fields the server returns.
  const extra = useMemo(() => {
    const keys = new Set<string>();
    for (const r of q.data ?? []) for (const k of Object.keys(r)) if (!KNOWN_USAGE.includes(k) && (typeof r[k] === 'number' || typeof r[k] === 'string')) keys.add(k);
    return [...keys];
  }, [q.data]);
  const totals = useMemo(
    () => (q.data ?? []).reduce((t, r) => ({ sms: t.sms + (r.sms ?? 0), email: t.email + (r.email ?? 0), cost: t.cost + (r.cost_micros ?? 0) }), { sms: 0, email: 0, cost: 0 }),
    [q.data],
  );
  return (
    <Panel
      title="Notification usage by company"
      actions={
        <div className="flex items-center gap-2">
          <Label htmlFor={mid} className="text-xs">Month</Label>
          <Input id={mid} type="month" value={month} onChange={(e) => setMonth(e.target.value)} className="h-8 w-40" />
        </div>
      }
    >
      <QueryView query={q} empty={<EmptyState title="No usage for this month" />}>
        {(rows) => (
          <Table>
            <THead>
              <TR>
                <TH>Company</TH>
                <TH className="text-right">SMS</TH>
                <TH className="text-right">Email</TH>
                {extra.map((k) => (
                  <TH key={k} className="text-right">{humanize(k)}</TH>
                ))}
                <TH className="text-right">Cost</TH>
              </TR>
            </THead>
            <TBody>
              {rows.map((r) => (
                <TR key={r.company_id}>
                  <TD>{r.company_name ?? r.company_id}</TD>
                  <TD className="text-right tabular-nums">{formatNumber(r.sms)}</TD>
                  <TD className="text-right tabular-nums">{formatNumber(r.email)}</TD>
                  {extra.map((k) => (
                    <TD key={k} className="text-right tabular-nums">{String(r[k] ?? '—')}</TD>
                  ))}
                  <TD className="text-right tabular-nums">{formatMicros(r.cost_micros)}</TD>
                </TR>
              ))}
              <TR className="bg-muted/40 font-semibold">
                <TD>Total</TD>
                <TD className="text-right tabular-nums">{formatNumber(totals.sms)}</TD>
                <TD className="text-right tabular-nums">{formatNumber(totals.email)}</TD>
                {extra.map((k) => <TD key={k} />)}
                <TD className="text-right tabular-nums">{formatMicros(totals.cost)}</TD>
              </TR>
            </TBody>
          </Table>
        )}
      </QueryView>
    </Panel>
  );
}

export function PlatformAudit() {
  const q = useQuery({ queryKey: ['admin', 'audit'], queryFn: api.admin.audit });
  return (
    <Panel title="Platform audit log">
      <QueryView query={q} empty={<EmptyState title="No entries" />}>
        {(rows) => <AuditTable rows={rows} />}
      </QueryView>
    </Panel>
  );
}
