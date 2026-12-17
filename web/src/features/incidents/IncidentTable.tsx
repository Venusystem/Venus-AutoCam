import { Clock, EyeOff } from 'lucide-react';
import type { Incident } from '@/lib/types';
import { formatDateTime, formatDuration, formatRelative } from '@/lib/format';
import { SeverityBadge, StateBadge } from '@/components/common';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

export function IncidentTable({
  incidents,
  siteName,
  onSelect,
  compact,
}: {
  incidents: Incident[];
  siteName: (id: string) => string;
  onSelect: (id: number) => void;
  compact?: boolean;
}) {
  return (
    <Table>
      <THead>
        <TR>
          <TH>Incident</TH>
          <TH>Site</TH>
          <TH>State</TH>
          <TH>Severity</TH>
          {!compact && <TH>Assignee</TH>}
          <TH>Started</TH>
          <TH className="text-right">Downtime</TH>
        </TR>
      </THead>
      <TBody>
        {incidents.map((i) => (
          <TR key={i.id}>
            <TD className="max-w-72">
              <button
                type="button"
                className="block max-w-full truncate text-left font-medium text-primary hover:underline cursor-pointer"
                onClick={() => onSelect(i.id)}
              >
                #{i.id} · {i.name}
              </button>
              <span className="flex items-center gap-1 text-xs text-muted-foreground">
                {i.check_id}
                {i.suppressed && (
                  <span className="inline-flex items-center gap-0.5" title="Notifications suppressed">
                    <EyeOff className="size-3" aria-hidden="true" /> suppressed
                  </span>
                )}
              </span>
            </TD>
            <TD className="whitespace-nowrap">{siteName(i.site_id)}</TD>
            <TD>
              <StateBadge state={i.state} />
            </TD>
            <TD>
              <SeverityBadge severity={i.severity} />
            </TD>
            {!compact && <TD className="whitespace-nowrap">{i.assignee_name ?? <span className="text-muted-foreground">Unassigned</span>}</TD>}
            <TD className="whitespace-nowrap" title={formatDateTime(i.started_at)}>
              {formatRelative(i.started_at)}
            </TD>
            <TD className="whitespace-nowrap text-right tabular-nums">
              <span className="inline-flex items-center gap-1">
                {!i.resolved_at && <Clock className="size-3 text-muted-foreground" aria-label="ongoing" />}
                {formatDuration(i.downtime_seconds)}
              </span>
            </TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}
