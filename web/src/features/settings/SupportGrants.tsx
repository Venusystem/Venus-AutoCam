import { useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Headset, ShieldCheck } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { useAction } from '@/lib/session';
import { formatDateTime, formatRelative } from '@/lib/format';
import type { SupportGrant } from '@/lib/types';
import { EmptyState, Panel, QueryView } from '@/components/common';
import { Confirm } from '@/components/confirm';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

export function grantActive(g: SupportGrant, now = Date.now()): boolean {
  return !g.revoked_at && Date.parse(g.expires_at) > now;
}

export function SupportGrants() {
  const q = useQuery({ queryKey: ['support-grants'], queryFn: api.supportGrants, refetchInterval: 60_000 });
  const ids = { hours: useId(), reason: useId() };
  const [hours, setHours] = useState(4);
  const [reason, setReason] = useState('');
  const [error, setError] = useState<string | null>(null);
  const create = useAction(() => api.createSupportGrant({ hours, reason: reason.trim() }), {
    invalidate: [['support-grants']],
    success: 'Support access granted',
    silentError: true,
  });
  const revoke = useAction((id: number) => api.revokeSupportGrant(id), { invalidate: [['support-grants']], success: 'Support access revoked' });
  const active = (q.data ?? []).filter((g) => grantActive(g));

  return (
    <div className="grid gap-4">
      <Alert variant="info">
        <ShieldCheck />
        <div>
          <AlertTitle>How ATOVA support access works</AlertTitle>
          <AlertDescription>
            <p>
              ATOVA Technologies staff cannot see your sites, devices, incidents or users unless you grant access here. A grant lets
              ATOVA support <strong>view</strong> your company's data for a limited time (1–72 hours) to help resolve an issue.
            </p>
            <p className="mt-1">
              Access ends automatically when the grant expires, or immediately when you revoke it. Every grant, revoke and every
              action taken by ATOVA staff during a grant is recorded in your audit log.
            </p>
          </AlertDescription>
        </div>
      </Alert>

      <Panel title="Grant support access">
        <form
          className="grid gap-4 p-4 sm:grid-cols-[10rem_1fr_auto] sm:items-end"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!Number.isInteger(hours) || hours < 1 || hours > 72) return setError('Duration must be between 1 and 72 hours.');
            if (!reason.trim()) return setError('Describe why support needs access.');
            try {
              await create.mutateAsync(undefined);
              setReason('');
              setError(null);
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <Field label="Duration (hours)" htmlFor={ids.hours}>
            <Input id={ids.hours} type="number" min={1} max={72} step={1} required value={hours} onChange={(e) => setHours(Number(e.target.value))} />
          </Field>
          <Field label="Reason" htmlFor={ids.reason}>
            <Textarea id={ids.reason} required maxLength={500} className="min-h-9" value={reason} onChange={(e) => setReason(e.target.value)} placeholder="e.g. Ticket #123 — cameras at Lagos HQ show unverified" />
          </Field>
          <Button type="submit" disabled={create.isPending}>
            <Headset /> {create.isPending ? 'Granting…' : 'Grant access'}
          </Button>
          {error && <p role="alert" className="text-sm text-destructive sm:col-span-3">{error}</p>}
        </form>
      </Panel>

      <Panel title={`Grants${q.data ? ` · ${active.length} active` : ''}`}>
        <QueryView query={q} empty={<EmptyState title="No support grants">ATOVA support has never been granted access.</EmptyState>}>
          {(rows) => (
            <Table>
              <THead>
                <TR>
                  <TH>Status</TH>
                  <TH>Reason</TH>
                  <TH>Granted by</TH>
                  <TH>Created</TH>
                  <TH>Expires</TH>
                  <TH><span className="sr-only">Actions</span></TH>
                </TR>
              </THead>
              <TBody>
                {[...rows].sort((a, b) => b.created_at.localeCompare(a.created_at)).map((g) => {
                  const on = grantActive(g);
                  return (
                    <TR key={g.id}>
                      <TD>
                        {on ? <Badge tone="warn">Active</Badge> : g.revoked_at ? <Badge tone="neutral">Revoked</Badge> : <Badge tone="neutral">Expired</Badge>}
                      </TD>
                      <TD className="max-w-80 break-words">{g.reason}</TD>
                      <TD className="text-xs">{g.granted_by}</TD>
                      <TD className="whitespace-nowrap text-xs">{formatDateTime(g.created_at)}</TD>
                      <TD className="whitespace-nowrap text-xs">
                        {g.revoked_at ? `Revoked ${formatDateTime(g.revoked_at)}` : `${formatDateTime(g.expires_at)}${on ? ` (${formatRelative(g.expires_at)})` : ''}`}
                      </TD>
                      <TD className="text-right">
                        {on && (
                          <Confirm
                            trigger={<Button size="sm" variant="outline" className="text-destructive">Revoke</Button>}
                            title="Revoke support access?"
                            description="ATOVA support loses access to your company immediately."
                            confirmLabel="Revoke"
                            onConfirm={() => revoke.mutate(g.id)}
                          />
                        )}
                      </TD>
                    </TR>
                  );
                })}
              </TBody>
            </Table>
          )}
        </QueryView>
      </Panel>
    </div>
  );
}
