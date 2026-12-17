// Pure formatting helpers. All inputs are RFC3339 UTC strings from the API.

const dash = '—';

function toDate(v: string | null | undefined): Date | null {
  if (!v) return null;
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? null : d;
}

/** Locale date+time, or an em dash for null/invalid. */
export function formatDateTime(v: string | null | undefined, locale?: string, timeZone?: string): string {
  const d = toDate(v);
  if (!d) return dash;
  return d.toLocaleString(locale, { dateStyle: 'medium', timeStyle: 'short', timeZone });
}

export function formatDate(v: string | null | undefined, locale?: string, timeZone?: string): string {
  const d = toDate(v);
  if (!d) return dash;
  return d.toLocaleDateString(locale, { dateStyle: 'medium', timeZone });
}

/** Compact human duration: 0s, 45s, 3m 20s, 2h 5m, 3d 4h. Negative/NaN → em dash. */
export function formatDuration(totalSeconds: number | null | undefined): string {
  if (totalSeconds === null || totalSeconds === undefined || !Number.isFinite(totalSeconds) || totalSeconds < 0) return dash;
  const s = Math.floor(totalSeconds);
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (d > 0) return h ? `${d}d ${h}h` : `${d}d`;
  if (h > 0) return m ? `${h}h ${m}m` : `${h}h`;
  if (m > 0) return sec ? `${m}m ${sec}s` : `${m}m`;
  return `${sec}s`;
}

/** "just now", "5 min ago", "3 h ago", "2 d ago", or "in 4 h" for future times. */
export function formatRelative(v: string | null | undefined, now: Date = new Date()): string {
  const d = toDate(v);
  if (!d) return 'never';
  const diff = Math.round((now.getTime() - d.getTime()) / 1000);
  const future = diff < 0;
  const a = Math.abs(diff);
  if (a < 45) return future ? 'in a moment' : 'just now';
  let txt: string;
  if (a < 3600) txt = `${Math.round(a / 60)} min`;
  else if (a < 86400) txt = `${Math.round(a / 3600)} h`;
  else txt = `${Math.round(a / 86400)} d`;
  return future ? `in ${txt}` : `${txt} ago`;
}

export function formatPercent(v: number | null | undefined, digits = 1): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return dash;
  return `${v.toFixed(digits)}%`;
}

/** Binary-ish byte formatting: 1536 → "1.5 KB". */
export function formatBytes(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n) || n < 0) return dash;
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`;
}

/** cost_micros → currency-neutral amount with up to 4 decimals (e.g. 12500 → "0.0125"). */
export function formatMicros(micros: number | null | undefined): string {
  if (micros === null || micros === undefined || !Number.isFinite(micros)) return dash;
  const v = micros / 1_000_000;
  return v.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 });
}

export function formatNumber(n: number | null | undefined): string {
  if (n === null || n === undefined || !Number.isFinite(n)) return dash;
  return n.toLocaleString();
}

/** YYYY-MM-DD in local time, for <input type=date>. */
export function toDateInput(d: Date): string {
  const p = (x: number) => String(x).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

/** YYYY-MM-DDTHH:mm in local time, for <input type=datetime-local>. */
export function toDateTimeInput(d: Date): string {
  const p = (x: number) => String(x).padStart(2, '0');
  return `${toDateInput(d)}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** Local datetime-local value → RFC3339 UTC. Returns null when invalid. */
export function localInputToRFC3339(v: string): string | null {
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? null : d.toISOString();
}

/** YYYY-MM for the given date (local). */
export function toMonthInput(d: Date): string {
  return toDateInput(d).slice(0, 7);
}

/** Usage ratio 0..100 clamped; limit <= 0 means unlimited → null. */
export function usagePercent(used: number, limit: number): number | null {
  if (!Number.isFinite(limit) || limit <= 0) return null;
  return Math.max(0, Math.min(100, (used / limit) * 100));
}

/** Title-cases snake/kebab identifiers: "parent_unavailable" → "Parent unavailable". */
export function humanize(id: string): string {
  const s = id.replace(/[_-]+/g, ' ').trim();
  return s.charAt(0).toUpperCase() + s.slice(1).toLowerCase();
}
