import { useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { KeyRound, Pencil, Plus, ShieldOff } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { can } from '@/lib/permissions';
import { useAction, useSession } from '@/lib/session';
import { formatDateTime, formatRelative } from '@/lib/format';
import type { Agent, EnrollmentResponse, Site } from '@/lib/types';
import { EmptyState, ErrorState, PageHeader, Panel, QueryView, SecretOnce, TableSkeleton, ToneDot } from '@/components/common';
import { ReasonDialog } from '@/components/reason-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Sheet, SheetBody, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

// Contract does not constrain site IDs; keep a conservative URL-safe client check.
const SITE_ID_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/;

function browserTimezone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone;
  } catch {
    return 'UTC';
  }
}

function SiteDialog({ site, onClose }: { site: Site | null; onClose: () => void }) {
  const editing = !!site;
  const ids = { id: useId(), name: useId(), tz: useId(), addr: useId() };
  const [form, setForm] = useState({
    id: site?.id ?? '',
    name: site?.name ?? '',
    timezone: site?.timezone || browserTimezone(),
    address: site?.address ?? '',
  });
  const [error, setError] = useState<string | null>(null);
  const save = useAction(
    () =>
      editing
        ? api.updateSite(site.id, { name: form.name.trim(), timezone: form.timezone.trim(), address: form.address.trim() })
        : api.createSite({ id: form.id.trim(), name: form.name.trim(), timezone: form.timezone.trim() || undefined, address: form.address.trim() || undefined }),
    { invalidate: [['sites'], ['dashboard']], success: editing ? 'Site updated' : 'Site created', silentError: true },
  );
  const set = (k: keyof typeof form) => (e: React.ChangeEvent<HTMLInputElement>) => setForm({ ...form, [k]: e.target.value });
  const idInvalid = !editing && form.id !== '' && !SITE_ID_RE.test(form.id);

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!editing && !SITE_ID_RE.test(form.id)) return setError('Site ID: up to 64 letters, digits, dots, underscores or hyphens.');
            if (!form.name.trim()) return setError('Name is required.');
            try {
              await save.mutateAsync(undefined);
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>{editing ? `Edit ${site.name}` : 'New site'}</DialogTitle>
            <DialogDescription>A site is a physical location monitored by one or more on-site agents.</DialogDescription>
          </DialogHeader>
          {!editing && (
            <Field label="Site ID" htmlFor={ids.id} hint="Permanent short identifier, e.g. lagos-hq" error={idInvalid ? 'Use letters, digits, dots, underscores or hyphens.' : null}>
              <Input id={ids.id} value={form.id} onChange={set('id')} required aria-invalid={idInvalid} autoComplete="off" />
            </Field>
          )}
          <Field label="Name" htmlFor={ids.name}>
            <Input id={ids.name} value={form.name} onChange={set('name')} required maxLength={120} />
          </Field>
          <Field label="Time zone" htmlFor={ids.tz} hint="IANA name, e.g. Africa/Lagos">
            <Input id={ids.tz} value={form.timezone} onChange={set('timezone')} />
          </Field>
          <Field label="Address" htmlFor={ids.addr}>
            <Input id={ids.addr} value={form.address} onChange={set('address')} maxLength={300} />
          </Field>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Saving…' : editing ? 'Save' : 'Create site'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function EnrollDialog({ site, onClose }: { site: Site; onClose: () => void }) {
  const nameId = useId();
  const [name, setName] = useState('');
  const [result, setResult] = useState<EnrollmentResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const enroll = useAction(() => api.enroll({ site_id: site.id, name: name.trim() }), { invalidate: [['agents'], ['sites']], silentError: true });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent onInteractOutside={(e) => result && e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Enroll an agent at {site.name}</DialogTitle>
          <DialogDescription>
            Generates a single-use enrollment code. Enter it in the Venus Guard agent installer on a machine at this site.
          </DialogDescription>
        </DialogHeader>
        {result ? (
          <>
            <SecretOnce
              label="Enrollment code"
              value={result.code}
              note={<>Single use. Expires {formatDateTime(result.expires_at)} ({formatRelative(result.expires_at)}). Agent ID: <code>{result.agent_id}</code></>}
            />
            <DialogFooter>
              <Button onClick={onClose}>Done</Button>
            </DialogFooter>
          </>
        ) : (
          <form
            className="grid gap-4"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!name.trim()) return setError('Agent name is required.');
              try {
                setResult(await enroll.mutateAsync(undefined));
                setError(null);
              } catch (err) {
                setError(errorMessage(err));
              }
            }}
          >
            <Field label="Agent name" htmlFor={nameId} hint="e.g. Server room PC" error={error}>
              <Input id={nameId} value={name} onChange={(e) => setName(e.target.value)} required maxLength={80} />
            </Field>
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>Cancel</Button>
              <Button type="submit" disabled={enroll.isPending}>
                <KeyRound /> {enroll.isPending ? 'Generating…' : 'Generate code'}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

function AgentStatus({ a }: { a: Agent }) {
  if (a.status === 'revoked') return <Badge tone="neutral">Revoked</Badge>;
  if (a.status === 'pending') return <Badge tone="unknown">Pending enrollment</Badge>;
  return a.reachable ? <Badge tone="good">Reachable</Badge> : <Badge tone="bad">Unreachable</Badge>;
}

function SiteDrawer({ site, onClose }: { site: Site; onClose: () => void }) {
  const me = useSession();
  const canView = can(me, 'agents.view');
  const canManage = can(me, 'agents.manage');
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents, enabled: canView, refetchInterval: 30_000 });
  const [enrollOpen, setEnrollOpen] = useState(false);
  const [revoking, setRevoking] = useState<Agent | null>(null);
  const revoke = useAction((v: { id: string; reason: string }) => api.revokeAgent(v.id, { reason: v.reason }), {
    invalidate: [['agents'], ['sites']],
    success: 'Agent revoked',
    silentError: true,
  });
  const list = (agents.data ?? []).filter((a) => a.site_id === site.id);

  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent size="lg">
        <SheetHeader>
          <SheetTitle>{site.name}</SheetTitle>
          <SheetDescription>
            {site.id} · {site.timezone || 'UTC'}
            {site.address ? ` · ${site.address}` : ''}
          </SheetDescription>
        </SheetHeader>
        <SheetBody className="grid content-start gap-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-semibold">Agents</h3>
            {canManage && (
              <Button size="sm" onClick={() => setEnrollOpen(true)}>
                <Plus /> Enroll agent
              </Button>
            )}
          </div>
          {!canView ? (
            <p className="text-sm text-muted-foreground">You don't have permission to view agents.</p>
          ) : agents.isPending ? (
            <TableSkeleton rows={2} />
          ) : agents.isError ? (
            <ErrorState error={agents.error} onRetry={() => void agents.refetch()} />
          ) : !list.length ? (
            <EmptyState title="No agents at this site">Enroll an agent to start monitoring devices here.</EmptyState>
          ) : (
            <Table>
              <THead>
                <TR>
                  <TH>Agent</TH>
                  <TH>Status</TH>
                  <TH>Version</TH>
                  <TH>Last seen</TH>
                  <TH className="text-right">Queue</TH>
                  {canManage && <TH><span className="sr-only">Actions</span></TH>}
                </TR>
              </THead>
              <TBody>
                {list.map((a) => (
                  <TR key={a.id}>
                    <TD>
                      <span className="font-medium">{a.name}</span>
                      <span className="block font-mono text-[11px] text-muted-foreground">{a.id}</span>
                    </TD>
                    <TD><AgentStatus a={a} /></TD>
                    <TD className="font-mono text-xs">{a.version || '—'}</TD>
                    <TD className="whitespace-nowrap text-xs" title={formatDateTime(a.last_seen)}>{formatRelative(a.last_seen)}</TD>
                    <TD className="text-right tabular-nums">{a.queue_depth}</TD>
                    {canManage && (
                      <TD className="text-right">
                        {a.status !== 'revoked' && (
                          <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setRevoking(a)}>
                            <ShieldOff /> Revoke
                          </Button>
                        )}
                      </TD>
                    )}
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </SheetBody>
      </SheetContent>
      {enrollOpen && <EnrollDialog site={site} onClose={() => setEnrollOpen(false)} />}
      <ReasonDialog
        open={!!revoking}
        onOpenChange={(o) => !o && setRevoking(null)}
        title={`Revoke agent ${revoking?.name ?? ''}`}
        description="The agent's token stops working immediately and it can no longer send data. This cannot be undone; the agent must be re-enrolled with a new code."
        confirmLabel="Revoke agent"
        onConfirm={(reason) => revoke.mutateAsync({ id: revoking!.id, reason })}
      />
    </Sheet>
  );
}

export default function SitesView() {
  const me = useSession();
  const manage = can(me, 'sites.manage');
  const q = useQuery({ queryKey: ['sites'], queryFn: api.sites, refetchInterval: 30_000 });
  const [editing, setEditing] = useState<Site | 'new' | null>(null);
  const [openSite, setOpenSite] = useState<string | null>(null);
  const current = q.data?.find((s) => s.id === openSite) ?? null;

  return (
    <div>
      <PageHeader
        title="Sites"
        description="Locations and their on-site agents."
        actions={
          manage && (
            <Button onClick={() => setEditing('new')}>
              <Plus /> New site
            </Button>
          )
        }
      />
      <Panel title={q.data ? `${q.data.length} site${q.data.length === 1 ? '' : 's'}` : 'Sites'}>
        <QueryView query={q} empty={<EmptyState title="No sites yet">{manage ? 'Create your first site to enroll an agent.' : 'No sites have been created.'}</EmptyState>}>
          {(rows) => (
            <Table>
              <THead>
                <TR>
                  <TH>Site</TH>
                  <TH>Status</TH>
                  <TH>Agents</TH>
                  <TH>Last seen</TH>
                  <TH>Time zone</TH>
                  {manage && <TH><span className="sr-only">Actions</span></TH>}
                </TR>
              </THead>
              <TBody>
                {rows.map((s) => (
                  <TR key={s.id}>
                    <TD>
                      <button type="button" className="font-medium text-primary hover:underline cursor-pointer" onClick={() => setOpenSite(s.id)}>
                        {s.name || s.id}
                      </button>
                      <span className="block text-xs text-muted-foreground">{s.address || s.id}</span>
                    </TD>
                    <TD>
                      <span className="inline-flex items-center gap-2 text-sm">
                        <ToneDot tone={s.agents === 0 ? 'unknown' : s.reachable ? 'good' : 'bad'} />
                        {s.agents === 0 ? 'No agent' : s.reachable ? 'Reachable' : 'Unreachable'}
                      </span>
                    </TD>
                    <TD className="tabular-nums">{s.agents}</TD>
                    <TD className="whitespace-nowrap text-xs" title={formatDateTime(s.last_seen)}>{formatRelative(s.last_seen)}</TD>
                    <TD className="text-xs">{s.timezone || '—'}</TD>
                    {manage && (
                      <TD className="text-right">
                        <Button size="sm" variant="ghost" onClick={() => setEditing(s)} aria-label={`Edit ${s.name}`}>
                          <Pencil />
                        </Button>
                      </TD>
                    )}
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </QueryView>
      </Panel>
      {editing && <SiteDialog site={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
      {current && <SiteDrawer site={current} onClose={() => setOpenSite(null)} />}
    </div>
  );
}
