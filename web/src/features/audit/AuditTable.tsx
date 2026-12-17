import { useMemo, useState, useId } from 'react';
import type { AuditEntry } from '@/lib/types';
import { formatDateTime } from '@/lib/format';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

function detailText(d: object | null | undefined): string {
  if (!d || (typeof d === 'object' && Object.keys(d).length === 0)) return '';
  try {
    return JSON.stringify(d);
  } catch {
    return '';
  }
}

export function AuditTable({ rows }: { rows: AuditEntry[] }) {
  const [filter, setFilter] = useState('');
  const id = useId();
  const list = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return f ? rows.filter((r) => `${r.actor} ${r.action} ${r.target} ${r.ip} ${detailText(r.detail)}`.toLowerCase().includes(f)) : rows;
  }, [rows, filter]);
  return (
    <>
      <div className="flex items-center gap-2 border-b p-3">
        <Label htmlFor={id} className="text-xs">Filter</Label>
        <Input id={id} value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Actor, action, target…" className="h-8 max-w-xs" />
        <span className="text-xs text-muted-foreground">{list.length} of {rows.length}</span>
      </div>
      <Table>
        <THead>
          <TR>
            <TH>Time</TH>
            <TH>Actor</TH>
            <TH>Action</TH>
            <TH>Target</TH>
            <TH>Detail</TH>
            <TH>IP</TH>
          </TR>
        </THead>
        <TBody>
          {list.map((r) => {
            const d = detailText(r.detail);
            return (
              <TR key={r.id}>
                <TD className="whitespace-nowrap text-xs">{formatDateTime(r.at)}</TD>
                <TD className="text-sm">{r.actor}</TD>
                <TD><code className="text-xs">{r.action}</code></TD>
                <TD className="max-w-48 break-all text-xs">{r.target}</TD>
                <TD className="max-w-80">
                  {d && (
                    <code className="block max-h-16 overflow-hidden text-[11px] text-muted-foreground" title={d}>
                      {d}
                    </code>
                  )}
                </TD>
                <TD className="font-mono text-xs">{r.ip}</TD>
              </TR>
            );
          })}
        </TBody>
      </Table>
    </>
  );
}
