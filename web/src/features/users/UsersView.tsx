import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Lock, Pencil, Plus, UserPlus } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { allPermissions, can, groupPermissions } from '@/lib/permissions';
import { useAction, useSession } from '@/lib/session';
import { formatDateTime, formatRelative, humanize } from '@/lib/format';
import type { Role, User, UserCreateResponse } from '@/lib/types';
import { EmptyState, ErrorState, PageHeader, Panel, QueryView, SecretOnce, TableSkeleton } from '@/components/common';
import { Confirm } from '@/components/confirm';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, NativeSelect } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';

function InviteDialog({ roles, onClose }: { roles: Role[]; onClose: () => void }) {
  const ids = { email: useId(), name: useId(), role: useId() };
  const [form, setForm] = useState({ email: '', name: '', role_id: roles.find((r) => !r.system)?.id ?? roles[0]?.id ?? '' });
  const [result, setResult] = useState<UserCreateResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const create = useAction(() => api.createUser({ email: form.email.trim(), name: form.name.trim(), role_id: form.role_id }), {
    invalidate: [['users']],
    silentError: true,
  });
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent onInteractOutside={(e) => result && e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Invite user</DialogTitle>
          <DialogDescription>New accounts receive a temporary password and must change it at first sign-in.</DialogDescription>
        </DialogHeader>
        {result ? (
          <>
            {result.temporary_password ? (
              <SecretOnce label="Temporary password" value={result.temporary_password} note={`Share it securely with ${form.email}.`} />
            ) : (
              <p className="text-sm">
                {form.email} already has a Venus Guard account and has been added to this company. They can sign in with their existing password.
              </p>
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
              if (!form.role_id) return setError('Choose a role.');
              try {
                setResult(await create.mutateAsync(undefined));
              } catch (err) {
                setError(errorMessage(err));
              }
            }}
          >
            <Field label="Email" htmlFor={ids.email}>
              <Input id={ids.email} type="email" required value={form.email} onChange={(e) => setForm({ ...form, email: e.target.value })} autoComplete="off" />
            </Field>
            <Field label="Full name" htmlFor={ids.name}>
              <Input id={ids.name} required value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
            </Field>
            <Field label="Role" htmlFor={ids.role}>
              <NativeSelect id={ids.role} value={form.role_id} onChange={(e) => setForm({ ...form, role_id: e.target.value })} required>
                {roles.map((r) => (
                  <option key={r.id} value={r.id}>{r.name}</option>
                ))}
              </NativeSelect>
            </Field>
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>Cancel</Button>
              <Button type="submit" disabled={create.isPending}><UserPlus /> {create.isPending ? 'Inviting…' : 'Invite'}</Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

function UsersTab({ roles }: { roles: Role[] }) {
  const me = useSession();
  const manage = can(me, 'users.manage');
  const q = useQuery({ queryKey: ['users'], queryFn: api.users });
  const [inviting, setInviting] = useState(false);
  const update = useAction((v: { id: string; role_id?: string; status?: 'active' | 'disabled' }) => api.updateUser(v.id, { role_id: v.role_id, status: v.status }), {
    invalidate: [['users']],
    success: 'User updated',
  });
  return (
    <Panel title="Users" actions={manage && <Button size="sm" onClick={() => setInviting(true)}><Plus /> Invite user</Button>}>
      <QueryView query={q} empty={<EmptyState title="No users" />}>
        {(rows) => (
          <Table>
            <THead>
              <TR>
                <TH>User</TH>
                <TH>Role</TH>
                <TH>Status</TH>
                <TH>Last sign-in</TH>
                {manage && <TH><span className="sr-only">Actions</span></TH>}
              </TR>
            </THead>
            <TBody>
              {rows.map((u: User) => {
                const self = u.id === me.user.id;
                return (
                  <TR key={u.id}>
                    <TD>
                      <span className="font-medium">{u.name || u.email}</span>
                      {self && <span className="ml-1 text-xs text-muted-foreground">(you)</span>}
                      <span className="block text-xs text-muted-foreground">{u.email}</span>
                    </TD>
                    <TD>
                      {manage && !self ? (
                        <NativeSelect
                          aria-label={`Role for ${u.email}`}
                          className="h-8 w-44"
                          value={u.role_id}
                          disabled={update.isPending}
                          onChange={(e) => update.mutate({ id: u.id, role_id: e.target.value })}
                        >
                          {!roles.some((r) => r.id === u.role_id) && <option value={u.role_id}>{u.role_name}</option>}
                          {roles.map((r) => (
                            <option key={r.id} value={r.id}>{r.name}</option>
                          ))}
                        </NativeSelect>
                      ) : (
                        u.role_name
                      )}
                    </TD>
                    <TD><Badge tone={u.status === 'active' ? 'good' : 'neutral'}>{humanize(u.status)}</Badge></TD>
                    <TD className="whitespace-nowrap text-xs" title={formatDateTime(u.last_login)}>{u.last_login ? formatRelative(u.last_login) : 'Never'}</TD>
                    {manage && (
                      <TD className="text-right">
                        {!self &&
                          (u.status === 'disabled' ? (
                            <Button size="sm" variant="outline" onClick={() => update.mutate({ id: u.id, status: 'active' })}>Enable</Button>
                          ) : (
                            <Confirm
                              trigger={<Button size="sm" variant="ghost" className="text-destructive">Disable</Button>}
                              title={`Disable ${u.name || u.email}?`}
                              description="They will be signed out and can no longer access this company. You can re-enable them later."
                              confirmLabel="Disable user"
                              onConfirm={() => update.mutate({ id: u.id, status: 'disabled' })}
                            />
                          ))}
                      </TD>
                    )}
                  </TR>
                );
              })}
            </TBody>
          </Table>
        )}
      </QueryView>
      {inviting && <InviteDialog roles={roles} onClose={() => setInviting(false)} />}
    </Panel>
  );
}

function RoleDialog({ role, roles, onClose }: { role: Role | null; roles: Role[]; onClose: () => void }) {
  const nameId = useId();
  const readOnly = !!role?.system;
  const [name, setName] = useState(role?.name ?? '');
  const [perms, setPerms] = useState<Set<string>>(new Set(role?.permissions ?? ['dashboard.view']));
  const [error, setError] = useState<string | null>(null);
  const groups = useMemo(() => groupPermissions(allPermissions(roles)), [roles]);
  const save = useAction(
    () => (role ? api.updateRole(role.id, { name: name.trim(), permissions: [...perms].sort() }) : api.createRole({ name: name.trim(), permissions: [...perms].sort() })),
    { invalidate: [['roles'], ['users'], ['me']], success: role ? 'Role saved' : 'Role created', silentError: true },
  );
  const toggle = (p: string, on: boolean) => {
    const next = new Set(perms);
    if (on) next.add(p);
    else next.delete(p);
    setPerms(next);
  };
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent wide>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (readOnly) return onClose();
            if (!name.trim()) return setError('Role name is required.');
            try {
              await save.mutateAsync(undefined);
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>{role ? (readOnly ? role.name : `Edit ${role.name}`) : 'New role'}</DialogTitle>
            <DialogDescription>
              {readOnly ? 'System roles are managed by ATOVA and cannot be changed.' : 'Choose what members with this role can see and do.'}
            </DialogDescription>
          </DialogHeader>
          <Field label="Role name" htmlFor={nameId}>
            <Input id={nameId} value={name} onChange={(e) => setName(e.target.value)} disabled={readOnly} required maxLength={60} />
          </Field>
          <fieldset className="grid gap-3 sm:grid-cols-2" disabled={readOnly}>
            <legend className="mb-2 text-sm font-medium">Permissions ({perms.size})</legend>
            {groups.map((g) => (
              <div key={g.group} className="rounded-md border p-3">
                <p className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{humanize(g.group)}</p>
                <div className="grid gap-2">
                  {g.permissions.map((p) => {
                    const id = `perm-${p}`;
                    return (
                      <div key={p} className="flex items-center gap-2">
                        <Checkbox id={id} checked={perms.has(p)} onCheckedChange={(c) => toggle(p, c === true)} disabled={readOnly} />
                        <Label htmlFor={id} className="font-mono text-xs font-normal">{p}</Label>
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
          </fieldset>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>{readOnly ? 'Close' : 'Cancel'}</Button>
            {!readOnly && <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Saving…' : 'Save role'}</Button>}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RolesTab({ q }: { q: ReturnType<typeof useRolesQuery> }) {
  const me = useSession();
  const manage = can(me, 'roles.manage');
  const [editing, setEditing] = useState<Role | 'new' | null>(null);
  return (
    <Panel title="Roles" actions={manage && <Button size="sm" onClick={() => setEditing('new')}><Plus /> New role</Button>}>
      <QueryView query={q} empty={<EmptyState title="No roles" />}>
        {(rows) => (
          <Table>
            <THead>
              <TR>
                <TH>Role</TH>
                <TH>Permissions</TH>
                <TH><span className="sr-only">Actions</span></TH>
              </TR>
            </THead>
            <TBody>
              {rows.map((r) => (
                <TR key={r.id}>
                  <TD className="font-medium whitespace-nowrap">
                    {r.name}
                    {r.system && <Badge tone="neutral" className="ml-2"><Lock /> System</Badge>}
                  </TD>
                  <TD className="text-xs text-muted-foreground">{r.permissions.length} — {r.permissions.slice(0, 6).join(', ')}{r.permissions.length > 6 ? '…' : ''}</TD>
                  <TD className="text-right">
                    <Button size="sm" variant="ghost" onClick={() => setEditing(r)} aria-label={`${manage && !r.system ? 'Edit' : 'View'} role ${r.name}`}>
                      <Pencil /> {manage && !r.system ? 'Edit' : 'View'}
                    </Button>
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </QueryView>
      {editing && <RoleDialog role={editing === 'new' ? null : editing} roles={q.data ?? []} onClose={() => setEditing(null)} />}
    </Panel>
  );
}

function useRolesQuery() {
  return useQuery({ queryKey: ['roles'], queryFn: api.roles });
}

export default function UsersView() {
  const roles = useRolesQuery();
  return (
    <div>
      <PageHeader title="Users & roles" description="Who can access this company and what they can do." />
      <Tabs defaultValue="users">
        <TabsList>
          <TabsTrigger value="users">Users</TabsTrigger>
          <TabsTrigger value="roles">Roles</TabsTrigger>
        </TabsList>
        <TabsContent value="users">
          {roles.isError ? <ErrorState error={roles.error} /> : roles.isPending ? <TableSkeleton /> : <UsersTab roles={roles.data} />}
        </TabsContent>
        <TabsContent value="roles">
          <RolesTab q={roles} />
        </TabsContent>
      </Tabs>
    </div>
  );
}
