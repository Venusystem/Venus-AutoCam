import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Plus } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { useAction } from '@/lib/session';
import { formatDateTime, formatRelative, humanize } from '@/lib/format';
import type { Ticket, TicketCreate } from '@/lib/types';
import { EmptyState, Panel, QueryView } from '@/components/common';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, NativeSelect, Textarea } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

const STATUSES = ['open', 'pending', 'resolved', 'closed'];
const PRIORITIES = ['low', 'normal', 'high', 'urgent'];
const PRIORITY_TONE: Record<string, 'neutral' | 'info' | 'warn' | 'bad'> = { low: 'neutral', normal: 'info', high: 'warn', urgent: 'bad' };
const STATUS_TONE: Record<string, 'good' | 'info' | 'warn' | 'neutral'> = { open: 'warn', pending: 'info', resolved: 'good', closed: 'neutral' };

function CreateTicket({ onClose }: { onClose: () => void }) {
  const companies = useQuery({ queryKey: ['admin', 'companies'], queryFn: api.admin.companies });
  const ids = { c: useId(), s: useId(), p: useId(), b: useId() };
  const [form, setForm] = useState<TicketCreate>({ company_id: '', subject: '', priority: 'normal', body: '' });
  const [error, setError] = useState<string | null>(null);
  const create = useAction((b: TicketCreate) => api.admin.createTicket(b), { invalidate: [['admin', 'tickets']], success: 'Ticket created', silentError: true });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!form.company_id || !form.subject.trim()) return setError('Company and subject are required.');
            try {
              await create.mutateAsync({ ...form, subject: form.subject.trim(), body: form.body.trim() });
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>New support ticket</DialogTitle>
            <DialogDescription>Track a customer issue. Do not paste camera credentials or stream URLs.</DialogDescription>
          </DialogHeader>
          <Field label="Company" htmlFor={ids.c}>
            <NativeSelect id={ids.c} required value={form.company_id} onChange={(e) => setForm({ ...form, company_id: e.target.value })}>
              <option value="">{companies.isPending ? 'Loading…' : 'Select company'}</option>
              {(companies.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>{c.name}</option>
              ))}
            </NativeSelect>
          </Field>
          <div className="grid gap-4 sm:grid-cols-[1fr_10rem]">
            <Field label="Subject" htmlFor={ids.s}>
              <Input id={ids.s} required value={form.subject} maxLength={200} onChange={(e) => setForm({ ...form, subject: e.target.value })} />
            </Field>
            <Field label="Priority" htmlFor={ids.p}>
              <NativeSelect id={ids.p} value={form.priority} onChange={(e) => setForm({ ...form, priority: e.target.value })}>
                {PRIORITIES.map((p) => (
                  <option key={p} value={p}>{humanize(p)}</option>
                ))}
              </NativeSelect>
            </Field>
          </div>
          <Field label="Description" htmlFor={ids.b}>
            <Textarea id={ids.b} rows={5} value={form.body} onChange={(e) => setForm({ ...form, body: e.target.value })} />
          </Field>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={create.isPending}>Create ticket</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function EditTicket({ ticket, onClose }: { ticket: Ticket; onClose: () => void }) {
  const ids = { s: useId(), p: useId(), n: useId() };
  const [status, setStatus] = useState(ticket.status);
  const [priority, setPriority] = useState(ticket.priority);
  const [note, setNote] = useState('');
  const [error, setError] = useState<string | null>(null);
  const save = useAction(
    () =>
      api.admin.updateTicket(ticket.id, {
        status: status !== ticket.status ? status : undefined,
        priority: priority !== ticket.priority ? priority : undefined,
        note: note.trim() || undefined,
      }),
    { invalidate: [['admin', 'tickets']], success: 'Ticket updated', silentError: true },
  );
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent wide>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            try {
              await save.mutateAsync(undefined);
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>#{ticket.id} · {ticket.subject}</DialogTitle>
            <DialogDescription>
              {ticket.company_id} · opened {formatDateTime(ticket.created_at)} · updated {formatRelative(ticket.updated_at)}
            </DialogDescription>
          </DialogHeader>
          <div className="max-h-72 overflow-y-auto whitespace-pre-wrap break-words rounded-md border bg-muted/40 p-3 text-sm">{ticket.body || <span className="text-muted-foreground">No description.</span>}</div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Status" htmlFor={ids.s}>
              <NativeSelect id={ids.s} value={status} onChange={(e) => setStatus(e.target.value)}>
                {(STATUSES.includes(ticket.status) ? STATUSES : [ticket.status, ...STATUSES]).map((s) => (
                  <option key={s} value={s}>{humanize(s)}</option>
                ))}
              </NativeSelect>
            </Field>
            <Field label="Priority" htmlFor={ids.p}>
              <NativeSelect id={ids.p} value={priority} onChange={(e) => setPriority(e.target.value)}>
                {(PRIORITIES.includes(ticket.priority) ? PRIORITIES : [ticket.priority, ...PRIORITIES]).map((s) => (
                  <option key={s} value={s}>{humanize(s)}</option>
                ))}
              </NativeSelect>
            </Field>
          </div>
          <Field label="Add note" htmlFor={ids.n}>
            <Textarea id={ids.n} value={note} onChange={(e) => setNote(e.target.value)} />
          </Field>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={save.isPending || (status === ticket.status && priority === ticket.priority && !note.trim())}>Save</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function Tickets() {
  const q = useQuery({ queryKey: ['admin', 'tickets'], queryFn: api.admin.tickets });
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Ticket | null>(null);
  const [status, setStatus] = useState('active');
  const sid = useId();
  const rows = useMemo(
    () =>
      (q.data ?? [])
        .filter((t) => (status === 'active' ? t.status !== 'resolved' && t.status !== 'closed' : !status || t.status === status))
        .sort((a, b) => b.updated_at.localeCompare(a.updated_at)),
    [q.data, status],
  );
  return (
    <Panel
      title="Support tickets"
      actions={
        <div className="flex items-center gap-2">
          <Label htmlFor={sid} className="text-xs">Status</Label>
          <NativeSelect id={sid} value={status} onChange={(e) => setStatus(e.target.value)} className="h-8 w-36">
            <option value="active">Open &amp; pending</option>
            <option value="">All</option>
            {STATUSES.map((s) => (
              <option key={s} value={s}>{humanize(s)}</option>
            ))}
          </NativeSelect>
          <Button size="sm" onClick={() => setCreating(true)}><Plus /> New ticket</Button>
        </div>
      }
    >
      <QueryView query={{ isPending: q.isPending, isError: q.isError, error: q.error, refetch: q.refetch, data: q.data ? rows : undefined }} empty={<EmptyState title="No tickets" />}>
        {(list) => (
          <Table>
            <THead>
              <TR>
                <TH>Ticket</TH>
                <TH>Company</TH>
                <TH>Status</TH>
                <TH>Priority</TH>
                <TH>Updated</TH>
              </TR>
            </THead>
            <TBody>
              {list.map((t) => (
                <TR key={t.id}>
                  <TD>
                    <button type="button" className="text-left font-medium text-primary hover:underline cursor-pointer" onClick={() => setEditing(t)}>
                      #{t.id} · {t.subject}
                    </button>
                  </TD>
                  <TD className="text-sm">{t.company_id}</TD>
                  <TD><Badge tone={STATUS_TONE[t.status] ?? 'neutral'}>{humanize(t.status)}</Badge></TD>
                  <TD><Badge tone={PRIORITY_TONE[t.priority] ?? 'neutral'}>{humanize(t.priority)}</Badge></TD>
                  <TD className="whitespace-nowrap text-xs" title={formatDateTime(t.updated_at)}>{formatRelative(t.updated_at)}</TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </QueryView>
      {creating && <CreateTicket onClose={() => setCreating(false)} />}
      {editing && <EditTicket ticket={editing} onClose={() => setEditing(null)} />}
    </Panel>
  );
}
