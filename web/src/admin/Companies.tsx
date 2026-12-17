import { useId, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Building2, LogIn, MoreHorizontal, Plus } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { setSession, useAction } from '@/lib/session';
import { navigate } from '@/lib/router';
import { formatDate, formatDateTime, humanize } from '@/lib/format';
import type { AdminCompany, AdminCompanyCreate, AdminCompanyCreateResponse, CompanyStatus, Package } from '@/lib/types';
import { EmptyState, Panel, QueryView, SecretOnce } from '@/components/common';
import { ReasonDialog } from '@/components/reason-dialog';
import { toast } from '@/components/toast';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input, NativeSelect } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

const STATUS_TONE: Record<CompanyStatus, 'good' | 'warn' | 'bad'> = { active: 'good', grace: 'warn', suspended: 'bad' };

function slugify(s: string) {
  return s.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 48);
}

function CreateCompanyDialog({ packages, onClose }: { packages: Package[]; onClose: () => void }) {
  const ids = { id: useId(), name: useId(), slug: useId(), pkg: useId(), email: useId(), admin: useId() };
  const [form, setForm] = useState<AdminCompanyCreate>({ id: '', name: '', slug: '', package_id: packages[0]?.id ?? '', admin_email: '', admin_name: '' });
  const [idTouched, setIdTouched] = useState(false);
  const [result, setResult] = useState<AdminCompanyCreateResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const create = useAction((b: AdminCompanyCreate) => api.admin.createCompany(b), { invalidate: [['admin', 'companies'], ['admin', 'overview']], silentError: true });
  const set = (k: keyof AdminCompanyCreate) => (e: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>) => setForm({ ...form, [k]: e.target.value });

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent onInteractOutside={(e) => result && e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Create company</DialogTitle>
          <DialogDescription>Creates the tenant and its first administrator account.</DialogDescription>
        </DialogHeader>
        {result ? (
          <>
            <p className="text-sm">
              Company <code>{result.company_id}</code> created. Administrator user <code>{result.admin_user_id}</code>.
            </p>
            {result.temporary_password ? (
              <SecretOnce label="Temporary admin password" value={result.temporary_password} note={`Send it securely to ${form.admin_email}. They must change it at first sign-in.`} />
            ) : (
              <p className="text-sm text-muted-foreground">{form.admin_email} already had an account and was added as administrator.</p>
            )}
            <DialogFooter>
              <Button onClick={onClose}>Done</Button>
            </DialogFooter>
          </>
        ) : (
          <form
            className="grid gap-4"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!form.package_id) return setError('Choose a package.');
              try {
                setResult(await create.mutateAsync({ ...form, slug: form.slug?.trim() || undefined }));
              } catch (err) {
                setError(errorMessage(err));
              }
            }}
          >
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Company name" htmlFor={ids.name}>
                <Input
                  id={ids.name}
                  required
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value, id: idTouched ? form.id : slugify(e.target.value), slug: idTouched ? form.slug : slugify(e.target.value) })}
                />
              </Field>
              <Field label="Company ID" htmlFor={ids.id} hint="Permanent identifier">
                <Input id={ids.id} required value={form.id} onChange={(e) => { setIdTouched(true); set('id')(e); }} pattern="[A-Za-z0-9][A-Za-z0-9._\-]{0,63}" />
              </Field>
              <Field label="Slug (optional)" htmlFor={ids.slug}>
                <Input id={ids.slug} value={form.slug} onChange={(e) => { setIdTouched(true); set('slug')(e); }} />
              </Field>
              <Field label="Package" htmlFor={ids.pkg}>
                <NativeSelect id={ids.pkg} value={form.package_id} onChange={set('package_id')} required>
                  {!packages.length && <option value="">No packages defined</option>}
                  {packages.map((p) => (
                    <option key={p.id} value={p.id}>{p.name}</option>
                  ))}
                </NativeSelect>
              </Field>
              <Field label="Admin name" htmlFor={ids.admin}>
                <Input id={ids.admin} required value={form.admin_name} onChange={set('admin_name')} />
              </Field>
              <Field label="Admin email" htmlFor={ids.email}>
                <Input id={ids.email} type="email" required value={form.admin_email} onChange={set('admin_email')} />
              </Field>
            </div>
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>Cancel</Button>
              <Button type="submit" disabled={create.isPending}><Building2 /> {create.isPending ? 'Creating…' : 'Create company'}</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

