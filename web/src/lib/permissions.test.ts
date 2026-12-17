import { describe, expect, it } from 'vitest';
import { PERMISSIONS, allPermissions, can, groupPermissions, menuAllows } from './permissions';

describe('permissions', () => {
  it('can()', () => {
    expect(can({ permissions: ['incidents.manage'] }, 'incidents.manage')).toBe(true);
    expect(can({ permissions: ['incidents.view'] }, 'incidents.manage')).toBe(false);
    expect(can(null, 'dashboard.view')).toBe(false);
  });
  it('static list mirrors the contract', () => {
    expect(PERMISSIONS).toHaveLength(19);
    expect(PERMISSIONS).toContain('company.manage');
  });
  it('union with roles', () => {
    const all = allPermissions([{ permissions: ['custom.thing', 'sites.view'] }]);
    expect(all).toContain('custom.thing');
    expect(all.filter((p) => p === 'sites.view')).toHaveLength(1);
  });
  it('groups by prefix', () => {
    const g = groupPermissions(['sites.manage', 'sites.view', 'audit.view', 'odd']);
    expect(g).toEqual([
      { group: 'audit', permissions: ['audit.view'] },
      { group: 'other', permissions: ['odd'] },
      { group: 'sites', permissions: ['sites.manage', 'sites.view'] },
    ]);
  });
  it('menuAllows', () => {
    expect(menuAllows({ menu: [{ id: 'sites', label: 'Sites', icon: 'map' }] }, 'sites')).toBe(true);
    expect(menuAllows({ menu: [] }, 'sites')).toBe(false);
  });
});
