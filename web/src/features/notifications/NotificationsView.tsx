import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Mail, MessageSquare, MonitorSmartphone, Plus, Trash2 } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { can } from '@/lib/permissions';
import { useAction, useSession } from '@/lib/session';
import { SEVERITIES } from '@/lib/health';
import { formatDateTime, formatMicros, formatRelative, humanize } from '@/lib/format';
import type { Channel, RecipientCreate, Severity } from '@/lib/types';
import { EmptyState, PageHeader, Panel, QueryView, SeverityBadge } from '@/components/common';
import { Confirm } from '@/components/confirm';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, NativeSelect } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';

const CHANNEL_ICON: Record<string, React.ReactNode> = {
  email: <Mail />,
  sms: <MessageSquare />,
  in_app: <MonitorSmartphone />,
};

function ChannelBadge({ channel }: { channel: string }) {
  return (
    <Badge tone="neutral">
      {CHANNEL_ICON[channel]}
      {channel === 'in_app' ? 'In-app' : channel.toUpperCase()}
    </Badge>
  );
}

function statusTone(status: string, delivered: string | null): 'good' | 'bad' | 'warn' | 'neutral' | 'info' {
  if (delivered || status === 'delivered') return 'good';
  if (status === 'failed' || status === 'error' || status === 'dead') return 'bad';
  if (status === 'retrying') return 'warn';
  if (status === 'sent') return 'info';
  return 'neutral';
}