function PackageDialog({ company, packages, onClose }: { company: AdminCompany; packages: Package[]; onClose: () => void }) {
  const id = useId();
  const [pkg, setPkg] = useState(company.package_id);
  const [error, setError] = useState<string | null>(null);
  const save = useAction(() => api.admin.setPackage(company.id, { package_id: pkg }), { invalidate: [['admin', 'companies']], success: 'Package changed', silentError: true });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <form className="grid gap-4" onSubmit={async (e) => {
          e.preventDefault();
          try {
            await save.mutateAsync(undefined);
            onClose();
          } catch (err) {
            setError(errorMessage(err));
          }
        }}>
          <DialogHeader>
            <DialogTitle>Change package — {company.name}</DialogTitle>
            <DialogDescription>Limits apply immediately. Devices above a lower limit become unlicensed.</DialogDescription>
          </DialogHeader>
          <Field label="Package" htmlFor={id} error={error}>
            <NativeSelect id={id} value={pkg} onChange={(e) => setPkg(e.target.value)}>
              {!packages.some((p) => p.id === company.package_id) && <option value={company.package_id}>{company.package_id}</option>}
              {packages.map((p) => (
                <option key={p.id} value={p.id}>{p.name} ({p.limits.cameras} cameras, {p.limits.sites} sites)</option>
              ))}
            </NativeSelect>
          </Field>
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={save.isPending || pkg === company.package_id}>Save</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function AccessDialog({ company, onClose }: { company: AdminCompany; onClose: () => void }) {
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Access {company.name}</DialogTitle>
          <DialogDescription>
            Opens this company's portal in support mode. This only works while the customer has an active support grant
            (issued by a company administrator under Settings → Support access). The access is time-limited and audited in both
            the platform and the customer's audit logs.
          </DialogDescription>
        </DialogHeader>
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button
            disabled={busy}
            onClick={async () => {
              setBusy(true);
              setError(null);
              try {
                const me = await api.admin.access(company.id);
                setSession(qc, me);
                navigate({ portal: 'company', view: me.menu[0]?.id ?? 'dashboard' });
                toast(`Support session opened for ${company.name}`);
              } catch (err) {
                setError(errorMessage(err));
                setBusy(false);
              }
            }}
          >
            <LogIn /> {busy ? 'Opening…' : 'Access company'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type StatusChange = { company: AdminCompany; status: CompanyStatus };

export function Companies() {
  const q = useQuery({ queryKey: ['admin', 'companies'], queryFn: api.admin.companies });
  const packages = useQuery({ queryKey: ['admin', 'packages'], queryFn: api.admin.packages });
  const [creating, setCreating] = useState(false);
  const [statusChange, setStatusChange] = useState<StatusChange | null>(null);
  const [graceDays, setGraceDays] = useState(14);
  const [pkgFor, setPkgFor] = useState<AdminCompany | null>(null);
  const [accessFor, setAccessFor] = useState<AdminCompany | null>(null);
  const graceId = useId();
  const setStatus = useAction(
    (v: { id: string; status: CompanyStatus; reason: string; grace_days?: number }) => api.admin.setStatus(v.id, { status: v.status, reason: v.reason, grace_days: v.grace_days }),
    { invalidate: [['admin', 'companies'], ['admin', 'overview']], success: 'Company status changed', silentError: true },
  );
  const pkgName = (id: string) => packages.data?.find((p) => p.id === id)?.name ?? id;

  return (
    <Panel title="Companies" actions={<Button size="sm" onClick={() => setCreating(true)} disabled={!packages.data}><Plus /> Create company</Button>}>
      <QueryView query={q} empty={<EmptyState title="No companies yet" />}>
        {(rows) => (
          <Table>
            <THead>
              <TR>
                <TH>Company</TH>
                <TH>Status</TH>
                <TH>Package</TH>
                <TH className="text-right">Sites</TH>
                <TH className="text-right">Agents</TH>
                <TH className="text-right">Cameras</TH>
                <TH>Created</TH>
                <TH><span className="sr-only">Actions</span></TH>
              </TR>
            </THead>
            <TBody>
              {rows.map((c) => (
                <TR key={c.id}>
                  <TD>
                    <span className="font-medium">{c.name}</span>
                    <span className="block font-mono text-[11px] text-muted-foreground">{c.id}{c.slug && c.slug !== c.id ? ` · ${c.slug}` : ''}</span>
                  </TD>
                  <TD>
                    <Badge tone={STATUS_TONE[c.status] ?? 'neutral'}>{humanize(c.status)}</Badge>
                    {c.status === 'grace' && c.grace_until && <span className="block text-[11px] text-muted-foreground">until {formatDateTime(c.grace_until)}</span>}
                  </TD>
                  <TD className="text-sm">{pkgName(c.package_id)}</TD>
                  <TD className="text-right tabular-nums">{c.sites}</TD>
                  <TD className="text-right tabular-nums">{c.agents}</TD>
                  <TD className="text-right tabular-nums">{c.cameras}</TD>
                  <TD className="whitespace-nowrap text-xs">{formatDate(c.created_at)}</TD>
                  <TD className="text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button size="icon" variant="ghost" aria-label={`Actions for ${c.name}`}><MoreHorizontal /></Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuLabel>{c.name}</DropdownMenuLabel>
                        <DropdownMenuItem onSelect={() => setAccessFor(c)}><LogIn /> Access company…</DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => setPkgFor(c)}>Change package…</DropdownMenuItem>
                        <DropdownMenuSeparator />
                        {c.status !== 'active' && <DropdownMenuItem onSelect={() => setStatusChange({ company: c, status: 'active' })}>Activate…</DropdownMenuItem>}
                        {c.status !== 'grace' && <DropdownMenuItem onSelect={() => setStatusChange({ company: c, status: 'grace' })}>Start grace period…</DropdownMenuItem>}
                        {c.status !== 'suspended' && (
                          <DropdownMenuItem className="text-destructive" onSelect={() => setStatusChange({ company: c, status: 'suspended' })}>Suspend…</DropdownMenuItem>
                        )}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </QueryView>
      {creating && packages.data && <CreateCompanyDialog packages={packages.data} onClose={() => setCreating(false)} />}
      {pkgFor && <PackageDialog company={pkgFor} packages={packages.data ?? []} onClose={() => setPkgFor(null)} />}
      {accessFor && <AccessDialog company={accessFor} onClose={() => setAccessFor(null)} />}
      <ReasonDialog
        open={!!statusChange}
        onOpenChange={(o) => !o && setStatusChange(null)}
        destructive={statusChange?.status === 'suspended'}
        title={statusChange ? `${statusChange.status === 'active' ? 'Activate' : statusChange.status === 'grace' ? 'Start grace period for' : 'Suspend'} ${statusChange.company.name}` : ''}
        description={
          statusChange?.status === 'suspended'
            ? 'Users lose access to the portal and agent uploads are rejected (agents keep buffering locally). Notifications stop.'
            : statusChange?.status === 'grace'
              ? 'The company keeps full service and sees a renewal banner until the grace period ends.'
              : 'Restores full service for this company.'
        }
        extra={
          statusChange?.status === 'grace' && (
            <Field label="Grace period (days)" htmlFor={graceId}>
              <Input id={graceId} type="number" min={1} max={90} value={graceDays} onChange={(e) => setGraceDays(Number(e.target.value))} />
            </Field>
          )
        }
        confirmLabel={statusChange?.status === 'suspended' ? 'Suspend company' : 'Confirm'}
        onConfirm={(reason) =>
          setStatus.mutateAsync({
            id: statusChange!.company.id,
            status: statusChange!.status,
            reason,
            grace_days: statusChange!.status === 'grace' ? graceDays : undefined,
          })
        }
      />
    </Panel>
  );
}
