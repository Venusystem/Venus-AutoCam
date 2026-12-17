import { describe, expect, it } from 'vitest';
import {
  formatBytes,
  formatDuration,
  formatMicros,
  formatPercent,
  formatRelative,
  humanize,
  localInputToRFC3339,
  toDateInput,
  usagePercent,
  formatDateTime,
} from './format';

describe('formatDuration', () => {
  it.each([
    [0, '0s'],
    [45, '45s'],
    [60, '1m'],
    [200, '3m 20s'],
    [3600, '1h'],
    [7500, '2h 5m'],
    [86400, '1d'],
    [3 * 86400 + 4 * 3600 + 59, '3d 4h'],
    [59.9, '59s'],
  ])('%s → %s', (s, out) => expect(formatDuration(s)).toBe(out));
  it('handles invalid', () => {
    expect(formatDuration(-1)).toBe('—');
    expect(formatDuration(Number.NaN)).toBe('—');
    expect(formatDuration(null)).toBe('—');
  });
});

describe('formatRelative', () => {
  const now = new Date('2026-01-01T12:00:00Z');
  it('past', () => {
    expect(formatRelative('2026-01-01T11:59:50Z', now)).toBe('just now');
    expect(formatRelative('2026-01-01T11:55:00Z', now)).toBe('5 min ago');
    expect(formatRelative('2026-01-01T09:00:00Z', now)).toBe('3 h ago');
    expect(formatRelative('2025-12-30T12:00:00Z', now)).toBe('2 d ago');
  });
  it('future and null', () => {
    expect(formatRelative('2026-01-01T16:00:00Z', now)).toBe('in 4 h');
    expect(formatRelative(null, now)).toBe('never');
    expect(formatRelative('garbage', now)).toBe('never');
  });
});

describe('misc formatting', () => {
  it('percent', () => {
    expect(formatPercent(99.456)).toBe('99.5%');
    expect(formatPercent(null)).toBe('—');
  });
  it('bytes', () => {
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(1536)).toBe('1.5 KB');
    expect(formatBytes(5 * 1024 ** 3)).toBe('5.0 GB');
    expect(formatBytes(-1)).toBe('—');
  });
  it('micros', () => {
    expect(formatMicros(12500)).toMatch(/0[.,]0125/);
    expect(formatMicros(2_000_000)).toMatch(/2[.,]00/);
  });
  it('dates', () => {
    expect(formatDateTime(null)).toBe('—');
    expect(formatDateTime('not a date')).toBe('—');
    expect(formatDateTime('2026-01-01T12:00:00Z', 'en-GB', 'UTC')).toContain('2026');
    expect(toDateInput(new Date(2026, 0, 5))).toBe('2026-01-05');
    expect(localInputToRFC3339('nope')).toBeNull();
    expect(localInputToRFC3339('2026-01-05T10:00')).toMatch(/Z$/);
  });
  it('usagePercent', () => {
    expect(usagePercent(5, 10)).toBe(50);
    expect(usagePercent(15, 10)).toBe(100);
    expect(usagePercent(1, 0)).toBeNull();
  });
  it('humanize', () => {
    expect(humanize('parent_unavailable')).toBe('Parent unavailable');
    expect(humanize('daily-health')).toBe('Daily health');
  });
});
