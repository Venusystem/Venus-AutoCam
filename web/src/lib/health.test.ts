import { describe, expect, it } from 'vitest';
import { CHECK_META, HEALTH_META, countByHealth, healthMeta, isFault, sortDevicesByHealth, severityRank } from './health';
import type { Device, Health } from './types';

const dev = (name: string, health: Health): Device => ({
  site_id: 's', agent_id: 'a', device_id: name, name, kind: 'camera', parent_id: '', health, licensed: true, checks: [],
});

describe('health semantics', () => {
  it('only offline and degraded are faults', () => {
    const faults = (Object.keys(HEALTH_META) as Health[]).filter(isFault);
    expect(faults.sort()).toEqual(['degraded', 'offline']);
  });
  it('unverified and parent_unavailable are explicitly not faults and not "bad" tone', () => {
    for (const h of ['unverified', 'parent_unavailable'] as Health[]) {
      expect(HEALTH_META[h].fault).toBe(false);
      expect(HEALTH_META[h].tone).toBe('unknown');
      expect(HEALTH_META[h].description).toMatch(/not a/i);
    }
  });
  it('UNKNOWN / NOT_SUPPORTED checks are not faults', () => {
    expect(CHECK_META.UNKNOWN.fault).toBe(false);
    expect(CHECK_META.NOT_SUPPORTED.fault).toBe(false);
    expect(CHECK_META.FAIL.fault).toBe(true);
  });
  it('unknown health values degrade gracefully', () => {
    expect(healthMeta('weird').label).toBe('weird');
  });
  it('sorts worst first and counts', () => {
    const list = [dev('b', 'healthy'), dev('a', 'unverified'), dev('c', 'offline'), dev('d', 'healthy')];
    expect(sortDevicesByHealth(list).map((d) => d.name)).toEqual(['c', 'a', 'b', 'd']);
    const c = countByHealth(list);
    expect(c.healthy).toBe(2);
    expect(c.offline).toBe(1);
    expect(c.degraded).toBe(0);
  });
  it('severity rank', () => {
    expect(severityRank('critical')).toBeLessThan(severityRank('info'));
    expect(severityRank('nope')).toBe(4);
  });
});
