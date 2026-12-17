import type { Me, Role } from './types';

/** Static mirror of metadata/permissions.json (contract). The roles editor uses the
 * union of this list and every permission seen in /v1/roles. */
export const PERMISSIONS = [
  'dashboard.view',
  'sites.view',
  'sites.manage',
  'agents.view',
  'agents.manage',
  'devices.view',
  'incidents.view',
  'incidents.manage',
  'maintenance.view',
  'maintenance.manage',
  'notifications.view',
  'notifications.manage',
  'reports.view',
  'users.view',
  'users.manage',
  'roles.manage',
  'audit.view',
  'subscription.view',
  'company.manage',
] as const;

export type Permission = (typeof PERMISSIONS)[number];

export function can(me: Pick<Me, 'permissions'> | null | undefined, perm: string): boolean {
  return !!me && me.permissions.includes(perm);
}

/** Union of static + role-derived permissions, sorted, deduplicated. */
export function allPermissions(roles: Pick<Role, 'permissions'>[] = []): string[] {
  const set = new Set<string>(PERMISSIONS);
  for (const r of roles) for (const p of r.permissions) set.add(p);
  return [...set].sort();
}

/** Group permission strings by prefix before the first dot. Groups and members sorted. */
export function groupPermissions(perms: string[]): { group: string; permissions: string[] }[] {
  const m = new Map<string, string[]>();
  for (const p of perms) {
    const g = p.includes('.') ? p.slice(0, p.indexOf('.')) : 'other';
    const arr = m.get(g) ?? [];
    if (!arr.includes(p)) arr.push(p);
    m.set(g, arr);
  }
  return [...m.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([group, permissions]) => ({ group, permissions: permissions.sort() }));
}

/** The menu id is valid only if the server sent it in me.menu. */
export function menuAllows(me: Pick<Me, 'menu'> | null | undefined, id: string): boolean {
  return !!me && me.menu.some((m) => m.id === id);
}
