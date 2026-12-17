import type { CheckStatus, Device, Health, IncidentState, Severity } from './types';

export type Tone = 'good' | 'bad' | 'warn' | 'unknown' | 'neutral' | 'info';

/**
 * Health semantics (contract):
 *  - healthy: all supported checks pass
 *  - offline / degraded: a real FAULT was observed
 *  - unverified: the cloud cannot verify (UNKNOWN / NOT_SUPPORTED) — NOT a fault
 *  - parent_unavailable: parent NVR/agent is down, device state cannot be observed — NOT a fault of the device
 *  - unlicensed: outside subscription limits, not monitored
 */
export const HEALTH_META: Record<Health, { label: string; tone: Tone; fault: boolean; description: string }> = {
  healthy: { label: 'Healthy', tone: 'good', fault: false, description: 'All supported checks pass.' },
  offline: { label: 'Offline', tone: 'bad', fault: true, description: 'Device is not reachable — fault.' },
  degraded: { label: 'Degraded', tone: 'warn', fault: true, description: 'A check failed (e.g. recording or storage) — fault.' },
  unverified: {
    label: 'Unverified',
    tone: 'unknown',
    fault: false,
    description: 'Not a fault: state could not be verified (unknown or not supported by this device).',
  },
  parent_unavailable: {
    label: 'Parent unavailable',
    tone: 'unknown',
    fault: false,
    description: 'Not a device fault: the parent NVR or site agent is unreachable, so this device cannot be observed.',
  },
  unlicensed: {
    label: 'Unlicensed',
    tone: 'neutral',
    fault: false,
    description: 'Not monitored: outside your subscription limits.',
  },
};

export const HEALTH_ORDER: Health[] = ['offline', 'degraded', 'parent_unavailable', 'unverified', 'unlicensed', 'healthy'];

export function healthMeta(h: string) {
  return HEALTH_META[h as Health] ?? { label: h, tone: 'neutral' as Tone, fault: false, description: '' };
}

export function isFault(h: Health): boolean {
  return HEALTH_META[h]?.fault ?? false;
}

export const CHECK_META: Record<CheckStatus, { label: string; tone: Tone; fault: boolean }> = {
  PASS: { label: 'Pass', tone: 'good', fault: false },
  FAIL: { label: 'Fault', tone: 'bad', fault: true },
  UNKNOWN: { label: 'Unknown', tone: 'unknown', fault: false },
  NOT_SUPPORTED: { label: 'Not supported', tone: 'unknown', fault: false },
};

export function checkMeta(s: string) {
  return CHECK_META[s as CheckStatus] ?? { label: s, tone: 'neutral' as Tone, fault: false };
}

export const INCIDENT_STATES: IncidentState[] = [
  'suspected',
  'confirmed',
  'acknowledged',
  'assigned',
  'maintenance',
  'recovering',
  'resolved',
];

export const STATE_TONE: Record<IncidentState, Tone> = {
  suspected: 'warn',
  confirmed: 'bad',
  acknowledged: 'info',
  assigned: 'info',
  maintenance: 'neutral',
  recovering: 'good',
  resolved: 'good',
};

export const SEVERITIES: Severity[] = ['critical', 'major', 'minor', 'info'];
export const SEVERITY_TONE: Record<Severity, Tone> = { critical: 'bad', major: 'warn', minor: 'info', info: 'neutral' };

export function severityRank(s: string): number {
  const i = SEVERITIES.indexOf(s as Severity);
  return i < 0 ? SEVERITIES.length : i;
}

export function isOpenIncident(state: IncidentState): boolean {
  return state !== 'resolved';
}

/** Sort devices worst-first, then by name. Does not mutate. */
export function sortDevicesByHealth(devices: Device[]): Device[] {
  return [...devices].sort((a, b) => {
    const d = HEALTH_ORDER.indexOf(a.health) - HEALTH_ORDER.indexOf(b.health);
    return d !== 0 ? d : a.name.localeCompare(b.name);
  });
}

export function countByHealth(devices: Device[]): Record<Health, number> {
  const out = Object.fromEntries(HEALTH_ORDER.map((h) => [h, 0])) as Record<Health, number>;
  for (const d of devices) if (d.health in out) out[d.health]++;
  return out;
}
