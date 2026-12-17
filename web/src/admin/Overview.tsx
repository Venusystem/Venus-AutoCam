import { useQuery } from '@tanstack/react-query';
import { Activity, AlertTriangle, Building2, Cpu, Database, HardDrive, Mail, MessageSquare, Radio, Send, Timer, Server } from 'lucide-react';
import { api } from '@/lib/api';
import { formatBytes, formatDuration, formatNumber } from '@/lib/format';
import { ErrorState, Kpi } from '@/components/common';

export function Overview() {
  const q = useQuery({ queryKey: ['admin', 'overview'], queryFn: api.admin.overview, refetchInterval: 30_000 });
  if (q.isError) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />;
  const o = q.data;
  const l = q.isPending;
  return (
    <div className="grid gap-6">
      <section aria-label="Tenants and fleet" className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Kpi loading={l} label="Companies" value={formatNumber(o?.companies)} icon={<Building2 />} hint={o && `${o.active_companies} active · ${o.suspended_companies} suspended`} />
        <Kpi
          loading={l}
          label="Agents reachable"
          value={o && `${formatNumber(o.agents_reachable)} / ${formatNumber(o.agents_total)}`}
          icon={<Radio />}
          tone={o && o.agents_reachable < o.agents_total ? 'warn' : 'good'}
        />
        <Kpi loading={l} label="Devices" value={formatNumber(o?.devices_total)} icon={<HardDrive />} />
        <Kpi loading={l} label="Open incidents" value={formatNumber(o?.open_incidents)} icon={<AlertTriangle />} tone={o?.open_incidents ? 'warn' : undefined} />
      </section>
      <section aria-label="Notifications" className="grid grid-cols-2 gap-3 md:grid-cols-3">
        <Kpi loading={l} label="Notification queue" value={formatNumber(o?.notification_queue)} icon={<Send />} tone={o && o.notification_queue > 100 ? 'warn' : undefined} />
        <Kpi loading={l} label="SMS this month" value={formatNumber(o?.sms_month)} icon={<MessageSquare />} />
        <Kpi loading={l} label="Email this month" value={formatNumber(o?.email_month)} icon={<Mail />} />
      </section>
      <section aria-label="Platform process" className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Kpi loading={l} label="Database size" value={formatBytes(o?.db_bytes)} icon={<Database />} />
        <Kpi loading={l} label="Heap" value={formatBytes(o?.process.heap_bytes)} icon={<Cpu />} />
        <Kpi loading={l} label="Goroutines" value={formatNumber(o?.process.goroutines)} icon={<Activity />} />
        <Kpi loading={l} label="Uptime" value={formatDuration(o?.process.uptime_seconds)} icon={<Timer />} />
      </section>
      <p className="flex items-center gap-2 text-xs text-muted-foreground">
        <Server className="size-3.5" aria-hidden="true" /> Refreshes every 30 seconds.
      </p>
    </div>
  );
}
