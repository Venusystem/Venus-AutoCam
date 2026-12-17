import { useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Plus, Trash2 } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { can } from '@/lib/permissions';
import { useSites } from '@/lib/hooks';
import { useAction, useSession } from '@/lib/session';
import { formatDateTime, formatDuration, localInputToRFC3339, toDateTimeInput } from '@/lib/format';
import type { Maintenance } from '@/lib/types';
import { EmptyState, PageHeader, Panel, QueryView } from '@/components/common';
import { Confirm } from '@/components/confirm';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, NativeSelect, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

function windowState(m: Maintenance, now = Date.now()): { label: string; tone: 'good' | 'info' | 'neutral' } {
  const s = Date.parse(m.starts_at);
  const e = Date.parse(m.ends_at);
  if (now < s) return { label: 'Scheduled', tone: 'info' };
  if (now <= e) return { label: 'Active', tone: 'good' };
  return { label: 'Ended', tone: 'neutral' };
}

function CreateDialog({ onClose }: { onClose: () => void }) {
  const { sites } = useSites();
  const me = useSession();
  const devices = useQuery({ queryKey: ['devices'], queryFn: api.devices, enabled: can(me, 'devices.view') });
  const ids = { site: useId(), dev: useId(), start: useId(), end: useId(), reason: useId() };
  const now = new Date();
  const [form, setForm] = useState({
    site_id: '',
    device_id: '',
    starts_at: toDateTimeInput(now),
    ends_at: toDateTimeInput(new Date(now.getTime() + 2 * 3600_000)),
    reason: '',
  });
  const [error, setError] = useState<string | null>(null);
  const create = useAction(
    (b: Parameters<typeof api.createMaintenance>[0]) => api.createMaintenance(b),
    { invalidate: [['maintenance'], ['incidents'], ['dashboard']], success: 'Maintenance window created', silentError: true },
  );
  const siteDevices = (devices.data ?? []).filter((d) => !form.site_id || d.site_id === form.site_id);

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            const s = localInputToRFC3339(form.starts_at);
            const en = localInputToRFC3339(form.ends_at);
            if (!s || !en) return setError('Enter valid start and end times.');
            if (Date.parse(en) <= Date.parse(s)) return setError('End must be after start.');
            if (!form.reason.trim()) return setError('A reason is required.');
            try {
              await create.mutateAsync({
                site_id: form.site_id || undefined,
                device_id: form.device_id || undefined,
                starts_at: s,
                ends_at: en,
                reason: form.reason.trim(),
              });
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>New maintenance window</DialogTitle>
            <DialogDescription>
              Incidents raised for the selected scope during the window are marked as maintenance and notifications are suppressed.
              Leave site and device empty to cover the whole company.
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Site" htmlFor={ids.site}>
              <NativeSelect id={ids.site} value={form.site_id} onChange={(e) => setForm({ ...form, site_id: e.target.value, device_id: '' })}>
                <option value="">All sites</option>
                {sites.map((s) => (
                  <option key={s.id} value={s.id}>{s.name || s.id}</option>
                ))}
              </NativeSelect>
            </Field>
            <Field label="Device" htmlFor={ids.dev}>
              <NativeSelect id={ids.dev} value={form.device_id} onChange={(e) => setForm({ ...form, device_id: e.target.value })} disabled={!devices.data}>
                <option value="">All devices</option>
                {siteDevices.map((d) => (
                  <option key={`${d.agent_id}/${d.device_id}`} value={d.device_id}>{d.name} ({d.kind})</option>
                ))}
              </NativeSelect>
            </Field>
            <Field label="Starts" htmlFor={ids.start}>
              <Input id={ids.start} type="datetime-local" required value={form.starts_at} onChange={(e) => setForm({ ...form, starts_at: e.target.value })} />
            </Field>
            <Field label="Ends" htmlFor={ids.end}>
              <Input id={ids.end} type="datetime-local" required value={form.ends_at} onChange={(e) => setForm({ ...form, ends_at: e.target.value })} />
            </Field>
          </div>
          <Field label="Reason" htmlFor={ids.reason}>
            <Textarea id={ids.reason} required maxLength={500} value={form.reason} onChange={(e) => setForm({ ...form, reason: e.target.value })} />
          </Field>
          <p className="text-xs text-muted-foreground">Times are in your browser's time zone and stored in UTC.</p>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={create.isPending}>{create.isPending ? 'Saving…' : 'Create window'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export default function MaintenanceView() {
  const me = useSession();
  const manage = can(me, 'maintenance.manage');
  const { siteName } = useSites();
  const q = useQuery({ queryKey: ['maintenance'], queryFn: api.maintenance });
  const [creating, setCreating] = useState(false);
  const del = useAction((id: number) => api.deleteMaintenance(id), { invalidate: [['maintenance']], success: 'Maintenance window deleted' });

  return (
    <div>
      <PageHeader
        title="Maintenance windows"
        description="Planned work that should not raise alerts."
        actions={manage && <Button onClick={() => setCreating(true)}><Plus /> New window</Button>}
      />
      <Panel title="Windows">
        <QueryView query={q} empty={<EmptyState title="No maintenance windows" />}>
          {(rows) => (
            <Table>
              <THead>
                <TR>
                  <TH>Scope</TH>
                  <TH>Status</TH>
                  <TH>Starts</TH>
                  <TH>Ends</TH>
                  <TH>Duration</TH>
                  <TH>Reason</TH>
                  <TH>Created by</TH>
                  {manage && <TH><span className="sr-only">Actions</span></TH>}
                </TR>
              </THead>
              <TBody>
                {[...rows].sort((a, b) => b.starts_at.localeCompare(a.starts_at)).map((m) => {
                  const st = windowState(m);
                  return (
                    <TR key={m.id}>
                      <TD className="whitespace-nowrap">
                        {m.site_id ? siteName(m.site_id) : 'All sites'}
                        {m.device_id && <span className="block text-xs text-muted-foreground">Device {m.device_id}</span>}
                      </TD>
                      <TD><Badge tone={st.tone}>{st.label}</Badge></TD>
                      <TD className="whitespace-nowrap">{formatDateTime(m.starts_at)}</TD>
                      <TD className="whitespace-nowrap">{formatDateTime(m.ends_at)}</TD>
                      <TD className="tabular-nums">{formatDuration((Date.parse(m.ends_at) - Date.parse(m.starts_at)) / 1000)}</TD>
                      <TD className="max-w-72 break-words">{m.reason}</TD>
                      <TD className="text-xs">{m.created_by}</TD>
                      {manage && (
                        <TD className="text-right">
                          <Confirm
                            trigger={<Button size="sm" variant="ghost" aria-label="Delete maintenance window"><Trash2 /></Button>}
                            title="Delete maintenance window?"
                            description="Alerts for this scope resume immediately if the window is active."
                            confirmLabel="Delete"
                            onConfirm={() => del.mutate(m.id)}
                          />
                        </TD>
                      )}
                    </TR>
                  );
                })}
              </TBody>
            </Table>
          )}
        </QueryView>
      </Panel>
      {creating && <CreateDialog onClose={() => setCreating(false)} />}
    </div>
  );
}