function RecipientDialog({ onClose }: { onClose: () => void }) {
  const me = useSession();
  const ids = { ch: useId(), addr: useId(), name: useId(), level: useId(), sev: useId() };
  const [form, setForm] = useState<RecipientCreate>({ channel: 'email', address: '', name: '', level: 1, min_severity: 'major' });
  const [error, setError] = useState<string | null>(null);
  const users = useQuery({ queryKey: ['users'], queryFn: api.users, enabled: form.channel === 'in_app' && can(me, 'users.view') });
  const create = useAction((b: RecipientCreate) => api.createRecipient(b), { invalidate: [['recipients']], success: 'Recipient added', silentError: true });

  const addrLabel = form.channel === 'email' ? 'Email address' : form.channel === 'sms' ? 'Phone number (E.164)' : 'User';
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (form.channel === 'sms' && !/^\+[1-9]\d{6,14}$/.test(form.address.trim())) return setError('Use international format, e.g. +2348012345678.');
            if (!form.address.trim() || !form.name.trim()) return setError('Name and address are required.');
            try {
              await create.mutateAsync({ ...form, address: form.address.trim(), name: form.name.trim() });
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>Add recipient</DialogTitle>
            <DialogDescription>
              Escalation level 1 is notified first; higher levels are notified if an incident stays unacknowledged.
            </DialogDescription>
          </DialogHeader>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Channel" htmlFor={ids.ch}>
              <NativeSelect id={ids.ch} value={form.channel} onChange={(e) => setForm({ ...form, channel: e.target.value as Channel, address: '' })}>
                <option value="email">Email</option>
                <option value="sms">SMS</option>
                <option value="in_app">In-app</option>
              </NativeSelect>
            </Field>
            <Field label="Name" htmlFor={ids.name}>
              <Input id={ids.name} required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
            </Field>
            <Field label={addrLabel} htmlFor={ids.addr} className="sm:col-span-2">
              {form.channel === 'in_app' && users.data ? (
                <NativeSelect id={ids.addr} required value={form.address} onChange={(e) => {
                  const u = users.data?.find((x) => x.id === e.target.value);
                  setForm({ ...form, address: e.target.value, name: form.name || u?.name || '' });
                }}>
                  <option value="">Select a user</option>
                  {users.data.map((u) => (
                    <option key={u.id} value={u.id}>{u.name || u.email}</option>
                  ))}
                </NativeSelect>
              ) : (
                <Input
                  id={ids.addr}
                  required
                  type={form.channel === 'email' ? 'email' : form.channel === 'sms' ? 'tel' : 'text'}
                  placeholder={form.channel === 'in_app' ? 'User ID' : undefined}
                  value={form.address}
                  onChange={(e) => setForm({ ...form, address: e.target.value })}
                />
              )}
            </Field>
            <Field label="Escalation level" htmlFor={ids.level}>
              <NativeSelect id={ids.level} value={form.level} onChange={(e) => setForm({ ...form, level: Number(e.target.value) })}>
                {[1, 2, 3].map((l) => (
                  <option key={l} value={l}>Level {l}</option>
                ))}
              </NativeSelect>
            </Field>
            <Field label="Minimum severity" htmlFor={ids.sev}>
              <NativeSelect id={ids.sev} value={form.min_severity} onChange={(e) => setForm({ ...form, min_severity: e.target.value as Severity })}>
                {SEVERITIES.map((s) => (
                  <option key={s} value={s}>{humanize(s)}</option>
                ))}
              </NativeSelect>
            </Field>
          </div>
          {form.channel === 'sms' && <p className="text-xs text-muted-foreground">SMS messages count toward your monthly package allowance.</p>}
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={create.isPending}>{create.isPending ? 'Saving…' : 'Add recipient'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function Recipients() {
  const q = useQuery({ queryKey: ['recipients'], queryFn: api.recipients });
  const [adding, setAdding] = useState(false);
  const del = useAction((id: number) => api.deleteRecipient(id), { invalidate: [['recipients']], success: 'Recipient removed' });
  return (
    <Panel title="Recipients" actions={<Button size="sm" onClick={() => setAdding(true)}><Plus /> Add recipient</Button>}>
      <QueryView query={q} empty={<EmptyState title="No recipients">Nobody will be notified of incidents until you add a recipient.</EmptyState>}>
        {(rows) => (
          <Table>
            <THead>
              <TR>
                <TH>Name</TH>
                <TH>Channel</TH>
                <TH>Address</TH>
                <TH>Level</TH>
                <TH>Min severity</TH>
                <TH><span className="sr-only">Actions</span></TH>
              </TR>
            </THead>
            <TBody>
              {[...rows].sort((a, b) => a.level - b.level || a.name.localeCompare(b.name)).map((r) => (
                <TR key={r.id}>
                  <TD className="font-medium">{r.name}</TD>
                  <TD><ChannelBadge channel={r.channel} /></TD>
                  <TD className="break-all text-sm">{r.address}</TD>
                  <TD className="tabular-nums">{r.level}</TD>
                  <TD><SeverityBadge severity={r.min_severity} /></TD>
                  <TD className="text-right">
                    <Confirm
                      trigger={<Button size="sm" variant="ghost" aria-label={`Remove ${r.name}`}><Trash2 /></Button>}
                      title={`Remove ${r.name}?`}
                      description="They will no longer receive incident notifications on this channel."
                      confirmLabel="Remove"
                      onConfirm={() => del.mutate(r.id)}
                    />
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </QueryView>
      {adding && <RecipientDialog onClose={() => setAdding(false)} />}
    </Panel>
  );
}

function History() {
  const q = useQuery({ queryKey: ['notifications'], queryFn: api.notifications, refetchInterval: 30_000 });
  const [channel, setChannel] = useState('');
  const chId = useId();
  const rows = useMemo(() => (q.data ?? []).filter((n) => !channel || n.channel === channel), [q.data, channel]);
  const totalCost = rows.reduce((a, n) => a + (n.cost_micros || 0), 0);
  return (
    <Panel
      title="History (latest 500)"
      actions={
        <div className="flex items-center gap-2">
          <Label htmlFor={chId} className="text-xs">Channel</Label>
          <NativeSelect id={chId} value={channel} onChange={(e) => setChannel(e.target.value)} className="h-8 w-32">
            <option value="">All</option>
            <option value="email">Email</option>
            <option value="sms">SMS</option>
            <option value="in_app">In-app</option>
          </NativeSelect>
        </div>
      }
    >
      <QueryView query={{ isPending: q.isPending, isError: q.isError, error: q.error, refetch: q.refetch, data: q.data ? rows : undefined }} empty={<EmptyState title="No notifications" />}>
        {(list) => (
          <>
            <Table>
              <THead>
                <TR>
                  <TH>Created</TH>
                  <TH>Incident</TH>
                  <TH>Event</TH>
                  <TH>Channel</TH>
                  <TH>To</TH>
                  <TH>Status</TH>
                  <TH className="text-right">Attempts</TH>
                  <TH>Delivered</TH>
                  <TH className="text-right">Cost</TH>
                </TR>
              </THead>
              <TBody>
                {list.map((n) => (
                  <TR key={n.id}>
                    <TD className="whitespace-nowrap text-xs" title={formatDateTime(n.created_at)}>{formatRelative(n.created_at)}</TD>
                    <TD className="tabular-nums">{n.incident_id ? `#${n.incident_id}` : "—"}</TD>
                    <TD>{humanize(n.event)}</TD>
                    <TD><ChannelBadge channel={n.channel} /></TD>
                    <TD className="max-w-48 truncate text-sm" title={n.address}>{n.address}</TD>
                    <TD><Badge tone={statusTone(n.status, n.delivered_at)}>{humanize(n.status)}</Badge></TD>
                    <TD className="text-right tabular-nums">{n.attempts}</TD>
                    <TD className="whitespace-nowrap text-xs">{n.delivered_at ? formatDateTime(n.delivered_at) : '—'}</TD>
                    <TD className="text-right tabular-nums">{n.cost_micros ? formatMicros(n.cost_micros) : '—'}</TD>
                  </TR>
                ))}
              </TBody>
            </Table>
            <p className="border-t px-4 py-2 text-right text-xs text-muted-foreground">
              Total cost of listed notifications: <span className="font-medium tabular-nums">{formatMicros(totalCost)}</span>
            </p>
          </>
        )}
      </QueryView>
    </Panel>
  );
}

export default function NotificationsView() {
  const me = useSession();
  const canView = can(me, 'notifications.view');
  const canManage = can(me, 'notifications.manage');
  const [tab, setTab] = useState(canView ? 'history' : 'recipients');
  return (
    <div>
      <PageHeader title="Notifications" description="Who gets alerted, and what was sent." />
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          {canView && <TabsTrigger value="history">History</TabsTrigger>}
          {canManage && <TabsTrigger value="recipients">Recipients</TabsTrigger>}
        </TabsList>
        {canView && <TabsContent value="history"><History /></TabsContent>}
        {canManage && <TabsContent value="recipients"><Recipients /></TabsContent>}
      </Tabs>
      {!canView && !canManage && <EmptyState title="No access">You need notifications.view or notifications.manage.</EmptyState>}
    </div>
  );
}
