import { useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CheckCircle2, MessageSquarePlus, UserPlus, Wrench, Eye } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { can } from '@/lib/permissions';
import { useAction, useSession } from '@/lib/session';
import { formatDateTime, formatDuration, humanize } from '@/lib/format';
import type { IncidentAction } from '@/lib/types';
import { ErrorState, SeverityBadge, StateBadge, TableSkeleton } from '@/components/common';
import { Sheet, SheetBody, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { NativeSelect, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';

const ACTION_COPY: Record<IncidentAction, { title: string; label: string; desc: string; noteRequired: boolean }> = {
  acknowledge: { title: 'Acknowledge incident', label: 'Acknowledge', desc: 'Confirms someone is looking at this incident and stops escalation.', noteRequired: false },
  assign: { title: 'Assign incident', label: 'Assign', desc: 'Assign a technician responsible for resolving this incident.', noteRequired: false },
  maintenance: { title: 'Put under maintenance', label: 'Mark maintenance', desc: 'Marks the incident as planned/ongoing maintenance and suppresses notifications.', noteRequired: false },
  resolve: { title: 'Resolve incident', label: 'Resolve', desc: 'Close the incident. Describe what was done — this is part of the incident record.', noteRequired: true },
  note: { title: 'Add note', label: 'Add note', desc: 'Add a note to the incident timeline.', noteRequired: true },
};

function ActionDialog({ incidentId, action, onClose }: { incidentId: number; action: IncidentAction; onClose: () => void }) {
  const copy = ACTION_COPY[action];
  const noteId = useId();
  const userId = useId();
  const [note, setNote] = useState('');
  const [assignee, setAssignee] = useState('');
  const [error, setError] = useState<string | null>(null);
  const users = useQuery({ queryKey: ['users'], queryFn: api.users, enabled: action === 'assign' });
  const run = useAction(
    () => api.incidentAction(incidentId, { action, note: note.trim() || undefined, assignee_id: action === 'assign' ? assignee : undefined }),
    { invalidate: [['incident', String(incidentId)], ['incidents'], ['dashboard']], success: `${copy.label}: done`, silentError: true },
  );
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (copy.noteRequired && !note.trim()) return setError('A note is required.');
            if (action === 'assign' && !assignee) return setError('Choose a user.');
            try {
              await run.mutateAsync(undefined);
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>{copy.title}</DialogTitle>
            <DialogDescription>{copy.desc}</DialogDescription>
          </DialogHeader>
          {action === 'assign' && (
            <Field label="Assignee" htmlFor={userId} error={users.isError ? errorMessage(users.error) : null}>
              <NativeSelect id={userId} value={assignee} onChange={(e) => setAssignee(e.target.value)} required disabled={!users.data}>
                <option value="">{users.isPending ? 'Loading users…' : 'Select a user'}</option>
                {(users.data ?? [])
                  .filter((u) => u.status !== 'disabled')
                  .map((u) => (
                    <option key={u.id} value={u.id}>
                      {u.name || u.email} ({u.role_name})
                    </option>
                  ))}
              </NativeSelect>
            </Field>
          )}
          <Field label={copy.noteRequired ? 'Note' : 'Note (optional)'} htmlFor={noteId} error={error}>
            <Textarea id={noteId} value={note} onChange={(e) => setNote(e.target.value)} maxLength={2000} required={copy.noteRequired} />
          </Field>
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={run.isPending}>
              {run.isPending ? 'Saving…' : copy.label}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export default function IncidentDrawer({ id, siteName, onClose }: { id: number; siteName: (id: string) => string; onClose: () => void }) {
  const me = useSession();
  const q = useQuery({ queryKey: ['incident', String(id)], queryFn: () => api.incident(id), refetchInterval: 30_000 });
  const [action, setAction] = useState<IncidentAction | null>(null);
  const manage = can(me, 'incidents.manage');
  const i = q.data;
  const resolved = i?.state === 'resolved';

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent size="lg">
        <SheetHeader>
          <SheetTitle>{i ? `#${i.id} · ${i.name}` : `Incident #${id}`}</SheetTitle>
          <SheetDescription>{i ? `${siteName(i.site_id)} · ${humanize(i.check_id)} · device ${i.device_id}` : 'Loading…'}</SheetDescription>
          {i && (
            <div className="mt-2 flex flex-wrap gap-2">
              <StateBadge state={i.state} />
              <SeverityBadge severity={i.severity} />
              {i.suppressed && <span className="text-xs text-muted-foreground">Notifications suppressed</span>}
            </div>
          )}
        </SheetHeader>
        <SheetBody className="grid content-start gap-5">
          {q.isPending && <TableSkeleton rows={6} cols={2} />}
          {q.isError && <ErrorState error={q.error} onRetry={() => void q.refetch()} />}
          {i && (
            <>
              {manage && (
                <div className="flex flex-wrap gap-2" role="group" aria-label="Incident actions">
                  {!resolved && i.state !== 'acknowledged' && (
                    <Button size="sm" variant="outline" onClick={() => setAction('acknowledge')}>
                      <Eye /> Acknowledge
                    </Button>
                  )}
                  {!resolved && (
                    <Button size="sm" variant="outline" onClick={() => setAction('assign')}>
                      <UserPlus /> Assign
                    </Button>
                  )}
                  {!resolved && i.state !== 'maintenance' && (
                    <Button size="sm" variant="outline" onClick={() => setAction('maintenance')}>
                      <Wrench /> Maintenance
                    </Button>
                  )}
                  {!resolved && (
                    <Button size="sm" onClick={() => setAction('resolve')}>
                      <CheckCircle2 /> Resolve
                    </Button>
                  )}
                  <Button size="sm" variant="ghost" onClick={() => setAction('note')}>
                    <MessageSquarePlus /> Add note
                  </Button>
                </div>
              )}
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2 text-sm sm:grid-cols-3">
                {[
                  ['Started', formatDateTime(i.started_at)],
                  ['Confirmed', formatDateTime(i.confirmed_at)],
                  ['Resolved', formatDateTime(i.resolved_at)],
                  ['Downtime', formatDuration(i.downtime_seconds)],
                  ['Assignee', i.assignee_name ?? 'Unassigned'],
                  ['Agent', i.agent_id],
                ].map(([k, v]) => (
                  <div key={k}>
                    <dt className="text-xs text-muted-foreground">{k}</dt>
                    <dd className="break-words">{v}</dd>
                  </div>
                ))}
              </dl>
              <section aria-labelledby="timeline-h">
                <h3 id="timeline-h" className="mb-3 text-sm font-semibold">
                  Timeline
                </h3>
                {!i.events.length ? (
                  <p className="text-sm text-muted-foreground">No events recorded.</p>
                ) : (
                  <ol className="relative ml-2 border-l">
                    {i.events.map((ev, idx) => (
                      <li key={`${ev.at}-${idx}`} className="mb-4 ml-4">
                        <span aria-hidden="true" className="absolute -left-1.5 mt-1.5 size-3 rounded-full border-2 border-background bg-primary" />
                        <p className="text-sm">
                          <span className="font-medium">{humanize(ev.kind)}</span>
                          {ev.from_state !== ev.to_state && ev.to_state && (
                            <span className="text-muted-foreground">
                              {' '}
                              · {ev.from_state ? `${humanize(ev.from_state)} → ` : ''}
                              {humanize(ev.to_state)}
                            </span>
                          )}
                        </p>
                        {ev.note && <p className="mt-0.5 whitespace-pre-wrap break-words text-sm text-muted-foreground">{ev.note}</p>}
                        <p className="text-xs text-muted-foreground">
                          {formatDateTime(ev.at)} · {ev.actor || 'system'}
                        </p>
                      </li>
                    ))}
                  </ol>
                )}
              </section>
            </>
          )}
        </SheetBody>
      </SheetContent>
      {action && <ActionDialog incidentId={id} action={action} onClose={() => setAction(null)} />}
    </Sheet>
  );
}
