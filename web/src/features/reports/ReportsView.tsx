import { useId, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Download, FileSpreadsheet, FileText, Play } from 'lucide-react';
import { api, reportUrl } from '@/lib/api';
import { formatDate, humanize, toDateInput } from '@/lib/format';
import { REPORT_KINDS, type ReportFormat, type ReportKind } from '@/lib/types';
import { EmptyState, ErrorState, PageHeader, Panel, TableSkeleton } from '@/components/common';
import { Button, buttonVariants } from '@/components/ui/button';
import { Input, NativeSelect } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

const DESCRIPTIONS: Record<ReportKind, string> = {
  'daily-health': 'Per-day health summary of cameras and NVRs.',
  'camera-availability': 'Availability percentage per camera.',
  'nvr-availability': 'Availability percentage per NVR.',
  downtime: 'Downtime per device and site.',
  'recording-integrity': 'Recording and storage check results.',
  'technician-performance': 'Acknowledge and resolve times per assignee.',
  'incident-resolution': 'Incident lifecycle and time to resolve.',
  'notification-usage': 'Notifications sent per channel, with cost.',
  'monthly-health': 'Monthly executive summary.',
};

/** Report range: from = start of first day (local) as RFC3339; to = end of last day. */
function rangeToRFC3339(from: string, to: string): { from: string; to: string } | null {
  const f = new Date(`${from}T00:00:00`);
  const t = new Date(`${to}T23:59:59`);
  if (Number.isNaN(f.getTime()) || Number.isNaN(t.getTime()) || t < f) return null;
  return { from: f.toISOString(), to: t.toISOString() };
}

const DOWNLOADS: { format: Exclude<ReportFormat, 'json'>; label: string; icon: React.ReactNode }[] = [
  { format: 'csv', label: 'CSV', icon: <FileText /> },
  { format: 'xlsx', label: 'Excel', icon: <FileSpreadsheet /> },
  { format: 'pdf', label: 'PDF', icon: <Download /> },
];

export default function ReportsView() {
  const ids = { kind: useId(), from: useId(), to: useId() };
  const today = new Date();
  const [kind, setKind] = useState<ReportKind>('daily-health');
  const [from, setFrom] = useState(toDateInput(new Date(today.getTime() - 6 * 86400_000)));
  const [to, setTo] = useState(toDateInput(today));
  const [submitted, setSubmitted] = useState<{ kind: ReportKind; from: string; to: string } | null>(null);
  const range = useMemo(() => rangeToRFC3339(from, to), [from, to]);

  const q = useQuery({
    queryKey: ['report', submitted?.kind, submitted?.from, submitted?.to],
    queryFn: () => api.report(submitted!.kind, submitted!.from, submitted!.to),
    enabled: !!submitted,
    staleTime: 60_000,
  });

  return (
    <div className="grid gap-4">
      <PageHeader title="Reports" description="Preview a report, then download it as CSV, Excel or PDF." />
      <Panel title="Report">
        <form
          className="flex flex-wrap items-end gap-3 p-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (range) setSubmitted({ kind, ...range });
          }}
        >
          <Field label="Report" htmlFor={ids.kind} className="min-w-56 flex-1" hint={DESCRIPTIONS[kind]}>
            <NativeSelect id={ids.kind} value={kind} onChange={(e) => setKind(e.target.value as ReportKind)}>
              {REPORT_KINDS.map((k) => (
                <option key={k} value={k}>{humanize(k)}</option>
              ))}
            </NativeSelect>
          </Field>
          <Field label="From" htmlFor={ids.from}>
            <Input id={ids.from} type="date" value={from} max={to} onChange={(e) => setFrom(e.target.value)} required />
          </Field>
          <Field label="To" htmlFor={ids.to}>
            <Input id={ids.to} type="date" value={to} min={from} onChange={(e) => setTo(e.target.value)} required />
          </Field>
          <div className="flex flex-wrap gap-2 pb-[1.35rem]">
            <Button type="submit" disabled={!range}>
              <Play /> Preview
            </Button>
            {DOWNLOADS.map((d) =>
              range ? (
                <a key={d.format} className={buttonVariants({ variant: 'outline' })} href={reportUrl(kind, range.from, range.to, d.format)} download>
                  {d.icon} {d.label}
                </a>
              ) : null,
            )}
          </div>
        </form>
        {!range && <p role="alert" className="px-4 pb-3 text-sm text-destructive">The end date must be on or after the start date.</p>}
      </Panel>

      {submitted && (
        <Panel
          title={q.data ? `${q.data.title} · ${formatDate(q.data.from)} – ${formatDate(q.data.to)}` : 'Preview'}
          actions={q.data && <span className="text-xs text-muted-foreground">{q.data.rows.length} rows</span>}
        >
          {q.isPending ? (
            <TableSkeleton rows={6} cols={5} />
          ) : q.isError ? (
            <div className="p-3"><ErrorState error={q.error} onRetry={() => void q.refetch()} /></div>
          ) : !q.data.rows.length ? (
            <EmptyState title="No data for this period" />
          ) : (
            <div className="max-h-[60vh] overflow-auto">
              <Table>
                <THead className="sticky top-0 bg-card">
                  <TR>
                    {q.data.columns.map((c) => (
                      <TH key={c}>{humanize(c)}</TH>
                    ))}
                  </TR>
                </THead>
                <TBody>
                  {q.data.rows.slice(0, 1000).map((r, i) => (
                    <TR key={i}>
                      {r.map((cell, j) => (
                        <TD key={j} className={typeof cell === 'number' ? 'text-right tabular-nums' : undefined}>
                          {cell === null ? <span className="text-muted-foreground">—</span> : String(cell)}
                        </TD>
                      ))}
                    </TR>
                  ))}
                </TBody>
              </Table>
              {q.data.rows.length > 1000 && (
                <p className="border-t px-4 py-2 text-xs text-muted-foreground">Preview limited to 1,000 rows. Download for the full report.</p>
              )}
            </div>
          )}
        </Panel>
      )}
    </div>
  );
}
